package model

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func quotaUnits(usd float64) int64 {
	return int64(math.Round(usd * common.QuotaPerUnit))
}

func TestSubscriptionPlanPriceFactorLegacyNever(t *testing.T) {
	factor, unlimited, ok := SubscriptionPlanPriceFactor(&SubscriptionPlan{
		PriceAmount:   10,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   quotaUnits(20),
	})
	require.True(t, ok)
	require.False(t, unlimited)
	require.InDelta(t, 0.5, factor, 1e-9)
}

func TestSubscriptionPlanPriceFactorWeeklyResetOver30Days(t *testing.T) {
	factor, unlimited, ok := SubscriptionPlanPriceFactor(&SubscriptionPlan{
		PriceAmount:      10,
		Currency:         "USD",
		DurationUnit:     SubscriptionDurationDay,
		DurationValue:    30,
		TotalAmount:      quotaUnits(10),
		QuotaResetPeriod: SubscriptionResetWeekly,
	})
	require.True(t, ok)
	require.False(t, unlimited)
	require.InDelta(t, 7.0/30.0, factor, 1e-9)
}

func TestSubscriptionPlanPriceFactorWeeklyCapDoesNotShrinkInsideOneDay(t *testing.T) {
	factor, unlimited, ok := SubscriptionPlanPriceFactor(&SubscriptionPlan{
		PriceAmount:     10,
		Currency:        "USD",
		DurationUnit:    SubscriptionDurationDay,
		DurationValue:   1,
		QuotaWindowMode: SubscriptionQuotaWindowWeekly,
		WeeklyAmount:    quotaUnits(10),
	})
	require.True(t, ok)
	require.False(t, unlimited)
	require.InDelta(t, 1, factor, 1e-9)
}

func TestSubscriptionPlanPriceFactorDualUsesTighterCap(t *testing.T) {
	weeklyTighter, unlimited, ok := SubscriptionPlanPriceFactor(&SubscriptionPlan{
		PriceAmount:           10,
		Currency:              "USD",
		DurationUnit:          SubscriptionDurationDay,
		DurationValue:         30,
		QuotaWindowMode:       SubscriptionQuotaWindowDual,
		FiveHourAmount:        quotaUnits(1),
		FiveHourWindowSeconds: DefaultFiveHourWindowSeconds,
		WeeklyAmount:          quotaUnits(10),
	})
	require.True(t, ok)
	require.False(t, unlimited)
	require.InDelta(t, 7.0/30.0, weeklyTighter, 1e-9)

	fiveHourTighter, unlimited, ok := SubscriptionPlanPriceFactor(&SubscriptionPlan{
		PriceAmount:           10,
		Currency:              "USD",
		DurationUnit:          SubscriptionDurationDay,
		DurationValue:         30,
		QuotaWindowMode:       SubscriptionQuotaWindowDual,
		FiveHourAmount:        quotaUnits(0.01),
		FiveHourWindowSeconds: DefaultFiveHourWindowSeconds,
		WeeklyAmount:          quotaUnits(100),
	})
	require.True(t, ok)
	require.False(t, unlimited)
	require.InDelta(t, 10.0/1.44, fiveHourTighter, 1e-9)
}

func TestSubscriptionPlanPriceFactorUnlimitedAndNonUSD(t *testing.T) {
	_, unlimited, ok := SubscriptionPlanPriceFactor(&SubscriptionPlan{
		PriceAmount:   20,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   0,
	})
	require.True(t, ok)
	require.True(t, unlimited)

	_, _, ok = SubscriptionPlanPriceFactor(&SubscriptionPlan{
		PriceAmount:   10,
		Currency:      "EUR",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   quotaUnits(20),
	})
	require.False(t, ok)
}

func TestBuildSubscriptionPriceOffersSkipsAdminOnlyPlans(t *testing.T) {
	plans := []SubscriptionPlan{
		{
			Id:            1,
			Title:         "hidden",
			Enabled:       true,
			AllowPurchase: 0,
			PriceAmount:   10,
			Currency:      "USD",
			DurationUnit:  SubscriptionDurationMonth,
			DurationValue: 1,
			TotalAmount:   quotaUnits(20),
		},
		{
			Id:            2,
			Title:         "public",
			Subtitle:      "公开副标题",
			Enabled:       true,
			AllowPurchase: 1,
			PriceAmount:   10,
			Currency:      "USD",
			DurationUnit:  SubscriptionDurationMonth,
			DurationValue: 1,
			TotalAmount:   quotaUnits(20),
			ModelLimits:   "gpt-4o, gpt-4o",
			ModelGroup:    " svip ",
			UpgradeGroup:  " vip ",
			// 支付和限购信息属于充值页，不应随公开模型广场返回。
			StripePriceId:      "price_secret_should_not_be_exposed",
			TotalPurchaseLimit: 5,
			ReservedCount:      2,
		},
	}
	offers := BuildSubscriptionPriceOffers(plans)
	require.Len(t, offers, 1)
	require.Equal(t, 2, offers[0].ID)
	require.Equal(t, []string{"gpt-4o"}, offers[0].ModelLimits)
	require.Equal(t, "svip", offers[0].ModelGroup)
	require.Equal(t, "vip", offers[0].UpgradeGroup)
	require.InDelta(t, 0.5, offers[0].Factor, 1e-9)
	// 公开响应只需要套餐售价、有效期和额度窗口，与充值页展示字段一致。
	require.InDelta(t, 10, offers[0].Plan.PriceAmount, 1e-9)
	require.Equal(t, "USD", offers[0].Plan.Currency)
	require.Equal(t, SubscriptionDurationMonth, offers[0].Plan.DurationUnit)
	require.Equal(t, 1, offers[0].Plan.DurationValue)
	require.Equal(t, quotaUnits(20), offers[0].Plan.TotalAmount)
	encoded, err := common.Marshal(offers[0])
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"plan"`)
	require.NotContains(t, string(encoded), "price_secret_should_not_be_exposed")
	require.NotContains(t, string(encoded), "stripe_price_id")
	require.NotContains(t, string(encoded), "reserved_count")
}
