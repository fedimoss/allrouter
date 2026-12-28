package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TopUp 充值记录数据模型
// 记录用户所有的充值行为，包括在线支付、兑换码、订阅等
type TopUp struct {
	ProviderId      int     `json:"provider_id" gorm:"type:int;default:0;index"`
	Id              int     `json:"id"`                                                     // 充值记录ID（主键）
	UserId          int     `json:"user_id" gorm:"index"`                                   // 用户ID（索引）
	Amount          int64   `json:"amount"`                                                 // 普通充值为基础额度；兑换码为内部整数额度
	Money           float64 `json:"money"`                                                  // 支付金额（美元）
	TradeNo         string  `json:"trade_no" gorm:"unique;type:varchar(255);index"`         // 交易号（唯一索引）
	PaymentMethod   string  `json:"payment_method" gorm:"type:varchar(50)"`                 // 支付方式（stripe/creem/waffo/epay等）
	PaymentProvider string  `json:"payment_provider" gorm:"type:varchar(50);default:''"`    // 支付服务商，用于区分同类支付方式的回调
	BizType         string  `json:"biz_type" gorm:"type:varchar(32);default:payment;index"` // 业务类型（payment/subscription/redemption）
	SourceID        int     `json:"source_id" gorm:"default:0;index"`                       // 关联源ID（订阅ID/兑换码ID等）
	CreateTime      int64   `json:"create_time"`                                            // 创建时间（Unix时间戳）
	CompleteTime    int64   `json:"complete_time"`                                          // 完成时间（Unix时间戳）
	Status          string  `json:"status"`                                                 // 状态（pending/success/failed等）
	Currency        string  `json:"currency" gorm:"type:varchar(10);default:''"`            // 原始币种代码或符号（CNY/USD/￥/$）
	OriginalMoney   float64 `json:"original_money" gorm:"type:decimal(18,6);default:0"`     // 用户选择的原始金额（用户币种）
	CreditQuota     int64   `json:"credit_quota" gorm:"type:bigint;default:0"`              // 创建订单时确定的入账额度快照，0 表示历史订单/未设置
	CheckoutMoney   float64 `json:"checkout_money" gorm:"type:decimal(18,6);default:0"`     // 创建订单时确定的支付渠道金额快照
	// Username and DisplayName are read-only values populated by the list/detail
	// queries from the user referenced by UserId. They are deliberately kept
	// separate: username identifies the account, while display_name is mutable
	// profile data (nickname).
	Username string `json:"username" gorm:"->;-:migration;column:username"`
	// Email is likewise read-only, populated by the list queries from the user
	// referenced by UserId (provider billing shows it as a contact column).
	Email string `json:"email" gorm:"->;-:migration;column:email"`
	// DisplayName likewise identifies the mutable nickname of that user.
	DisplayName     string   `json:"display_name" gorm:"->;-:migration;column:display_name"`
	DisplayCurrency string   `json:"display_currency,omitempty" gorm:"-"` // 展示用币种代码（非数据库字段，由 controller 层填充）
	DisplaySymbol   string   `json:"display_symbol,omitempty" gorm:"-"`   // 展示用币种符号（非数据库字段，由 controller 层填充）
	DisplayAmount   *float64 `json:"display_amount,omitempty" gorm:"-"`   // 展示用充值额度；兑换码允许小数
}

type TopUpDetails struct {
	*TopUp     `json:"topup"`
	Level1Rate *TopUpRebate `json:"level1_rate"`
}

// 业务类型常量定义
const (
	TopUpBizTypePayment      = "payment"      // 在线支付充值（主要类型，支持返利）
	TopUpBizTypeSubscription = "subscription" // 订阅账单（不支持返利）
	TopUpBizTypeRedemption   = "redemption"   // 兑换码充值（不支持返利）
)

const (
	// 服务商分润：来自用户消费时按比例分给服务商 owner 的收入（已在历史代码中存在）。
	TopUpPaymentMethodProviderProfit = "provider_profit"
	// 服务商订阅收入：用户购买服务商私有套餐后，套餐金额全额结算给服务商 owner 的收入（本次新增）。
	// 与 provider_profit 区分，便于在充值流水中按来源聚合统计；二者都走"直接使用 Amount 作为额度"的换算路径。
	TopUpPaymentMethodProviderSubscription = "provider_subscription"
)

const (
	PaymentMethodStripe       = "stripe"
	PaymentMethodCreem        = "creem"
	PaymentMethodWaffo        = "waffo"
	PaymentMethodWaffoPancake = "waffo_pancake"
	// PaymentMethodCrypto identifies on-chain crypto payments.  Keeping the
	// method constant in model avoids coupling transactional helpers to the
	// controller package.
	PaymentMethodCrypto = "crypto"
)

const (
	PaymentProviderEpay         = "epay"
	PaymentProviderLakala       = "lakala"
	PaymentProviderStripe       = "stripe"
	PaymentProviderCreem        = "creem"
	PaymentProviderWaffo        = "waffo"
	PaymentProviderWaffoPancake = "waffo_pancake"
	// PaymentProviderCrypto identifies on-chain crypto payments for provider
	// consistency checks on subscription orders.
	PaymentProviderCrypto = "crypto"
)

// normalizeTopUpBizType 规范化业务类型
// 如果未指定业务类型，默认返回 payment 类型
func normalizeTopUpBizType(bizType string) string {
	if bizType == "" {
		return TopUpBizTypePayment
	}
	return bizType
}

// normalizeTopUps 规范化充值记录列表
// 遍历列表，为每个充值记录设置正确的业务类型
func normalizeTopUps(topups []*TopUp) {
	for _, topUp := range topups {
		if topUp == nil {
			continue
		}
		bizType := topUp.GetBizType()
		if bizType == "topup_rebate" {
			topUp.PaymentMethod = "topup_rebate"
			money := decimal.NewFromBigInt(big.NewInt(topUp.Amount), 0).Div(decimal.NewFromFloat(common.QuotaPerUnit)).InexactFloat64()
			topUp.Money = money

			//获取充值基本单位
			pr, err := strconv.ParseFloat(common.OptionMap["Price"], 64)
			if err != nil {
				logger.LogError(context.Background(), "获取充值基本单位失败")
				topUp.Amount = -1

			} else {
				//换算成数量

				topUp.Amount = int64(math.Round(money / pr))
			}
			topUp.Status = common.TopUpStatusSuccess

		}
		topUp.BizType = bizType
	}
}

const topUpRecordAlias = "topup_records"

func withAllTopUpRecords(tx *gorm.DB) *gorm.DB {
	// 兑换码列表展示依赖原始金额和币种，因此 UNION 两侧必须保持相同字段顺序和类型。
	// username 是账号标识，display_name 是可变昵称；两者都从同一个 user_id 关联。
	return tx.Table("(?) AS "+topUpRecordAlias, tx.Raw(`
		SELECT
			t.id,
			t.user_id,
			t.provider_id,
			t.amount,
			t.money,
			t.trade_no,
			t.payment_method,
			t.create_time,
			t.complete_time,
			t.status,
			t.biz_type,
			t.source_id,
			t.currency,
			t.original_money,
			COALESCE(users.username, '') AS username,
			COALESCE(users.display_name, '') AS display_name,
			COALESCE(users.email, '') AS email
		FROM top_ups AS t
		LEFT JOIN users ON users.id = t.user_id

		UNION ALL

		SELECT
			tr.id,
			tr.inviter_id AS user_id,
			tr.provider_id AS provider_id,
			tr.rebate_quota AS amount,
			0 AS money,
			tr.trade_no AS trade_no,
			tr.payment_method AS payment_method,
			tr.created_at AS create_time,
			0 AS complete_time,
			'' AS status,
			'topup_rebate' AS biz_type,
			0 AS source_id,
			'' AS currency,
			0 AS original_money,
			COALESCE(users.username, '') AS username,
			COALESCE(users.display_name, '') AS display_name,
			COALESCE(users.email, '') AS email
		FROM topup_rebates AS tr
		LEFT JOIN users ON users.id = tr.inviter_id
	`))
}

func withUserTopUpRecords(tx *gorm.DB, userId int) *gorm.DB {
	return withAllTopUpRecords(tx).
		Where(topUpRecordAlias+".user_id = ?", userId)
}
func withProviderTopUpRecords(tx *gorm.DB, providerId int) *gorm.DB {
	return withAllTopUpRecords(tx).
		Where(topUpRecordAlias+".provider_id = ?", providerId).
		Where(topUpRecordAlias+".payment_method NOT IN ?", []string{TopUpPaymentMethodProviderProfit, TopUpPaymentMethodProviderSubscription})
}

func withTopUpRecordKeyword(query *gorm.DB, keyword string, bizType, payMethod, payType, status string) *gorm.DB {
	//if keyword == "" {
	//	return query
	//}
	//
	//like := "%" + keyword + "%"
	//return query.Where(
	//	fmt.Sprintf("%s.trade_no LIKE ? OR COALESCE(%s.username, '') LIKE ? OR COALESCE(%s.display_name, '') LIKE ?", topUpRecordAlias, topUpRecordAlias, topUpRecordAlias),
	//	like,
	//	like,
	//	like,
	//)
	query = query.Where(" 1=1 ")
	if bizType != "" {
		query = query.Where(fmt.Sprintf("  %s.biz_type = ? ", topUpRecordAlias), bizType)
	}
	if payMethod != "" {
		ps := strings.Split(payMethod, ",")
		query = query.Where(fmt.Sprintf("  %s.payment_method IN (?)  ", topUpRecordAlias), ps)
	}
	// 单个充值类型（支付方式维度）筛选，与 payMethod 独立叠加（AND）
	if payType != "" {
		query = query.Where(fmt.Sprintf("  %s.payment_method = ? ", topUpRecordAlias), payType)
	}
	// 支付状态筛选（pending/success/failed/expired）
	if status != "" {
		query = query.Where(fmt.Sprintf("  %s.status = ? ", topUpRecordAlias), status)
	}

	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where(
			fmt.Sprintf(" %s.trade_no LIKE ? OR COALESCE(%s.username, '') LIKE ? OR COALESCE(%s.display_name, '') LIKE ? ", topUpRecordAlias, topUpRecordAlias, topUpRecordAlias),
			like,
			like,
			like,
		)

	}
	return query

}

func withTopUpRecordOrder(query *gorm.DB) *gorm.DB {
	return query.
		Order(topUpRecordAlias + ".create_time desc").
		Order(topUpRecordAlias + ".id desc")
}

// applyDefaults 应用默认值
// 对充值记录进行默认值设置，确保 BizType 有默认值
func (topUp *TopUp) applyDefaults() {
	if topUp == nil {
		return
	}
	topUp.BizType = normalizeTopUpBizType(topUp.BizType)
}

// GetBizType 获取充值记录的业务类型
// 自动判断并返回正确的业务类型：
// 1. 如果 BizType 已设置，直接返回
// 2. 如果未设置，检查是否为历史遗留的订阅记录（amount=0且tradeNo以sub开头）
// 3. 否则默认为 payment 类型
func (topUp *TopUp) GetBizType() string {
	if topUp == nil {
		return TopUpBizTypePayment
	}
	if topUp.BizType == "" {
		// Legacy subscription mirror rows were stored with amount=0 and a sub_* trade number.
		// 处理历史遗留数据：订阅记录通常额度为0且订单号以 sub 开头
		if topUp.Amount == 0 && strings.HasPrefix(strings.ToLower(topUp.TradeNo), "sub") {
			return TopUpBizTypeSubscription
		}
		return TopUpBizTypePayment
	}
	return normalizeTopUpBizType(topUp.BizType)
}

// CanManualComplete 检查是否可以手动补单
// 只有 payment 类型的充值订单可以手动补单
func (topUp *TopUp) CanManualComplete() bool {
	return topUp.GetBizType() == TopUpBizTypePayment
}

func creditQuotaFromDecimal(value decimal.Decimal, source string) (int, error) {
	if value.LessThanOrEqual(decimal.Zero) {
		return 0, fmt.Errorf("无效的%s额度", source)
	}
	quota, err := common.WalletQuotaFromDecimalStrict(value)
	if err != nil || quota <= 0 {
		if err != nil {
			return 0, fmt.Errorf("%s额度超过系统上限: %w", source, err)
		}
		return 0, fmt.Errorf("无效的%s额度", source)
	}
	return quota, nil
}

func creditQuotaFromAmount(amount int64, source string) (int, error) {
	return creditQuotaFromDecimal(decimal.NewFromInt(amount), source)
}

func creditQuotaFromMoney(money float64, source string) (int, error) {
	if math.IsNaN(money) || math.IsInf(money, 0) || money <= 0 {
		return 0, fmt.Errorf("无效的%s金额", source)
	}
	if math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) || common.QuotaPerUnit <= 0 {
		return 0, errors.New("系统充值倍率无效")
	}
	return creditQuotaFromDecimal(
		decimal.NewFromFloat(money).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		source,
	)
}

// GetQuotaToAdd 计算应该给用户增加的额度
// 根据不同的业务类型和支付方式计算实际到账额度
// 返回：实际到账额度、错误信息
func (topUp *TopUp) GetQuotaToAdd() (int, error) {
	if topUp == nil {
		return 0, errors.New("充值记录不存在")
	}

	switch topUp.GetBizType() {
	case TopUpBizTypeRedemption:
		// 兑换码充值：直接使用 Amount 字段的值
		return creditQuotaFromAmount(topUp.Amount, "兑换")
	case TopUpBizTypeSubscription:
		// 订阅账单：不支持直接补单，返回错误
		return 0, errors.New("订阅账单不支持直接补单")
	case TopUpBizTypePayment:
		// 新订单使用下单时保存的额度快照，避免汇率、倍率或支付配置变化
		// 导致回调入账金额与创建订单时的报价不一致。历史订单保留原计算路径。
		if topUp.CreditQuota > 0 {
			return creditQuotaFromAmount(topUp.CreditQuota, "充值")
		}
		// 在线支付充值：根据不同支付方式计算额度
		switch topUp.PaymentMethod {
		// 服务商两类收入(provider_profit 分润、provider_subscription 订阅收入)都把最终额度直接存在 Amount 字段，
		// 因此直接返回 Amount，不走 Money × QuotaPerUnit 的换算路径。
		case TopUpPaymentMethodProviderProfit, TopUpPaymentMethodProviderSubscription:
			return creditQuotaFromAmount(topUp.Amount, "服务商分账")
		case "stripe", "wxpay", "alipay", PaymentProviderLakala:
			// Stripe 与人民币扫码网关的 Money 字段都存储美元等值金额，直接按 Money × QuotaPerUnit 换算。
			// 人民币网关的实际扣款金额保存在 OriginalMoney 中，仅用于回调金额校验。
			return creditQuotaFromMoney(topUp.Money, "充值")
		case "crypto":
			// 加密货币充值：使用原始币种金额（OriginalMoney）换算，而非 USDT 金额（Money）
			// 与 Stripe 逻辑一致：美元金额 × QuotaPerUnit；人民币金额先转美元再 × QuotaPerUnit
			money := topUp.OriginalMoney
			if topUp.Currency == "¥" {
				config, err := GetCurrencyConfig("CNY")
				if err != nil || config.UnitPrice <= 0 || math.IsNaN(config.UnitPrice) || math.IsInf(config.UnitPrice, 0) {
					return 0, errors.New("人民币汇率配置无效")
				}
				money = money / config.UnitPrice
			}
			return creditQuotaFromMoney(money, "加密货币充值")
		case "creem":
			// Creem 支付：直接使用 Amount 字段的值（已经是最终额度）
			return creditQuotaFromAmount(topUp.Amount, "充值")
		case "":
			// 支付方式缺失：无法安全计算，返回错误
			return 0, errors.New("订单支付方式缺失，无法安全计算充值额度")
		default:
			// 其他支付方式：按正常公式计算（Amount × QuotaPerUnit）
			if topUp.Amount <= 0 {
				return 0, errors.New("无效的充值金额")
			}
			if math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) || common.QuotaPerUnit <= 0 {
				return 0, errors.New("系统充值倍率无效")
			}
			return creditQuotaFromDecimal(
				decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
				"充值",
			)
		}
	default:
		// 不支持的业务类型
		return 0, fmt.Errorf("不支持的账单类型: %s", topUp.BizType)
	}
}

// CapturePaymentSnapshot 固化支付订单的入账额度和渠道实际收款金额。
// 应在支付订单创建时调用。历史订单的零值快照仍由 GetQuotaToAdd 兼容处理。
func (topUp *TopUp) CapturePaymentSnapshot(checkoutMoney float64) error {
	if topUp == nil || topUp.GetBizType() != TopUpBizTypePayment {
		return errors.New("无效的充值订单")
	}
	var quota int
	var err error
	if topUp.GetBizType() == TopUpBizTypePayment && topUp.PaymentMethod == PaymentMethodCrypto {
		// Money already stores the USD-equivalent amount captured when the crypto
		// order was created. Using it here avoids re-reading a mutable CNY rate.
		quota, err = creditQuotaFromMoney(topUp.Money, "加密货币充值")
	} else {
		quota, err = topUp.GetQuotaToAdd()
	}
	if err != nil {
		return err
	}
	if quota <= 0 {
		return errors.New("充值入账额度必须大于零")
	}
	if math.IsNaN(checkoutMoney) || math.IsInf(checkoutMoney, 0) || checkoutMoney <= 0 {
		return errors.New("支付金额无效")
	}
	topUp.CreditQuota = int64(quota)
	topUp.CheckoutMoney = decimal.NewFromFloat(checkoutMoney).Round(6).InexactFloat64()
	return nil
}

// asyncIncrUserQuotaCache 异步增加用户额度缓存
// 使用 goroutine 在后台异步更新 Redis 缓存中的用户额度
// 参数：用户ID、增加的额度
// 注意：只有额度大于0且Redis启用时才会执行
func asyncIncrUserQuotaCache(userId int, quota int) {
	if quota <= 0 || !common.RedisEnabled {
		return
	}
	gopool.Go(func() {
		if err := cacheIncrUserQuota(userId, int64(quota)); err != nil {
			common.SysLog("failed to increase user quota cache: " + err.Error())
		}
	})
}

// applyInviteTopupRebateTx 在事务中处理邀请充值返利
// 这是邀请返利功能的核心函数，在充值成功后自动给邀请人返利
//
// 返利逻辑：
// 1. 检查是否符合返利条件（payment类型、有额度、返利比例>0）
// 2. 查询用户的邀请人信息
// 3. 计算返利额度（充值额度 × 返利比例 ÷ 100）
// 4. 创建返利记录
// 5. 给邀请人增加相应额度
//
// 参数：
// - tx: 数据库事务
// - topUp: 充值记录
// - quotaToAdd: 实际到账额度
//
// 返回：
// - inviterId: 邀请人ID
// - rebateQuota: 返利额度
// - error: 错误信息
func applyInviteTopupRebateTx(tx *gorm.DB, topUp *TopUp, quotaToAdd int) (int, int, error) {
	// 充值返利已停用。邀请返利现在在实际消费付费额度时生成，
	// 见 ApplyInviteConsumeRebate。保留后续代码仅作为历史逻辑参考。
	return 0, 0, nil

	if tx == nil || topUp == nil {
		return 0, 0, nil
	}
	if topUp.GetBizType() != TopUpBizTypePayment || quotaToAdd <= 0 {
		return 0, 0, nil
	}
	// 服务商两类收入(分润/订阅收入)不参与邀请返利：这些钱本就是结算给服务商 owner 的，不应再触发邀请返利链路。
	if topUp.PaymentMethod == TopUpPaymentMethodProviderProfit || topUp.PaymentMethod == TopUpPaymentMethodProviderSubscription {
		return 0, 0, nil
	}

	var invitee struct {
		InviterId  int `gorm:"column:inviter_id"`
		ProviderId int `gorm:"column:provider_id"`
	}
	if err := tx.Model(&User{}).Select("inviter_id", "provider_id").Where("id = ?", topUp.UserId).Take(&invitee).Error; err != nil {
		return 0, 0, err
	}
	if invitee.InviterId <= 0 {
		return 0, 0, nil
	}
	rewardCfg, err := GetProviderRewardConfig(invitee.ProviderId)
	if err != nil {
		return 0, 0, err
	}
	if rewardCfg.InviteTopupRebateRatio <= 0 {
		return 0, 0, nil
	}

	rebateQuota := int(decimal.NewFromInt(int64(quotaToAdd)).Mul(decimal.NewFromFloat(rewardCfg.InviteTopupRebateRatio)).Div(decimal.NewFromInt(100)).IntPart())
	if rebateQuota <= 0 {
		return 0, 0, nil
	}

	var inviter User
	if err := tx.Select("id", "provider_id").Where("id = ?", invitee.InviterId).Take(&inviter).Error; err != nil {
		return 0, 0, err
	}
	rebate := &TopUpRebate{
		ProviderId:    inviter.ProviderId,
		InviterId:     invitee.InviterId,
		InviteeId:     topUp.UserId,
		TopUpId:       topUp.Id,
		TradeNo:       topUp.TradeNo,
		PaymentMethod: topUp.PaymentMethod,
		SourceMoney:   topUp.Money,
		SourceQuota:   quotaToAdd,
		RebateRatio:   rewardCfg.InviteTopupRebateRatio,
		RebateQuota:   rebateQuota,
		CreatedAt:     common.GetTimestamp(),
	}
	if err := tx.Create(rebate).Error; err != nil {
		return 0, 0, err
	}
	if err := tx.Model(&User{}).Where("id = ?", invitee.InviterId).Update("quota", gorm.Expr("quota + ?", rebateQuota)).Error; err != nil {
		return 0, 0, err
	}
	if inviter.ProviderId > 0 {
		if err := CreateRewardRecordTx(tx, &RewardRecord{
			ProviderId:  inviter.ProviderId,
			UserId:      invitee.InviterId,
			SourceType:  "topup_rebate",
			SourceId:    topUp.Id,
			Quota:       rebateQuota,
			Description: "invite topup rebate",
		}); err != nil {
			return 0, 0, err
		}
	}

	return invitee.InviterId, rebateQuota, nil
}

// getTopUpAmountDiscount 获取充值数量对应的档位折扣系数
// 无配置时返回 1.0（不打折）
func getTopUpAmountDiscount(amount int64) float64 {
	discount := 1.0
	if ds, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(amount)]; ok && ds > 0 {
		discount = ds
	}
	return discount
}

// getStripeRechargeDisplayAmount 计算充值订单在用户本地币种下的展示金额
// 用于日志中显示用户实际支付的原始金额（未做美元换算）
// 公式：充值数量 × 分组倍率（Token 展示模式下先折算回基础额度）
func getStripeRechargeDisplayAmount(topUp *TopUp, user *User) float64 {
	if topUp == nil || user == nil {
		return 0
	}

	amount := float64(topUp.Amount)
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		amount = amount / common.QuotaPerUnit
	}

	topupGroupRatio := common.GetTopupGroupRatio(user.Group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}

	return decimal.NewFromFloat(amount).Mul(decimal.NewFromFloat(topupGroupRatio)).Round(6).InexactFloat64()
}

// formatStripeTopUpSuccessLog 格式化 Stripe 充值成功的日志内容
// 根据用户时区区分币种：USD 显示 ＄，CNY 显示 ￥
// 充值金额 = 原始金额（6 位小数），支付金额 = 原始金额 × 档位折扣（2 位小数）
func formatStripeTopUpSuccessLog(topUp *TopUp) string {
	if topUp == nil {
		return "使用在线充值成功"
	}

	discount := getTopUpAmountDiscount(topUp.Amount)
	rechargeAmount := decimal.NewFromFloat(topUp.Money).Round(6).InexactFloat64()
	payAmount := decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(discount)).Round(2).InexactFloat64()
	defaultContent := fmt.Sprintf("使用在线充值成功，充值金额: ＄%.6f，支付金额：%.2f", rechargeAmount, payAmount)

	user, err := GetUserById(topUp.UserId, false)
	if err != nil || user == nil {
		return defaultContent
	}

	if GetDisplayCurrencyInfoByTimezone(user.Timezone).Currency != "CNY" {
		return defaultContent
	}

	rechargeAmount = getStripeRechargeDisplayAmount(topUp, user)
	payAmount = decimal.NewFromFloat(rechargeAmount).Mul(decimal.NewFromFloat(discount)).Round(2).InexactFloat64()
	return fmt.Sprintf("使用在线充值成功，充值金额: ￥%.6f，支付金额：%.2f", rechargeAmount, payAmount)
}

var (
	ErrPaymentMethodMismatch  = errors.New("payment method mismatch")
	ErrTopUpNotFound          = errors.New("topup not found")
	ErrTopUpStatusInvalid     = errors.New("topup status invalid")
	ErrTopUpSettlementInvalid = errors.New("topup settlement invalid")
)

func (topUp *TopUp) Insert() error {
	topUp.applyDefaults()
	return DB.Create(topUp).Error
}

func (topUp *TopUp) Update() error {
	topUp.applyDefaults()
	return DB.Save(topUp).Error
}

func (topUp *TopUp) InsertTx(tx *gorm.DB) error {
	if tx == nil {
		return errors.New("tx is nil")
	}
	topUp.applyDefaults()
	return tx.Create(topUp).Error
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	topUp.BizType = topUp.GetBizType()
	return topUp
}

// GetTopUpByTradeNoWithError returns the lookup error so webhook callers can
// distinguish an absent order from a database failure. The legacy helper below
// intentionally keeps its nil-on-error contract for callers that do not need
// retry classification.
func GetTopUpByTradeNoWithError(tradeNo string) (*TopUp, error) {
	var topUp TopUp
	if err := DB.Where("trade_no = ?", tradeNo).First(&topUp).Error; err != nil {
		return nil, err
	}
	topUp.BizType = topUp.GetBizType()
	return &topUp, nil
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	topUp, err := GetTopUpByTradeNoWithError(tradeNo)
	if err != nil {
		return nil
	}
	return topUp
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

// Recharge 处理 Stripe 支付回调的充值成功逻辑
// 这是 Stripe 支付成功后的主要处理函数，完成以下步骤：
// 1. 验证支付单号
// 2. 使用行级锁锁定订单，避免重复处理
// 3. 更新订单状态为成功
// 4. 计算并增加用户额度
// 5. 处理邀请返利（如果适用）
// 6. 异步更新缓存并记录日志
//
// 参数：
// - referenceId: Stripe 支付单号
// - customerId: Stripe 客户ID（用于更新用户记录）
//
// 返回：
// - error: 处理过程中的错误
func Recharge(referenceId string, customerId string) (err error) {
	if referenceId == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int    // 实际到账额度
	var inviterId int     // 邀请人ID
	var rebateQuota int   // 返利额度
	var completedNow bool // 标记是否完成处理
	topUp := &TopUp{}     // 充值记录指针

	// 根据数据库类型设置正确的列引用语法
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	// 使用事务处理，确保数据一致性
	err = DB.Transaction(func(tx *gorm.DB) error {
		// 使用 FOR UPDATE 锁定订单，防止并发重复处理
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTopUpNotFound
			}
			return err
		}
		topUp.BizType = topUp.GetBizType()

		// 幂等处理：如果订单已经是成功状态，直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		// 安全检查：确保是 Stripe 支付方式
		if topUp.PaymentMethod != "stripe" {
			return ErrPaymentMethodMismatch
		}

		// 状态检查：必须是待支付状态才能处理
		if topUp.Status != common.TopUpStatusPending {
			return fmt.Errorf("%w: 充值订单状态错误", ErrTopUpStatusInvalid)
		}

		// 业务类型检查：只处理 payment 类型的充值
		if topUp.GetBizType() != TopUpBizTypePayment {
			return fmt.Errorf("%w: 账单类型错误", ErrTopUpStatusInvalid)
		}

		// 更新订单状态为完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		// 计算实际到账额度
		quotaToAdd, err = topUp.GetQuotaToAdd()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrTopUpSettlementInvalid, err)
		}

		// 更新用户额度，同时保存 Stripe 客户ID
		err = tx.Model(&User{}).Where("id = ?", topUp.UserId).Updates(map[string]interface{}{"stripe_customer": customerId, "quota": gorm.Expr("quota + ?", quotaToAdd)}).Error
		if err != nil {
			return err
		}

		// 处理邀请返利
		inviterId, rebateQuota, err = applyInviteTopupRebateTx(tx, topUp, quotaToAdd)
		if err != nil {
			return err
		}

		completedNow = true
		return nil
	})

	if err != nil {
		if errors.Is(err, ErrPaymentMethodMismatch) ||
			errors.Is(err, ErrTopUpNotFound) ||
			errors.Is(err, ErrTopUpStatusInvalid) ||
			errors.Is(err, ErrTopUpSettlementInvalid) {
			return err
		}
		common.SysError("topup failed: " + err.Error())
		return fmt.Errorf("充值失败，请稍后重试: %w", err)
	}
	if !completedNow {
		return nil
	}

	// 事务外处理：
	// 1. 异步更新用户额度缓存
	// 2. 记录充值和返利日志

	// 更新用户额度缓存
	asyncIncrUserQuotaCache(topUp.UserId, quotaToAdd)
	asyncIncrUserQuotaCache(inviterId, rebateQuota)

	// 记录邀请返利日志
	if inviterId > 0 && rebateQuota > 0 {
		RecordLog(inviterId, LogTypeTopup, fmt.Sprintf("invite rebate credited %s, source user ID %d, trade no %s", logger.LogQuota(rebateQuota), topUp.UserId, topUp.TradeNo))
	}

	// 记录用户充值成功日志
	RecordLog(topUp.UserId, LogTypeTopup, formatStripeTopUpSuccessLog(topUp))

	// 充值赠送：按最高命中档、每用户每档一次，自动创建兑换码并兑换。失败不影响充值。
	GrantTopUpBonus(topUp.UserId, topUp.ProviderId, topUp.Money, topUp.TradeNo)

	return nil
}

func RechargeEpay(referenceId string, expectedPaymentMethod string) error {
	return RechargeWechatTopUp(referenceId, expectedPaymentMethod, PaymentProviderEpay)
}

func RechargeWechatTopUp(referenceId string, expectedPaymentMethod string, expectedProvider string) (err error) {
	if referenceId == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var inviterId int
	var rebateQuota int
	var completedNow bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		topUp.BizType = topUp.GetBizType()
		// 关键防线：易支付回调必须与本地订单记录的支付方式完全一致，
		// 否则一律拒绝，避免其他网关的成功回调串用到该订单。
		if expectedPaymentMethod == "" || topUp.PaymentMethod != expectedPaymentMethod {
			return ErrPaymentMethodMismatch
		}
		// 校验支付服务商是否匹配。
		// 兼容历史数据：当期望服务商为易支付且订单中PaymentProvider为空时放行，
		// 因为早期订单未记录服务商字段，默认视为易支付。
		if expectedProvider != "" && topUp.PaymentProvider != expectedProvider {
			if !(expectedProvider == PaymentProviderEpay && topUp.PaymentProvider == "") {
				return ErrPaymentMethodMismatch
			}
		}
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}
		if topUp.GetBizType() != TopUpBizTypePayment {
			return errors.New("账单类型错误")
		}

		quotaToAdd, err = topUp.GetQuotaToAdd()
		if err != nil {
			return err
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := tx.Model(&User{}).Where("id = ?", topUp.UserId).Update("quota", gorm.Expr("quota + ?", quotaToAdd)).Error; err != nil {
			return err
		}
		inviterId, rebateQuota, err = applyInviteTopupRebateTx(tx, topUp, quotaToAdd)
		if err != nil {
			return err
		}
		completedNow = true
		return nil
	})

	if err != nil {
		// 支付方式/服务商不匹配是预期内的校验失败，直接返回原始错误便于调用方区分处理
		if errors.Is(err, ErrPaymentMethodMismatch) {
			return err
		}
		common.SysError("wechat topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	if !completedNow {
		return nil
	}

	asyncIncrUserQuotaCache(topUp.UserId, quotaToAdd)
	asyncIncrUserQuotaCache(inviterId, rebateQuota)
	if inviterId > 0 && rebateQuota > 0 {
		RecordLog(inviterId, LogTypeTopup, fmt.Sprintf("invite rebate credited %s, source user ID %d, trade no %s", logger.LogQuota(rebateQuota), topUp.UserId, topUp.TradeNo))
	}
	RecordLog(topUp.UserId, LogTypeTopup, fmt.Sprintf("使用在线充值成功，充值金额: %v，支付金额：%.2f", logger.FormatQuota(quotaToAdd), topUp.Money))
	// 充值赠送：按最高命中档、每用户每档一次，自动创建兑换码并兑换。失败不影响充值。
	GrantTopUpBonus(topUp.UserId, topUp.ProviderId, topUp.Money, topUp.TradeNo)
	return nil
}

func GetUserTopUps(userId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	countQuery := withUserTopUpRecords(tx, userId)
	if err = countQuery.Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	dataQuery := withUserTopUpRecords(tx, userId)
	if err = withTopUpRecordOrder(dataQuery).
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}
	normalizeTopUps(topups)

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	countQuery := withAllTopUpRecords(tx)
	if err = countQuery.Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	dataQuery := withAllTopUpRecords(tx)
	if err = withTopUpRecordOrder(dataQuery).
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}
	normalizeTopUps(topups)

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, payMethod, payType, status string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	countQuery := withTopUpRecordKeyword(withUserTopUpRecords(tx, userId), keyword, "", payMethod, payType, status)

	if err = countQuery.Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	dataQuery := withTopUpRecordKeyword(withUserTopUpRecords(tx, userId), keyword, "", payMethod, payType, status)
	if err = withTopUpRecordOrder(dataQuery).
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}
	normalizeTopUps(topups)

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号或用户昵称搜索全平台充值记录（管理员使用）
func SearchAllTopUps(keyword string, bizType string, payMethod, payType, status string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	countQuery := withTopUpRecordKeyword(withAllTopUpRecords(tx), keyword, bizType, payMethod, payType, status)

	if err = countQuery.Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	dataQuery := withTopUpRecordKeyword(withAllTopUpRecords(tx), keyword, bizType, payMethod, payType, status)
	if err = withTopUpRecordOrder(dataQuery).
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}
	normalizeTopUps(topups)

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetProviderTopUps 获取某服务商站点的充值记录（站长账单中心使用）
func GetProviderTopUps(providerId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	countQuery := withProviderTopUpRecords(tx, providerId)
	if err = countQuery.Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	dataQuery := withProviderTopUpRecords(tx, providerId)
	if err = withTopUpRecordOrder(dataQuery).
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}
	normalizeTopUps(topups)

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// SearchProviderTopUps 按订单号或用户昵称搜索某服务商站点的充值记录（站长账单中心使用）
func SearchProviderTopUps(providerId int, keyword string, bizType, payMethod, payType, status string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	countQuery := withTopUpRecordKeyword(withProviderTopUpRecords(tx, providerId), keyword, bizType, payMethod, payType, status)
	if err = countQuery.Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	dataQuery := withTopUpRecordKeyword(withProviderTopUpRecords(tx, providerId), keyword, bizType, payMethod, payType, status)
	if err = withTopUpRecordOrder(dataQuery).
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}
	normalizeTopUps(topups)

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值
func ManualCompleteTopUp(tradeNo string) error {
	if tradeNo == "" {
		return errors.New("未提供订单号")
	}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	var userId int
	var providerId int
	var quotaToAdd int
	var inviterId int
	var rebateQuota int
	var payMoney float64
	var completedNow bool

	var err error
	err = DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return errors.New("充值订单不存在")
		}
		topUp.BizType = topUp.GetBizType()

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if !topUp.CanManualComplete() {
			return errors.New("当前账单类型不支持补单")
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("订单状态不是待支付，无法补单")
		}

		quotaToAdd, err = topUp.GetQuotaToAdd()
		if err != nil {
			return err
		}
		if quotaToAdd <= 0 {
			return errors.New("无效的充值额度")
		}

		// 标记完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 增加用户额度（立即写库，保持一致性）
		if err := tx.Model(&User{}).Where("id = ?", topUp.UserId).Update("quota", gorm.Expr("quota + ?", quotaToAdd)).Error; err != nil {
			return err
		}
		inviterId, rebateQuota, err = applyInviteTopupRebateTx(tx, topUp, quotaToAdd)
		if err != nil {
			return err
		}

		userId = topUp.UserId
		providerId = topUp.ProviderId
		payMoney = topUp.Money
		completedNow = true
		return nil
	})

	if err != nil {
		return err
	}
	if !completedNow {
		return nil
	}

	asyncIncrUserQuotaCache(userId, quotaToAdd)
	asyncIncrUserQuotaCache(inviterId, rebateQuota)
	if inviterId > 0 && rebateQuota > 0 {
		RecordLog(inviterId, LogTypeTopup, fmt.Sprintf("invite rebate credited %s, source user ID %d, trade no %s", logger.LogQuota(rebateQuota), userId, tradeNo))
	}
	// 事务外记录日志，避免阻塞
	RecordLog(userId, LogTypeTopup, fmt.Sprintf("管理员补单成功，充值金额: %v，支付金额：%f", logger.FormatQuota(quotaToAdd), payMoney))
	// 充值赠送：按最高命中档、每用户每档一次，自动创建兑换码并兑换。失败不影响补单。
	GrantTopUpBonus(userId, providerId, payMoney, tradeNo)
	return nil
}

// RechargeCreem 处理 Creem 支付回调的充值成功逻辑
// Creem 是一个特殊的支付方式，除了基本的充值功能外，还支持：
// 1. 自动同步用户邮箱（如果用户邮箱为空）
// 2. 额度直接充值（不需要通过 QuotaPerUnit 换算）
//
// 处理流程：
// 1. 验证支付单号
// 2. 使用行级锁锁定订单
// 3. 更新订单状态
// 4. 增加用户额度
// 5. 如果提供邮箱且用户邮箱为空，则更新用户邮箱
// 6. 处理邀请返利
// 7. 异步更新缓存并记录日志
//
// 参数：
// - referenceId: Creem 支付单号
// - customerEmail: 客户邮箱（可选，用于更新用户邮箱）
// - customerName: 客户名称（预留，当前未使用）
//
// 返回：
// - error: 处理过程中的错误
func RechargeCreem(referenceId string, customerEmail string, customerName string) (err error) {
	if referenceId == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int    // 实际到账额度
	var inviterId int     // 邀请人ID
	var rebateQuota int   // 返利额度
	var completedNow bool // 标记是否完成处理
	topUp := &TopUp{}     // 充值记录指针

	// 根据数据库类型设置正确的列引用语法
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	// 使用事务处理，确保数据一致性
	err = DB.Transaction(func(tx *gorm.DB) error {
		// 使用 FOR UPDATE 锁定订单，防止并发重复处理
		err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}
		topUp.BizType = topUp.GetBizType()

		// 幂等处理：如果订单已经是成功状态，直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		// 安全检查：确保是 Creem 支付方式
		if topUp.PaymentMethod != "creem" {
			return ErrPaymentMethodMismatch
		}

		// 状态检查：必须是待支付状态才能处理
		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		// 业务类型检查：只处理 payment 类型的充值
		if topUp.GetBizType() != TopUpBizTypePayment {
			return errors.New("账单类型错误")
		}

		// 如果支付方式为空（兼容性处理），设置为 creem
		if topUp.PaymentMethod == "" {
			topUp.PaymentMethod = "creem"
		}

		// 更新订单状态为完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		// 计算实际到账额度
		quotaToAdd, err = topUp.GetQuotaToAdd()
		if err != nil {
			return err
		}

		// 构建更新字段，优先处理额度更新
		updateFields := map[string]interface{}{
			"quota": gorm.Expr("quota + ?", quotaToAdd),
		}

		// Creem 特殊功能：自动同步用户邮箱
		// 如果提供了客户邮箱，且当前用户邮箱为空，则更新用户邮箱
		if customerEmail != "" {
			// 先查询用户当前邮箱
			var user User
			err = tx.Where("id = ?", topUp.UserId).First(&user).Error
			if err != nil {
				return err
			}

			// 只有当用户邮箱为空时才更新，避免覆盖已有邮箱
			if user.Email == "" {
				updateFields["email"] = customerEmail
			}
		}

		// 更新用户信息（额度 + 可选的邮箱）
		err = tx.Model(&User{}).Where("id = ?", topUp.UserId).Updates(updateFields).Error
		if err != nil {
			return err
		}

		// 处理邀请返利
		inviterId, rebateQuota, err = applyInviteTopupRebateTx(tx, topUp, quotaToAdd)
		if err != nil {
			return err
		}

		completedNow = true
		return nil
	})

	if err != nil {
		common.SysError("creem topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	if !completedNow {
		return nil
	}

	// 事务外处理：
	// 1. 异步更新用户额度缓存
	// 2. 记录充值和返利日志

	// 更新用户额度缓存
	asyncIncrUserQuotaCache(topUp.UserId, quotaToAdd)
	asyncIncrUserQuotaCache(inviterId, rebateQuota)

	// 记录邀请返利日志
	if inviterId > 0 && rebateQuota > 0 {
		RecordLog(inviterId, LogTypeTopup, fmt.Sprintf("invite rebate credited %s, source user ID %d, trade no %s", logger.LogQuota(rebateQuota), topUp.UserId, topUp.TradeNo))
	}

	// 记录 Creem 充值成功日志（注意：Creem 直接显示额度，不需要换算）
	RecordLog(topUp.UserId, LogTypeTopup, fmt.Sprintf("使用Creem充值成功，充值额度: %v，支付金额：%.2f", quotaToAdd, topUp.Money))

	// 充值赠送：按最高命中档、每用户每档一次，自动创建兑换码并兑换。失败不影响充值。
	GrantTopUpBonus(topUp.UserId, topUp.ProviderId, topUp.Money, topUp.TradeNo)

	return nil
}

// SumAllTopUp 查询所有用户在时间范围内、指定业务类型且已完成的充值/获赠额度总和
func SumAllTopUp(startTimestamp, endTimestamp int64, bizType string) (int64, error) {
	var total int64
	tx := DB.Model(&TopUp{}).
		Select("COALESCE(SUM(amount), 0)").
		Where("status = ? AND biz_type = ?", common.TopUpStatusSuccess, bizType)
	if startTimestamp != 0 {
		tx = tx.Where("create_time >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("create_time < ?", endTimestamp)
	}
	err := tx.Scan(&total).Error
	return total, err
}

// SumTopUpByProvider 与 SumAllTopUp 同口径（按额度聚合），限定"用户所属服务商"范围。
// 排除内部结算流水（provider_profit/provider_subscription）：它们的 user_id 是服务商
// owner 本人，不是本站用户充值（与 SumTopUpMoneyByProvider 的排除规则一致）。
func SumTopUpByProvider(providerId int, startTimestamp, endTimestamp int64, bizType string) (int64, error) {
	var total int64
	tx := DB.Model(&TopUp{}).
		Select("COALESCE(SUM(amount), 0)").
		Where("provider_id = ? AND status = ? AND biz_type = ?", providerId, common.TopUpStatusSuccess, bizType).
		Where("payment_method NOT IN ?", []string{TopUpPaymentMethodProviderProfit, TopUpPaymentMethodProviderSubscription})
	if startTimestamp != 0 {
		tx = tx.Where("create_time >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("create_time < ?", endTimestamp)
	}
	err := tx.Scan(&total).Error
	return total, err
}

// SumAllTopUpMoney 与 SumTopUpMoneyByProvider 同口径（按实付金额 money 聚合、
// 排除内部结算流水），但不限服务商：主站全平台（含所有分站）的用户实付充值汇总。
func SumAllTopUpMoney(startTimestamp, endTimestamp int64, bizTypes []string) (TopUpMoneySum, error) {
	var sum TopUpMoneySum
	tx := DB.Model(&TopUp{}).
		Select("COALESCE(SUM(CASE WHEN payment_method = 'crypto' THEN 0 ELSE money END), 0) AS fiat_money, "+
			"COALESCE(SUM(CASE WHEN payment_method = 'crypto' THEN money ELSE 0 END), 0) AS crypto_money").
		Where("status = ?", common.TopUpStatusSuccess).
		Where("biz_type IN ?", bizTypes).
		Where("payment_method NOT IN ?", []string{TopUpPaymentMethodProviderProfit, TopUpPaymentMethodProviderSubscription})
	if startTimestamp != 0 {
		tx = tx.Where("create_time >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("create_time < ?", endTimestamp)
	}
	err := tx.Scan(&sum).Error
	return sum, err
}

// TopUpMoneySum 充值实付金额汇总：按是否加密货币拆分
// 非加密货币的 money 为美元；加密货币的 money 为 USDT，需按系统汇率换算成美元
type TopUpMoneySum struct {
	FiatMoney   float64 `gorm:"column:fiat_money"`   // 非加密货币 money 总和（美元）
	CryptoMoney float64 `gorm:"column:crypto_money"` // 加密货币 money 总和（USDT）
}

// SumTopUpMoneyByProvider 按"用户所属服务商"统计充值实付金额汇总。
// provider_id=0 表示主站，>0 对应服务商。只统计 status=success 且 biz_type ∈ bizTypes 的用户充值，
// 排除内部结算流水（provider_profit 分润 / provider_subscription 订阅收入）——
// 它们的 user_id 是服务商 owner，不是用户充值；排除后剩余普通充值的 provider_id 即用户所属服务商。
// 加密货币（payment_method='crypto'）的 money 是 USDT，单独统计以便上层按汇率换算成美元。
// 订阅（biz_type=subscription）的 money 来自订阅订单的实际支付金额（order.Money），与在线支付同口径。
func SumTopUpMoneyByProvider(providerId int, startTimestamp, endTimestamp int64, bizTypes []string) (TopUpMoneySum, error) {
	var sum TopUpMoneySum
	tx := DB.Model(&TopUp{}).
		Select("COALESCE(SUM(CASE WHEN payment_method = 'crypto' THEN 0 ELSE money END), 0) AS fiat_money, "+
			"COALESCE(SUM(CASE WHEN payment_method = 'crypto' THEN money ELSE 0 END), 0) AS crypto_money").
		Where("provider_id = ? AND status = ?", providerId, common.TopUpStatusSuccess).
		Where("biz_type IN ?", bizTypes).
		// 排除内部结算流水（服务商分润 / 订阅收入），它们不是用户充值
		Where("payment_method NOT IN ?", []string{TopUpPaymentMethodProviderProfit, TopUpPaymentMethodProviderSubscription})
	if startTimestamp != 0 {
		tx = tx.Where("create_time >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("create_time < ?", endTimestamp)
	}
	err := tx.Scan(&sum).Error
	return sum, err
}

// SumTopUpByUserId 查询指定用户在时间范围内、指定业务类型且已完成的充值/获赠额度总和
func SumTopUpByUserId(userId int, startTimestamp, endTimestamp int64, bizType string) (float64, error) {
	var total float64
	tx := DB.Model(&TopUp{}).
		Select("COALESCE(SUM(money), 0)").
		Where("user_id = ? AND status = ? AND biz_type = ?", userId, common.TopUpStatusSuccess, bizType)
	if startTimestamp != 0 {
		tx = tx.Where("create_time >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("create_time < ?", endTimestamp)
	}
	err := tx.Scan(&total).Error
	if err != nil {
		return 0, err
	}

	// CNY 用户：金额乘以汇率转换为人民币
	result := decimal.NewFromFloat(total)
	if user, uErr := GetUserById(userId, false); uErr == nil && user != nil {
		if GetDisplayCurrencyInfoByTimezone(user.Timezone).Currency == "CNY" {
			if config, cErr := GetCurrencyConfig("CNY"); cErr == nil && config.UnitPrice > 0 {
				result = result.Mul(decimal.NewFromFloat(config.UnitPrice))
			}
		}
	}

	return result.Round(2).InexactFloat64(), nil
}

func RechargeWaffo(tradeNo string) (err error) {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var inviterId int
	var rebateQuota int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentMethod != "waffo" {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil // 幂等：已成功直接返回
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		quotaToAdd, err = topUp.GetQuotaToAdd()
		if err != nil {
			return err
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := tx.Model(&User{}).Where("id = ?", topUp.UserId).Update("quota", gorm.Expr("quota + ?", quotaToAdd)).Error; err != nil {
			return err
		}
		inviterId, rebateQuota, err = applyInviteTopupRebateTx(tx, topUp, quotaToAdd)
		if err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		common.SysError("waffo topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}

	if quotaToAdd > 0 {
		asyncIncrUserQuotaCache(inviterId, rebateQuota)
		if inviterId > 0 && rebateQuota > 0 {
			RecordLog(inviterId, LogTypeTopup, fmt.Sprintf("invite rebate credited %s, source user ID %d, trade no %s", logger.LogQuota(rebateQuota), topUp.UserId, topUp.TradeNo))
		}
		RecordLog(topUp.UserId, LogTypeTopup, fmt.Sprintf("Waffo充值成功，充值额度: %v，支付金额: %.2f", logger.FormatQuota(quotaToAdd), topUp.Money))
		// 充值赠送：按最高命中档、每用户每档一次，自动创建兑换码并兑换。失败不影响充值。
		GrantTopUpBonus(topUp.UserId, topUp.ProviderId, topUp.Money, topUp.TradeNo)
	}

	return nil
}

// RechargeCrypto 处理加密货币链上充值成功逻辑
// 在用户提交交易哈希并通过链上验证后调用，完成以下步骤：
// 1. 使用行级锁锁定订单和加密货币交易记录，避免重复处理
// 2. 校验支付方式、订单状态、业务类型
// 3. 防止同一笔交易哈希被重复使用
// 4. 更新订单状态为成功
// 5. 更新加密货币交易记录（交易哈希、付款地址、区块号、确认数等）
// 6. 计算并增加用户额度
// 7. 处理邀请返利（如果适用）
// 8. 异步更新缓存并记录日志
//
// 参数：
//   - tradeNo: 订单号
//   - txHash: 链上交易哈希
//   - payerAddress: 付款方地址
//   - blockNumber: 区块号
//   - confirmations: 确认数
func RechargeWaffoPancake(tradeNo string) (err error) {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderWaffoPancake {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		quotaToAdd, err = topUp.GetQuotaToAdd()
		if err != nil {
			return err
		}
		if quotaToAdd <= 0 {
			return errors.New("无效的充值额度")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		return tx.Model(&User{}).Where("id = ?", topUp.UserId).Update("quota", gorm.Expr("quota + ?", quotaToAdd)).Error
	})

	if err != nil {
		common.SysError("waffo pancake topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}

	if quotaToAdd > 0 {
		RecordLog(topUp.UserId, LogTypeTopup, fmt.Sprintf("Waffo Pancake充值成功，充值额度: %v，支付金额: %.2f", logger.FormatQuota(quotaToAdd), topUp.Money))
		// 充值赠送：按最高命中档、每用户每档一次，自动创建兑换码并兑换。失败不影响充值。
		GrantTopUpBonus(topUp.UserId, topUp.ProviderId, topUp.Money, topUp.TradeNo)
	}

	return nil
}

func RechargeCrypto(tradeNo string, txHash string, payerAddress string, blockNumber uint64, confirmations int) (err error) {
	if tradeNo == "" {
		return errors.New("未提供订单号")
	}
	txHash = normalizeTxHash(txHash)
	if txHash == "" {
		return errors.New("未提供交易哈希")
	}

	var quotaToAdd int
	var inviterId int
	var rebateQuota int
	var completedNow bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		// 行级锁锁定订单，防止并发重复处理
		if err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return errors.New("充值订单不存在")
		}
		// 校验支付方式为 Web3 USDT BSC
		if topUp.PaymentMethod != "crypto" {
			return ErrPaymentMethodMismatch
		}
		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}
		if topUp.GetBizType() != TopUpBizTypePayment {
			return errors.New("账单类型错误")
		}

		// 行级锁锁定加密货币交易记录
		var cryptoTx CryptoTransaction
		if err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", tradeNo).First(&cryptoTx).Error; err != nil {
			return errors.New("加密货币交易记录不存在")
		}
		// 确保交易记录与订单匹配
		if cryptoTx.TopUpId != topUp.Id {
			return errors.New("加密货币交易记录不匹配")
		}
		// 幂等处理：加密货币交易已成功 only for the same hash.  A different
		// hash must never be silently accepted as a retry, otherwise callers can
		// mistake a failed confirmation for a newly verified transfer.
		if cryptoTx.Status == CryptoTransactionStatusSuccess {
			if cryptoTx.TxHash != nil && normalizeTxHash(*cryptoTx.TxHash) == txHash {
				return nil
			}
			return ErrCryptoTransactionStatusInvalid
		}
		if cryptoTx.Status != CryptoTransactionStatusPending {
			return ErrCryptoTransactionStatusInvalid
		}
		// 防止同一笔链上交易哈希被重复使用
		var duplicateCount int64
		if err := tx.Model(&CryptoTransaction{}).
			Where("LOWER(tx_hash) = LOWER(?) AND trade_no <> ?", txHash, tradeNo).
			Count(&duplicateCount).Error; err != nil {
			return err
		}
		if duplicateCount > 0 {
			return ErrCryptoTransactionHashUsed
		}

		// 计算实际到账额度
		quotaToAdd, err = topUp.GetQuotaToAdd()
		if err != nil {
			return err
		}

		// 更新订单状态为成功
		now := common.GetTimestamp()
		topUp.CompleteTime = now
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 更新加密货币交易记录
		cryptoTx.TxHash = &txHash
		cryptoTx.PayerAddress = payerAddress
		cryptoTx.BlockNumber = blockNumber
		cryptoTx.Confirmations = confirmations
		cryptoTx.Status = CryptoTransactionStatusSuccess
		cryptoTx.CompleteTime = now
		if err := tx.Save(&cryptoTx).Error; err != nil {
			if IsCryptoTransactionHashUniqueViolation(err) {
				return ErrCryptoTransactionHashUsed
			}
			return err
		}

		// 增加用户额度
		if err := tx.Model(&User{}).Where("id = ?", topUp.UserId).Update("quota", gorm.Expr("quota + ?", quotaToAdd)).Error; err != nil {
			return err
		}
		// 处理邀请返利
		inviterId, rebateQuota, err = applyInviteTopupRebateTx(tx, topUp, quotaToAdd)
		if err != nil {
			return err
		}
		completedNow = true
		return nil
	})

	if err != nil {
		common.SysError("crypto topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	if !completedNow {
		return nil
	}

	// 事务外异步处理：更新缓存和记录日志
	asyncIncrUserQuotaCache(topUp.UserId, quotaToAdd)
	asyncIncrUserQuotaCache(inviterId, rebateQuota)
	if inviterId > 0 && rebateQuota > 0 {
		RecordLog(inviterId, LogTypeTopup, fmt.Sprintf("invite rebate credited %s, source user ID %d, trade no %s", logger.LogQuota(rebateQuota), topUp.UserId, topUp.TradeNo))
	}
	RecordLog(topUp.UserId, LogTypeTopup, fmt.Sprintf("加密货币充值成功，充值金额: %v，支付金额：%.6f USDT", logger.FormatQuota(quotaToAdd), topUp.Money))
	// 充值赠送：按最高命中档、每用户每档一次，自动创建兑换码并兑换。失败不影响充值。
	GrantTopUpBonus(topUp.UserId, topUp.ProviderId, topUp.Money, topUp.TradeNo)
	return nil
}

func getTopUpDetails(query *gorm.DB) (*TopUpDetails, error) {
	topUp := &TopUp{}
	if err := query.
		Select("top_ups.*, COALESCE(users.username, '') AS username, COALESCE(users.display_name, '') AS display_name").
		Joins("LEFT JOIN users ON users.id = top_ups.user_id").
		First(topUp).Error; err != nil {
		return nil, err
	}
	topUp.BizType = topUp.GetBizType()

	var rebate *TopUpRebate
	rebateRecord := &TopUpRebate{}
	if err := DB.Where("topup_id = ?", topUp.Id).First(rebateRecord).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	} else {
		// 计算返佣金额
		rebateRecord.Money = decimal.NewFromInt(int64(rebateRecord.RebateQuota)).Div(decimal.NewFromFloat(common.QuotaPerUnit)).InexactFloat64()
		rebateRecord.Status = common.TopUpStatusSuccess
		rebate = rebateRecord
	}

	return &TopUpDetails{
		TopUp:      topUp,
		Level1Rate: rebate,
	}, nil
}

// GetTopUpDetailsById 管理员获取订单详情 by top_ups.id
func GetTopUpDetailsById(id int) (*TopUpDetails, error) {
	if id <= 0 {
		return nil, errors.New("invalid topup id")
	}

	return getTopUpDetails(DB.Model(&TopUp{}).Where("top_ups.id = ?", id))
}

// GetTopUpDetailsByTradeNo 管理员获取订单详情 by trade_no
// trade_no 是业务主键，适合前端在聚合列表里查询详情，避免混用 top_ups.id / topup_rebates.id
func GetTopUpDetailsByTradeNo(tradeNo string) (*TopUpDetails, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return nil, errors.New("invalid trade no")
	}

	return getTopUpDetails(DB.Model(&TopUp{}).Where("top_ups.trade_no = ?", tradeNo))
}

// 检测paymethod类型是否合法
func CheckPaymethod(paymethod string) string {
	switch paymethod {
	case "wxpay":
		return "wxpay"
	case "alipay":
		return "alipay"
	case "lakala":
		return "lakala"
	case "stripe":
		return "stripe"
	case "crypto":
		return "crypto"
	default:
		return "unknown"

	}

}
