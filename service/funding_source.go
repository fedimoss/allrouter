package service

import (
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
)

// ---------------------------------------------------------------------------
// FundingSource — 资金来源接口（钱包 or 订阅）
// ---------------------------------------------------------------------------

// FundingSource 抽象了预扣费的资金来源。
type FundingSource interface {
	// Source 返回资金来源标识："wallet" 或 "subscription"
	Source() string
	// PreConsume 从该资金来源预扣 amount 额度
	PreConsume(amount int) error
	// Settle 根据差额调整资金来源（正数补扣，负数退还）
	Settle(delta int) error
	// Refund 退还所有预扣费
	Refund() error
}

// ---------------------------------------------------------------------------
// WalletFunding — 钱包资金来源实现
// ---------------------------------------------------------------------------

type WalletFunding struct {
	userId         int
	paidOnly       bool
	tokenID        int
	withToken      bool
	trust          int
	initialQuota   int
	consumed       int // 实际预扣的用户额度
	rewardConsumed int
	paidConsumed   int
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) account() model.WalletAccount {
	return model.WalletAccount{UserID: w.userId, TokenID: w.tokenID, WithToken: w.withToken, PaidOnly: w.paidOnly}
}

func (w *WalletFunding) PreConsume(amount int) error {
	r, err := w.account().Reserve(amount, w.trust)
	if err != nil {
		return err
	}
	w.initialQuota = r.UserQuota
	w.consumed = r.Total
	w.rewardConsumed = r.RewardUsed
	w.paidConsumed = r.PaidUsed
	return nil
}

// 预扣和补扣都会先扣奖励额度，再扣充值额度；退款会按已扣来源退回。最终 PaidConsumed() 用于计算消费返利。
func (w *WalletFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		breakdown, err := w.account().Adjust(delta, 0)
		if err != nil {
			return err
		}
		w.consumed += delta
		w.rewardConsumed += breakdown.RewardUsed
		w.paidConsumed += breakdown.PaidUsed
		return nil
	}

	if delta < -w.consumed {
		return errors.New("wallet refund exceeds consumed quota")
	}
	paidRefund := min(-delta, w.paidConsumed)
	rewardRefund := -delta - paidRefund
	if _, err := w.account().Adjust(delta, rewardRefund); err != nil {
		return err
	}
	w.consumed += delta
	w.paidConsumed -= paidRefund
	w.rewardConsumed -= rewardRefund
	return nil
}

func (w *WalletFunding) Refund() error {
	return w.Settle(-w.consumed)
}

func (w *WalletFunding) PaidConsumed() int {
	return w.paidConsumed
}

// RewardConsumed 返回本次消费中使用的奖励额度。
// 与 PaidConsumed 一起构成完整的钱包消费明细，供异步任务持久化资金来源快照。
func (w *WalletFunding) RewardConsumed() int {
	return w.rewardConsumed
}

// ---------------------------------------------------------------------------
// SubscriptionFunding — 订阅资金来源实现
// ---------------------------------------------------------------------------

type SubscriptionFunding struct {
	requestId      string
	userId         int
	modelName      string
	usingGroup     string
	amount         int64 // 预扣的订阅额度（subConsume）
	subscriptionId int
	preConsumed    int64
	// currentAmount tracks the absolute effective amount stored in the
	// request's subscription pre-consume record.  It starts at preConsumed and
	// is advanced by each incremental realtime settlement.  Keeping this state
	// here prevents a second delta from being interpreted relative to the
	// original pre-consume amount.
	currentAmount            int64
	currentAmountInitialized bool
	// 以下字段在 PreConsume 成功后填充，供 RelayInfo 同步使用
	AmountTotal     int64
	AmountUsedAfter int64
	PlanId          int
	PlanTitle       string
}

func (s *SubscriptionFunding) Source() string { return BillingSourceSubscription }

func (s *SubscriptionFunding) PreConsume(_ int) error {
	// amount 参数被忽略，使用内部 s.amount（已在构造时根据 preConsumedQuota 计算）
	res, err := model.PreConsumeUserSubscription(s.requestId, s.userId, s.modelName, 0, s.amount, s.usingGroup)
	if err != nil {
		return err
	}
	s.subscriptionId = res.UserSubscriptionId
	s.preConsumed = res.PreConsumed
	s.currentAmount = res.PreConsumed
	s.currentAmountInitialized = true
	s.AmountTotal = res.AmountTotal
	s.AmountUsedAfter = res.AmountUsedAfter
	// 获取订阅计划信息
	if planInfo, err := model.GetSubscriptionPlanInfoByUserSubscriptionId(res.UserSubscriptionId); err == nil && planInfo != nil {
		s.PlanId = planInfo.PlanId
		s.PlanTitle = planInfo.PlanTitle
	}
	return nil
}

func (s *SubscriptionFunding) Settle(delta int) error {
	// Store an absolute final amount in the request record. This makes retries
	// idempotent and keeps rolling five-hour usage in sync with weekly use.
	if strings.TrimSpace(s.requestId) != "" && s.preConsumed > 0 {
		if !s.currentAmountInitialized {
			s.currentAmount = s.preConsumed
			s.currentAmountInitialized = true
		}
		actual := s.currentAmount + int64(delta)
		if actual < 0 {
			actual = 0
		}
		if err := model.SettleSubscriptionPreConsume(s.requestId, actual); err != nil {
			return err
		}
		s.currentAmount = actual
		return nil
	}
	if delta == 0 {
		return nil
	}
	if err := model.PostConsumeUserSubscriptionDelta(s.subscriptionId, int64(delta)); err != nil {
		return err
	}
	if !s.currentAmountInitialized {
		s.currentAmountInitialized = true
	}
	s.currentAmount += int64(delta)
	if s.currentAmount < 0 {
		s.currentAmount = 0
	}
	return nil
}

func (s *SubscriptionFunding) Refund() error {
	if s.preConsumed <= 0 {
		return nil
	}
	return refundWithRetry(func() error {
		return model.RefundSubscriptionPreConsume(s.requestId)
	})
}

// refundWithRetry 尝试多次执行退款操作以提高成功率，只能用于基于事务的退款函数！！！！！！
// try to refund with retries, only for refund functions based on transactions!!!
func refundWithRetry(fn func() error) error {
	if fn == nil {
		return nil
	}
	const maxAttempts = 3
	var lastErr error
	for i := 0; i < maxAttempts; i++ {
		if err := fn(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxAttempts-1 {
			time.Sleep(time.Duration(200*(i+1)) * time.Millisecond)
		}
	}
	return lastErr
}
