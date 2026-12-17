package model

import (
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// SubscriptionPriceOffer 是模型广场「月卡价格」用的一个可购买套餐。
// Factor 只乘「当前这个站点已经展示出来的价格」，不是第二套标价，也不改变扣费。
// 主站（provider_id = 0）和每个分站各用各的套餐、各用各的模型价，不能串。
type SubscriptionPriceOffer struct {
	ID            int    `json:"id"`
	Title         string `json:"title"`
	Subtitle      string `json:"subtitle"` // 套餐副标题，广场胶囊悬停时展示
	ChipBgColor   string `json:"chip_bg_color"`
	ChipTextColor string `json:"chip_text_color"`
	// 套餐基础信息，供详情页展示售价、有效期和额度；不要放支付字段。
	Plan              SubscriptionPricePlanInfo `json:"plan"`
	SortOrder         int                       `json:"sort_order"`
	Factor            float64                   `json:"factor"`                        // 无量纲系数，见 SubscriptionPlanPriceFactor
	Unlimited         bool                      `json:"unlimited"`                     // true 时没有单价，前端写「不限量」
	ModelLimits       []string                  `json:"model_limits"`                  // 空数组表示全部模型都适用
	ModelGroup        string                    `json:"model_group"`                   // 空字符串表示不限分组
	UpgradeGroup      string                    `json:"upgrade_group"`                 // 空字符串表示不升级分组
	UpgradeGroupRatio *float64                  `json:"upgrade_group_ratio,omitempty"` // 升级分组的倍率，前端用它重算这一行
}

// SubscriptionPricePlanInfo 只放展示需要的套餐基础字段。
type SubscriptionPricePlanInfo struct {
	PriceAmount             float64                     `json:"price_amount"`               // 套餐售价
	Currency                string                      `json:"currency"`                   // 售价币种
	DurationUnit            string                      `json:"duration_unit"`              // 有效期单位
	DurationValue           int                         `json:"duration_value"`             // 有效期数值
	CustomSeconds           int64                       `json:"custom_seconds"`             // 自定义有效期秒数
	TotalAmount             int64                       `json:"total_amount"`               // 总额度（0 表示不限）
	QuotaResetPeriod        string                      `json:"quota_reset_period"`         // 额度重置周期
	QuotaResetCustomSeconds int64                       `json:"quota_reset_custom_seconds"` // 自定义重置周期秒数
	QuotaWindowMode         string                      `json:"quota_window_mode"`          // 额度窗口模式
	FiveHourAmount          int64                       `json:"five_hour_amount"`           // 5 小时额度
	FiveHourWindowSeconds   int64                       `json:"five_hour_window_seconds"`   // 5 小时窗口秒数
	WeeklyAmount            int64                       `json:"weekly_amount"`              // 每周额度
	QuotaWindows            SubscriptionQuotaWindowList `json:"quota_windows"`              // 每月、每周等额度窗口列表
}

// SubscriptionPlanPriceFactor 把套餐售价和有效期内能花掉的额度，折成一个无量纲系数。
// 模型广场以后忘了月卡怎么计价，看这一个函数即可。扣费不走这里。
//
// 订阅是预付额度池，不是折扣。用户支付 PriceAmount（美元），调用时仍按该站点当时的模型价扣额度。
// 所以「买了月卡后输入多少钱」= 广场上已经显示的价格 × 系数。分组倍率、分站进货折扣、加价、group_prices
// 都已经在展示价里，也在扣额度时乘过，系数不要再乘一次。
//
// 公式：
//
//	可消耗额度 = 下面各上限里更紧（更小）的那个
//	额度面值美元 = 可消耗额度 / QuotaPerUnit     // QuotaPerUnit = 500000，即 1 美元
//	系数 = PriceAmount / 额度面值美元
//	月卡展示价 = 当前站点展示价 × 系数
//
// 例：付 10 美元，额度面值 20 美元，系数 = 0.5。广场输入价 2 美元/1M，月卡输入价 = 1 美元/1M。
// 阶梯计费没有单一的输入价，前端用同一个系数去乘每个档位的展示价（见 ModelPricingTable）。
//
// 有效期 D：年 = 值 × 365 天，月 = 值 × 30 天，日 / 小时 / 自定义用真实秒数。
// 和 quotaWindowNominalUnitSeconds 一致，不跟日历月对齐（和 calcPlanEndTime 可能差几天）。
//
// 会重复的上限：可消耗额度 = 额度 × max(1, D / 窗口长度)。
// 窗口比有效期更长时仍按一整份，不按比例缩小。例如 1 天卡碰上每周上限，只能花掉这一份，不是 1/7。
// legacy 且重置周期为 never：只有一份 TotalAmount，不乘次数。
// 所有上限都是 0：不限量，unlimited=true，没有单价。
//
// 各模式取哪一个上限：
//   - legacy + never：一份 TotalAmount
//   - legacy + 按天/周/月/年/自定义重置：TotalAmount 按重置窗口铺满有效期
//   - five_hour：FiveHourAmount，窗口默认 5 小时
//   - weekly：WeeklyAmount，没有则用 TotalAmount，窗口 7 天
//   - dual：5 小时和每周两个结果里更小的
//   - generic：每个 Amount>0 的窗口各算一遍，取最小
//
// ok=false 表示这个数是猜的，调用方必须丢掉该套餐，不要展示：
// 售价为负、currency 不是 USD、窗口长度无法计算。PriceAmount=0 且额度有限时系数是 0，展示 $0，这是合法的。
func SubscriptionPlanPriceFactor(plan *SubscriptionPlan) (factor float64, unlimited bool, ok bool) {
	// 没有套餐或售价为负，算不出能展示的单价。
	if plan == nil || plan.PriceAmount < 0 {
		return 0, false, false
	}
	// 先走和扣费相同的窗口规范化，避免广场和结算对「一个月」「一周」理解不一致。
	normalized := *plan
	normalized.NormalizeQuotaWindows()
	// 窗口配置自己就是坏的（例如秒数为负），不要编一个系数。
	if normalized.quotaWindowsInvalid {
		return 0, false, false
	}
	// 管理端现在固定存 USD。空币种按 USD。其他币种没有汇率，不出折算价。
	currency := strings.ToUpper(strings.TrimSpace(normalized.Currency))
	if currency == "" {
		currency = "USD"
	}
	if currency != "USD" {
		return 0, false, false
	}

	// 一个上限：amount 是这一窗口发多少额度；window 是窗口秒数；repeating 表示有效期内会重复发放。
	type quotaCap struct {
		amount    int64
		window    int64
		repeating bool
	}
	var caps []quotaCap
	switch normalized.QuotaWindowMode {
	case SubscriptionQuotaWindowLegacy:
		// 总额为 0：不限量。
		if normalized.TotalAmount <= 0 {
			return 0, true, true
		}
		// 不重置：整张卡只有这一份，后面不要按有效期乘次数。
		if NormalizeResetPeriod(normalized.QuotaResetPeriod) == SubscriptionResetNever {
			caps = append(caps, quotaCap{amount: normalized.TotalAmount})
			break
		}
		// 会重置：用重置周期当窗口，按有效期铺开。周期算不出来就丢掉这个套餐。
		window, windowOK := subscriptionResetWindowSeconds(&normalized)
		if !windowOK || window <= 0 {
			return 0, false, false
		}
		caps = append(caps, quotaCap{amount: normalized.TotalAmount, window: window, repeating: true})
	case SubscriptionQuotaWindowFiveHour:
		// 没填窗口时用默认 5 小时。额度或窗口无效则不算。
		window := normalized.FiveHourWindowSeconds
		if window <= 0 {
			window = DefaultFiveHourWindowSeconds
		}
		if normalized.FiveHourAmount <= 0 || window <= 0 {
			return 0, false, false
		}
		caps = append(caps, quotaCap{amount: normalized.FiveHourAmount, window: window, repeating: true})
	case SubscriptionQuotaWindowWeekly:
		// 周额度没填时退回总额。窗口固定 7 天。
		amount := normalized.WeeklyAmount
		if amount <= 0 {
			amount = normalized.TotalAmount
		}
		if amount <= 0 {
			return 0, false, false
		}
		caps = append(caps, quotaCap{
			amount:    amount,
			window:    quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowWeek),
			repeating: true,
		})
	case SubscriptionQuotaWindowDual:
		// 5 小时和每周同时存在，后面取更小的可消耗额度。任一档无效则整单不算。
		window := normalized.FiveHourWindowSeconds
		if window <= 0 {
			window = DefaultFiveHourWindowSeconds
		}
		weekly := normalized.WeeklyAmount
		if weekly <= 0 {
			weekly = normalized.TotalAmount
		}
		if normalized.FiveHourAmount <= 0 || window <= 0 || weekly <= 0 {
			return 0, false, false
		}
		caps = append(caps,
			quotaCap{amount: normalized.FiveHourAmount, window: window, repeating: true},
			quotaCap{amount: weekly, window: quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowWeek), repeating: true},
		)
	case SubscriptionQuotaWindowGeneric:
		// 自定义多窗口。一个都没配是配置错误；配了但额度都是 0 才是不限量。
		if len(normalized.QuotaWindows) == 0 {
			return 0, false, false
		}
		for _, window := range normalized.QuotaWindows {
			// 额度为 0 的窗口不参与，等于这一档不限制。
			if window.Amount <= 0 {
				continue
			}
			// 有额度却没有窗口长度，铺不开，整单丢掉。
			if window.WindowSeconds <= 0 {
				return 0, false, false
			}
			caps = append(caps, quotaCap{amount: window.Amount, window: window.WindowSeconds, repeating: true})
		}
		if len(caps) == 0 {
			return 0, true, true
		}
	default:
		// 不认识的模式，不要当成不限量。
		return 0, false, false
	}

	// 走到这里还没有上限，只有 legacy 不限量会这样。
	if len(caps) == 0 {
		return 0, true, true
	}

	// 会重复的上限需要有效期。有效期算不出来就不能铺窗口。
	duration, durationOK := subscriptionDisplayDurationSeconds(&normalized)
	spendable := math.MaxFloat64
	for _, cap := range caps {
		if cap.repeating && !durationOK {
			return 0, false, false
		}
		// 这一档在整张卡里能花掉多少额度。
		part, partOK := subscriptionSpendableQuota(cap.amount, duration, cap.window, cap.repeating)
		if !partOK || part <= 0 {
			return 0, false, false
		}
		// 多个上限取更紧的那个，避免用松的一档把单价算低。
		if part < spendable {
			spendable = part
		}
	}
	if spendable <= 0 || spendable == math.MaxFloat64 {
		return 0, false, false
	}
	// 额度单位换成美元。QuotaPerUnit 异常时不要除出 Inf。
	if common.QuotaPerUnit <= 0 {
		return 0, false, false
	}
	faceUSD := spendable / common.QuotaPerUnit
	if faceUSD <= 0 {
		return 0, false, false
	}
	// 系数 = 实付美元 / 额度面值美元。0.5 表示花 1 美元额度，摊下来只付了 0.5 美元。
	factor = normalized.PriceAmount / faceUSD
	if math.IsNaN(factor) || math.IsInf(factor, 0) || factor < 0 {
		return 0, false, false
	}
	return factor, false, true
}

// BuildSubscriptionPriceOffers 只保留「启用且允许购买」并且能算出系数（或不限量）的套餐。
// 管理员绑定、空投（AllowPurchase != 1）、非 USD、窗口坏掉的套餐都不出现。
// 顺序沿用调用方。ListVisibleSubscriptionPlans 已经排过序。
func BuildSubscriptionPriceOffers(plans []SubscriptionPlan) []SubscriptionPriceOffer {
	offers := make([]SubscriptionPriceOffer, 0, len(plans))
	for _, plan := range plans {
		// 未启用，或不能在前台购买，不参与对比。
		if !plan.Enabled || plan.AllowPurchase != 1 {
			continue
		}
		factor, unlimited, ok := SubscriptionPlanPriceFactor(&plan)
		if !ok {
			continue
		}
		// 空白名单表示全部模型。序列化成 [] 而不是 null，前端好判断。
		limits := ParseSubscriptionPlanModelLimits(plan.ModelLimits)
		if limits == nil {
			limits = []string{}
		}
		// 上面的系数计算已确认套餐有效；这里再次规范化一个副本供充值页格式化函数使用。
		normalized := plan
		normalized.NormalizeQuotaWindows()
		currency := strings.ToUpper(strings.TrimSpace(normalized.Currency))
		if currency == "" {
			currency = "USD"
		}
		offers = append(offers, SubscriptionPriceOffer{
			ID:            plan.Id,
			Title:         plan.Title,
			Subtitle:      plan.Subtitle,
			ChipBgColor:   strings.TrimSpace(plan.ChipBgColor),
			ChipTextColor: strings.TrimSpace(plan.ChipTextColor),
			// 使用规范化后的副本，兼容旧版窗口别名，但不要在公开响应中混入支付配置。
			Plan: SubscriptionPricePlanInfo{
				PriceAmount:             normalized.PriceAmount,
				Currency:                currency,
				DurationUnit:            normalized.DurationUnit,
				DurationValue:           normalized.DurationValue,
				CustomSeconds:           normalized.CustomSeconds,
				TotalAmount:             normalized.TotalAmount,
				QuotaResetPeriod:        normalized.QuotaResetPeriod,
				QuotaResetCustomSeconds: normalized.QuotaResetCustomSeconds,
				QuotaWindowMode:         normalized.QuotaWindowMode,
				FiveHourAmount:          normalized.FiveHourAmount,
				FiveHourWindowSeconds:   normalized.FiveHourWindowSeconds,
				WeeklyAmount:            normalized.WeeklyAmount,
				QuotaWindows:            normalized.QuotaWindows,
			},
			SortOrder:    plan.SortOrder,
			Factor:       factor,
			Unlimited:    unlimited,
			ModelLimits:  limits,
			ModelGroup:   strings.TrimSpace(plan.ModelGroup),
			UpgradeGroup: strings.TrimSpace(plan.UpgradeGroup),
		})
	}
	return offers
}

// subscriptionDisplayDurationSeconds 把套餐有效期折成秒，只给折算展示用。
// 月按 30 天、年按 365 天，与额度窗口的名义长度相同，不是日历月。
func subscriptionDisplayDurationSeconds(plan *SubscriptionPlan) (int64, bool) {
	if plan == nil {
		return 0, false
	}
	switch plan.DurationUnit {
	case SubscriptionDurationYear:
		return mulPositiveSeconds(int64(plan.DurationValue), quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowYear))
	case SubscriptionDurationMonth:
		return mulPositiveSeconds(int64(plan.DurationValue), quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowMonth))
	case SubscriptionDurationDay:
		return mulPositiveSeconds(int64(plan.DurationValue), quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowDay))
	case SubscriptionDurationHour:
		return mulPositiveSeconds(int64(plan.DurationValue), quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowHour))
	case SubscriptionDurationCustom:
		// 自定义有效期直接用秒数，不再乘名义单位。
		if plan.CustomSeconds <= 0 {
			return 0, false
		}
		return plan.CustomSeconds, true
	default:
		return 0, false
	}
}

// subscriptionResetWindowSeconds 把 legacy 套餐的重置周期折成秒。
// never 没有窗口（调用方不会拿它去铺次数）。自定义周期超出上限视为无效。
func subscriptionResetWindowSeconds(plan *SubscriptionPlan) (int64, bool) {
	switch NormalizeResetPeriod(plan.QuotaResetPeriod) {
	case SubscriptionResetNever:
		return 0, true
	case SubscriptionResetDaily:
		return quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowDay), true
	case SubscriptionResetWeekly:
		return quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowWeek), true
	case SubscriptionResetMonthly:
		return quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowMonth), true
	case SubscriptionResetYearly:
		return quotaWindowNominalUnitSeconds(SubscriptionQuotaWindowYear), true
	case SubscriptionResetCustom:
		if plan.QuotaResetCustomSeconds <= 0 || plan.QuotaResetCustomSeconds > MaxSubscriptionQuotaWindowSeconds {
			return 0, false
		}
		return plan.QuotaResetCustomSeconds, true
	default:
		return 0, false
	}
}

// subscriptionSpendableQuota 计算一个上限在整张卡里能花掉的额度。
// 不重复：就是 amount 这一份。
// 重复：amount × max(1, 有效期/窗口)。不足一个窗口仍算一整份，不缩成小数份。
func subscriptionSpendableQuota(amount int64, durationSec, windowSec int64, repeating bool) (float64, bool) {
	if amount <= 0 {
		return 0, false
	}
	fills := 1.0
	if repeating {
		if windowSec <= 0 {
			return 0, false
		}
		// 有效期为 0 时保持 1 份（上面的调用方会先拒绝 repeating && !durationOK）。
		if durationSec > 0 {
			ratio := float64(durationSec) / float64(windowSec)
			if ratio > 1 {
				fills = ratio
			}
		}
	}
	return float64(amount) * fills, true
}

// mulPositiveSeconds 做正整数秒数相乘，溢出就失败，避免有效期变成负数。
func mulPositiveSeconds(count, unit int64) (int64, bool) {
	if count <= 0 || unit <= 0 {
		return 0, false
	}
	if count > math.MaxInt64/unit {
		return 0, false
	}
	return count * unit, true
}
