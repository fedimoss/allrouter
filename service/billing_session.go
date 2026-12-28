package service

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// BillingSession — 统一计费会话
// ---------------------------------------------------------------------------

// BillingSession 封装单次请求的预扣费/结算/退款生命周期。
// 实现 relaycommon.BillingSettler 接口。
type BillingSession struct {
	relayInfo        *relaycommon.RelayInfo
	funding          FundingSource
	preConsumedQuota int
	currentQuota     int
	settled          bool
	refunded         bool
	refundStarted    bool
	refundInFlight   bool
	rebateApplied    bool
	commitErr        error
	mu               sync.Mutex
}

// WalletFunding commits the wallet and token together. SubscriptionFunding
// settles the request record without changing the token's numeric allowance.
func (s *BillingSession) applyTargetLocked(target int) error {
	if s.commitErr != nil {
		return s.commitErr
	}
	if s.refundStarted {
		return errors.New("billing session refund already started")
	}
	if s.settled {
		return nil
	}
	if target < 0 {
		return errors.New("actual quota must be >= 0")
	}
	if s.funding == nil || s.relayInfo == nil {
		return errors.New("billing session is not initialized")
	}
	if target == s.currentQuota {
		return nil
	}
	if err := s.funding.Settle(target - s.currentQuota); err != nil {
		s.recordCommitErrorLocked(err)
		return err
	}
	s.currentQuota = target
	if s.funding.Source() == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta = int64(target - s.preConsumedQuota)
	}
	return nil
}

// A lost COMMIT acknowledgement cannot safely be retried or refunded.
func (s *BillingSession) recordCommitErrorLocked(err error) {
	if errors.Is(err, model.ErrWalletCommitUnknown) {
		s.commitErr = err
		common.SysError(fmt.Sprintf("billing needs reconciliation (request=%s): %v", s.relayInfo.RequestId, err))
	}
}

func (s *BillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.applyTargetLocked(actualQuota); err != nil {
		return err
	}
	s.settled = true
	return nil
}

func (s *BillingSession) SettleProgress(delta int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := s.currentQuota + delta
	if delta > 0 && target < s.currentQuota {
		return errors.New("billing progress quota overflow")
	}
	return s.applyTargetLocked(max(0, target))
}

// RollbackSettlement compensates a successful settlement when a subsequent
// task insert fails. An ordinary Refund cannot undo a completed request.
func (s *BillingSession) RollbackSettlement(_ *gin.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commitErr != nil {
		return s.commitErr
	}
	if s.refunded {
		return nil
	}
	if s.refundInFlight {
		return errors.New("billing refund already in progress")
	}
	s.refundStarted = true
	return s.refundLocked()
}

func (s *BillingSession) refundLocked() error {
	if err := s.funding.Refund(); err != nil {
		s.recordCommitErrorLocked(err)
		return err
	}
	s.refunded = true
	s.currentQuota = 0
	return nil
}

func (s *BillingSession) Refund(_ *gin.Context) {
	s.mu.Lock()
	if !s.needsRefundLocked() {
		s.mu.Unlock()
		return
	}
	s.refundStarted = true
	s.refundInFlight = true
	s.mu.Unlock()
	gopool.Go(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		defer func() { s.refundInFlight = false }()
		if err := s.refundLocked(); err != nil {
			common.SysLog(fmt.Sprintf("billing refund failed (request=%s): %v", s.relayInfo.RequestId, err))
		}
	})
}

func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needsRefundLocked()
}

func (s *BillingSession) needsRefundLocked() bool {
	if s.funding == nil || s.settled || s.refunded || s.refundInFlight || s.commitErr != nil {
		return false
	}
	return s.currentQuota > 0 || (s.funding.Source() == BillingSourceSubscription && s.preConsumedQuota > 0)
}

// GetPreConsumedQuota 返回实际预扣的额度。
func (s *BillingSession) GetPreConsumedQuota() int {
	return s.preConsumedQuota
}

// ClaimPaidConsumedForRebate 确保一次请求结算后只会取一次”充值额度消费部分”，避免重复返利。
// 实际委托给 ClaimWalletConsumedForRebate，仅保留 paid 部分兼容旧调用方。
func (s *BillingSession) ClaimPaidConsumedForRebate() int {
	_, paid := s.ClaimWalletConsumedForRebate()
	return paid
}

// ClaimWalletConsumedForRebate 返回结算后钱包消费的奖励/充值完整拆分，且仅允许调用一次。
// 异步任务将此完整拆分持久化到 task.PrivateData 中，
// 后续退款和差额调整即可按原资金来源比例退回。
func (s *BillingSession) ClaimWalletConsumedForRebate() (reward int, paid int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rebateApplied || !s.settled || s.refundStarted {
		return 0, 0
	}
	wallet, ok := s.funding.(*WalletFunding)
	if !ok {
		return 0, 0
	}
	s.rebateApplied = true
	return wallet.RewardConsumed(), wallet.PaidConsumed()
}

// ---------------------------------------------------------------------------
// PreConsume — 统一预扣费入口（含信任额度旁路）
// ---------------------------------------------------------------------------

// 钱包在同一事务内校验余额、判断信任额度并预扣。订阅仅预扣套餐额度。
func (s *BillingSession) preConsume(_ *gin.Context, quota int) *types.NewAPIError {
	if s.commitErr != nil {
		return types.NewError(s.commitErr, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
	wallet, isWallet := s.funding.(*WalletFunding)
	if isWallet {
		wallet.tokenID = s.relayInfo.TokenId
		wallet.withToken = !s.relayInfo.IsPlayground
		if !s.relayInfo.ForcePreConsume && !wallet.paidOnly {
			wallet.trust = common.GetTrustQuota()
		}
	}
	if err := s.funding.PreConsume(quota); err != nil {
		if errors.Is(err, model.ErrWalletCommitUnknown) {
			s.recordCommitErrorLocked(err)
			return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		if errors.Is(err, model.ErrInsufficientTokenQuota) {
			return tokenPreConsumeError(err)
		}
		if errors.Is(err, model.ErrInsufficientUserPaidQuota) || errors.Is(err, model.ErrInsufficientWalletQuota) {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusPaymentRequired, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if !isWallet && isSubscriptionQuotaUnavailable(err.Error()) {
			return types.NewErrorWithStatusCode(errors.New(subscriptionQuotaUnavailableMessage(err.Error())), types.ErrorCodeInsufficientUserQuota, http.StatusPaymentRequired, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
	if isWallet {
		s.relayInfo.UserQuota = wallet.initialQuota
		quota = wallet.consumed
	}
	s.preConsumedQuota = quota
	s.currentQuota = quota
	s.syncRelayInfo()
	return nil
}

func isSubscriptionQuotaUnavailable(message string) bool {
	message = strings.ToLower(strings.TrimSpace(message))
	if message == "" {
		return false
	}
	if strings.Contains(message, "no active subscription") {
		return true
	}
	// Window-specific errors are intentionally matched by their stable
	// "subscription ... quota insufficient" shape rather than by one exact
	// phrase, so future window types retain the same fallback behavior.
	return strings.Contains(message, "subscription") &&
		strings.Contains(message, "quota insufficient")
}

// subscriptionQuotaUnavailableMessage keeps the subscription fallback error
// code stable while making the user-visible reason actionable.  A missing
// subscription and an exhausted quota window require different remediation,
// so they must not be reported as one ambiguous condition.
func subscriptionQuotaUnavailableMessage(message string) string {
	normalized := strings.ToLower(strings.TrimSpace(message))
	switch {
	case strings.Contains(normalized, "no active subscription"):
		return fmt.Sprintf("未配置有效订阅: %s", message)
	case strings.Contains(normalized, "subscription") && strings.Contains(normalized, "quota insufficient"):
		return fmt.Sprintf("订阅窗口额度不足: %s", message)
	default:
		// Keep this helper safe if a future subscription-unavailable reason is
		// added without extending the classifier above.
		return fmt.Sprintf("订阅不可用: %s", message)
	}
}

// syncRelayInfo 将 BillingSession 的状态同步到 RelayInfo 的兼容字段上。
func (s *BillingSession) syncRelayInfo() {
	info := s.relayInfo
	info.FinalPreConsumedQuota = s.preConsumedQuota
	info.BillingSource = s.funding.Source()
	if wallet, ok := s.funding.(*WalletFunding); ok {
		info.WalletPaidOnly = wallet.paidOnly
	} else {
		info.WalletPaidOnly = false
	}

	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		info.SubscriptionId = sub.subscriptionId
		info.SubscriptionPreConsumed = sub.preConsumed
		info.SubscriptionPostDelta = 0
		info.SubscriptionAmountTotal = sub.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter
		info.SubscriptionPlanId = sub.PlanId
		info.SubscriptionPlanTitle = sub.PlanTitle
	} else {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
	}
}

// ---------------------------------------------------------------------------
// NewBillingSession 工厂 — 根据计费偏好创建会话并处理回退
// ---------------------------------------------------------------------------

func billingUnavailableReason(source string, err *types.NewAPIError) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("%s不可用：%s", source, err.Error())
}

func newBillingUnavailableError(reasons ...string) *types.NewAPIError {
	parts := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		reason = strings.TrimSpace(reason)
		if reason != "" {
			parts = append(parts, reason)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "订阅或钱包额度不足")
	}
	return types.NewErrorWithStatusCode(
		fmt.Errorf("可用额度不足：%s", strings.Join(parts, "；")),
		types.ErrorCodeInsufficientUserQuota,
		http.StatusPaymentRequired,
		types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog(),
	)
}

// NewBillingSession 根据用户计费偏好创建 BillingSession，处理 subscription_first / wallet_first 的回退。
func NewBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int) (*BillingSession, *types.NewAPIError) {
	if relayInfo == nil {
		return nil, types.NewError(fmt.Errorf("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)
	group := paidQuotaRuleGroup(relayInfo)
	walletPaidOnly, err := requiresPaidQuota(relayInfo, group)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
	}
	relayInfo.PaidQuotaPolicyGroup = group
	if walletPaidOnly && preConsumedQuota < 1 {
		preConsumedQuota = 1
	}

	tryWallet := func() (*BillingSession, *types.NewAPIError) {
		session := &BillingSession{
			relayInfo: relayInfo,
			funding:   &WalletFunding{userId: relayInfo.UserId, paidOnly: walletPaidOnly},
		}
		if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	trySubscription := func() (*BillingSession, *types.NewAPIError) {
		usingGroup := strings.TrimSpace(relayInfo.UsingGroup)
		if usingGroup == "" {
			usingGroup = strings.TrimSpace(relayInfo.UserGroup)
		}
		if relayInfo.UserId > 0 {
			active, err := model.GetAllActiveUserSubscriptions(relayInfo.UserId, relayInfo.ProviderId)
			if err != nil {
				return nil, types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
			}
			subscriptionModelName := relayInfo.OriginModelName
			if publicName := common.GetContextKeyString(c, constant.ContextKeyProviderPublicModel); publicName != "" {
				subscriptionModelName = publicName
			}
			mismatchedGroup := ""
			matchedBoundPlan := false
			for _, summary := range active {
				if summary.Plan == nil || strings.TrimSpace(summary.Plan.ModelGroup) == "" || !summary.Plan.AllowsModel(subscriptionModelName) {
					continue
				}
				planGroup := strings.TrimSpace(summary.Plan.ModelGroup)
				if usingGroup == planGroup {
					matchedBoundPlan = true
				} else if mismatchedGroup == "" {
					mismatchedGroup = planGroup
				}
			}
			if mismatchedGroup != "" && !matchedBoundPlan {
				return nil, types.NewErrorWithStatusCode(
					fmt.Errorf("订阅绑定了 %s 分组，当前 API Key 使用的是 %s 分组，请使用对应分组的 API Key", mismatchedGroup, usingGroup),
					types.ErrorCodeInvalidRequest, http.StatusForbidden, types.ErrOptionWithSkipRetry())
			}
		}
		subConsume := int64(preConsumedQuota)
		if subConsume <= 0 {
			subConsume = 1
		}
		// 订阅扣费时使用的模型名：优先取服务商映射后的"对外公开模型名"(public_model_name)，
		// 没有映射时回退到 relay 原始模型名(OriginModelName)。
		// 这样服务商私有订阅按其模型广场上架的公开名扣费，与套餐 model_limits 白名单匹配一致，
		// 避免因上游真实模型名与白名单不一致而无法从订阅扣费。
		subscriptionModelName := relayInfo.OriginModelName
		if publicModelName := common.GetContextKeyString(c, constant.ContextKeyProviderPublicModel); publicModelName != "" {
			subscriptionModelName = publicModelName
		}
		session := &BillingSession{
			relayInfo: relayInfo,
			funding: &SubscriptionFunding{
				requestId:  relayInfo.RequestId,
				userId:     relayInfo.UserId,
				modelName:  subscriptionModelName,
				usingGroup: usingGroup,
				amount:     subConsume,
			},
		}
		// 必须传 subConsume 而非 preConsumedQuota，保证 SubscriptionFunding.amount、
		// preConsume 参数和 FinalPreConsumedQuota 三者一致，避免订阅多扣费。
		if apiErr := session.preConsume(c, int(subConsume)); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	if walletPaidOnly {
		return tryWallet()
	}

	switch pref {
	case "subscription_only":
		return trySubscription()
	case "wallet_only":
		return tryWallet()
	case "wallet_first":
		session, walletErr := tryWallet()
		if walletErr != nil {
			if walletErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				subSession, subErr := trySubscription()
				if subErr != nil && subErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
					return nil, newBillingUnavailableError(
						billingUnavailableReason("钱包", walletErr),
						billingUnavailableReason("订阅", subErr),
					)
				}
				return subSession, subErr
			}
			return nil, walletErr
		}
		return session, nil
	case "subscription_first":
		fallthrough
	default:
		hasSub, subCheckErr := model.HasActiveUserSubscription(relayInfo.UserId, relayInfo.ProviderId)
		if subCheckErr != nil {
			return nil, types.NewError(subCheckErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !hasSub {
			walletSession, walletErr := tryWallet()
			if walletErr != nil && walletErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				return nil, newBillingUnavailableError(
					"订阅不可用：no active subscription",
					billingUnavailableReason("钱包", walletErr),
				)
			}
			return walletSession, walletErr
		}
		session, apiErr := trySubscription()
		if apiErr != nil {
			if apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				walletSession, walletErr := tryWallet()
				if walletErr != nil && walletErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
					return nil, newBillingUnavailableError(
						billingUnavailableReason("订阅", apiErr),
						billingUnavailableReason("钱包", walletErr),
					)
				}
				return walletSession, walletErr
			}
			return nil, apiErr
		}
		return session, nil
	}
}
