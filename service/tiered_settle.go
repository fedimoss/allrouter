package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/shopspring/decimal"
)

// TieredResultWrapper wraps billingexpr.TieredResult for use at the service layer.
type TieredResultWrapper = billingexpr.TieredResult

// BuildTieredTokenParams constructs billingexpr.TokenParams from a dto.Usage,
// normalizing P and C so they mean "tokens not separately priced by the
// expression". Sub-categories (cache, image, audio) are only subtracted
// when the expression references them via their own variable.
//
// GPT-format APIs report prompt_tokens / completion_tokens as totals that
// include all sub-categories (cache, image, audio). Claude-format APIs
// report them as text-only. This function normalizes to text-only when
// sub-categories are separately priced.
func BuildTieredTokenParams(usage *dto.Usage, isClaudeUsageSemantic bool, usedVars map[string]bool) billingexpr.TokenParams {
	if usage == nil {
		return billingexpr.TokenParams{}
	}

	p := float64(usage.PromptTokens)
	c := float64(usage.CompletionTokens)
	cr := float64(usage.PromptTokensDetails.CachedTokens)
	// Preserve the 5m/1h split whenever the converter supplied it, including
	// Claude -> OpenAI compatibility responses. Any aggregate remainder is
	// treated as the generic/5m bucket so no cache-creation tokens disappear.
	cc5mTokens, cc1hTokens := NormalizeCacheCreationSplit(
		usage.PromptTokensDetails.CachedCreationTokens,
		usage.ClaudeCacheCreation5mTokens,
		usage.ClaudeCacheCreation1hTokens,
	)
	cc5m := float64(cc5mTokens)
	cc1h := float64(cc1hTokens)

	img := float64(usage.PromptTokensDetails.ImageTokens)
	ai := float64(usage.PromptTokensDetails.AudioTokens)
	imgO := float64(usage.CompletionTokenDetails.ImageTokens)
	ao := float64(usage.CompletionTokenDetails.AudioTokens)

	// len = total input context length for tier condition evaluation.
	// Non-Claude: prompt_tokens already includes everything.
	// Claude: input_tokens is text-only, so add cache read + cache creation.
	inputLen := p
	if isClaudeUsageSemantic {
		inputLen = p + cr + cc5m + cc1h
	}

	if !isClaudeUsageSemantic {
		if usedVars["cr"] {
			p -= cr
		}
		if usedVars["cc"] {
			p -= cc5m
		}
		if usedVars["cc1h"] {
			p -= cc1h
		}
		if usedVars["img"] {
			p -= img
		}
		if usedVars["ai"] {
			p -= ai
		}
		if usedVars["img_o"] {
			c -= imgO
		}
		if usedVars["ao"] {
			c -= ao
		}
	}

	if p < 0 {
		p = 0
	}
	if c < 0 {
		c = 0
	}

	discountableP := p
	discountableC := c
	cacheFallbackP := float64(0)
	if !isClaudeUsageSemantic {
		if !usedVars["cr"] {
			cacheFallbackP += cr
		}
		if !usedVars["cc"] {
			cacheFallbackP += cc5m
		}
		if !usedVars["cc1h"] {
			cacheFallbackP += cc1h
		}
		nonDiscountableP := cacheFallbackP
		if !usedVars["img"] {
			nonDiscountableP += img
		}
		if !usedVars["ai"] {
			nonDiscountableP += ai
		}
		if nonDiscountableP > p {
			nonDiscountableP = p
		}
		if cacheFallbackP > p {
			cacheFallbackP = p
		}
		discountableP = p - nonDiscountableP

		nonDiscountableC := float64(0)
		if !usedVars["img_o"] {
			nonDiscountableC += imgO
		}
		if !usedVars["ao"] {
			nonDiscountableC += ao
		}
		if nonDiscountableC > c {
			nonDiscountableC = c
		}
		discountableC = c - nonDiscountableC
	}

	return billingexpr.TokenParams{
		P:              p,
		C:              c,
		Len:            inputLen,
		CR:             cr,
		CC:             cc5m,
		CC1h:           cc1h,
		Img:            img,
		ImgO:           imgO,
		AI:             ai,
		AO:             ao,
		DiscountableP:  discountableP,
		DiscountableC:  discountableC,
		CacheFallbackP: cacheFallbackP,
		HasBreakdown:   true,
	}
}

// TryTieredSettle checks if the request uses tiered_expr billing and, if so,
// computes the actual quota using the frozen BillingSnapshot. Returns:
//   - ok=true, quota, result  when tiered billing applies
//   - ok=false, 0, nil        when it doesn't (caller should fall through to existing logic)
func TryTieredSettle(relayInfo *relaycommon.RelayInfo, params billingexpr.TokenParams) (ok bool, quota int, result *billingexpr.TieredResult) {
	if relayInfo == nil {
		return false, 0, nil
	}
	snap := relayInfo.TieredBillingSnapshot
	if snap == nil || snap.BillingMode != "tiered_expr" {
		return false, 0, nil
	}

	requestInput := billingexpr.RequestInput{}
	if relayInfo.BillingRequestInput != nil {
		requestInput = *relayInfo.BillingRequestInput
	}

	settlementSnapshot := *snap
	settlementSnapshot.UserDiscount = effectiveUserDiscount(relayInfo)
	if relayInfo.ProviderId > 0 {
		// A provider user's discount is funded by the provider. Keep the frozen
		// main-site cost undiscounted and apply the discount after provider pricing.
		settlementSnapshot.UserDiscount = 1
	}
	tr, err := billingexpr.ComputeTieredQuotaWithRequest(&settlementSnapshot, params, requestInput)
	if err != nil {
		return true, tieredSettlementFallbackQuota(relayInfo, snap), nil
	}

	return true, tr.ActualQuotaAfterGroup, &tr
}

func composeTieredQuota(info *relaycommon.RelayInfo, tieredQuota int, result *billingexpr.TieredResult, surcharge decimal.Decimal) (int, *common.QuotaClamp) {
	var discount types.MainSiteDiscount
	if info != nil {
		discount = info.PriceData.MainSiteDiscount
	}
	if surcharge.IsZero() && !discount.Active() {
		if result != nil {
			return tieredQuota, result.Clamp
		}
		return tieredQuota, nil
	}
	if result != nil && info != nil && info.TieredBillingSnapshot != nil {
		group := decimal.NewFromFloat(info.TieredBillingSnapshot.GroupRatio)
		base := decimal.NewFromFloat(result.ActualQuotaBeforeGroup).Mul(group).Add(surcharge)
		if !discount.Active() {
			return common.QuotaFromDecimalChecked(base)
		}
		cache := decimal.NewFromFloat(result.CacheQuotaBeforeGroup).Mul(group)
		quota, clamp := common.QuotaFromDecimalChecked(discount.Apply(base, cache))
		if tieredQuota > 0 {
			quota = max(1, quota)
		}
		return quota, clamp
	}
	// The fallback quota already includes the discount on estimated usage.
	return common.QuotaFromDecimalChecked(decimal.NewFromInt(int64(tieredQuota)).Add(discount.Apply(surcharge, decimal.Zero)))
}

// tieredSettlementFallbackQuota returns a base-model quota. Provider-facing
// requests apply their import/public pricing after this function, so using the
// already marked-up FinalPreConsumedQuota there would apply the markup twice.
func tieredSettlementFallbackQuota(relayInfo *relaycommon.RelayInfo, snap *billingexpr.BillingSnapshot) int {
	if relayInfo != nil && snap != nil && relayInfo.ProviderId == 0 {
		price := relayInfo.PriceData
		reservedAtDiscount := price.QuotaToPreConsume > 0 && price.QuotaToPreConsume < snap.EstimatedQuotaAfterGroup
		if price.MainSiteDiscount.Active() || reservedAtDiscount {
			return price.MainSiteDiscount.ApplyNonCacheQuota(billingexpr.QuotaRound(snap.EstimatedQuotaBeforeGroup * snap.GroupRatio))
		}
	}
	if relayInfo != nil && relayInfo.ProviderId <= 0 && relayInfo.FinalPreConsumedQuota > 0 {
		return relayInfo.FinalPreConsumedQuota
	}
	if snap != nil {
		return snap.EstimatedQuotaAfterGroup
	}
	return 0
}

// BuildTieredRealtimeTokenParams normalizes the aggregate usage reported by
// the OpenAI Realtime API for expression-based billing.
func BuildTieredRealtimeTokenParams(usage *dto.RealtimeUsage, usedVars map[string]bool) billingexpr.TokenParams {
	if usage == nil {
		return billingexpr.TokenParams{}
	}

	p := float64(usage.InputTokens)
	c := float64(usage.OutputTokens)
	cr := float64(usage.InputTokenDetails.CachedTokens)
	ai := float64(usage.InputTokenDetails.AudioTokens)
	ao := float64(usage.OutputTokenDetails.AudioTokens)

	// Realtime input/output totals include separately reported subcategories.
	if usedVars["cr"] {
		p -= cr
	}
	if usedVars["ai"] {
		p -= ai
	}
	if usedVars["ao"] {
		c -= ao
	}
	if p < 0 {
		p = 0
	}
	if c < 0 {
		c = 0
	}

	cacheFallbackP := float64(0)
	nonDiscountableP := float64(0)
	if !usedVars["cr"] {
		cacheFallbackP = cr
		nonDiscountableP += cr
	}
	if !usedVars["ai"] {
		nonDiscountableP += ai
	}
	if nonDiscountableP > p {
		nonDiscountableP = p
	}
	if cacheFallbackP > p {
		cacheFallbackP = p
	}
	nonDiscountableC := float64(0)
	if !usedVars["ao"] {
		nonDiscountableC = ao
	}
	if nonDiscountableC > c {
		nonDiscountableC = c
	}

	return billingexpr.TokenParams{
		P:              p,
		C:              c,
		Len:            float64(usage.InputTokens),
		CR:             cr,
		AI:             ai,
		AO:             ao,
		DiscountableP:  p - nonDiscountableP,
		DiscountableC:  c - nonDiscountableC,
		CacheFallbackP: cacheFallbackP,
		HasBreakdown:   true,
	}
}

// tieredNonCacheTokenCount returns the unit count used by provider fixed-delta
// pricing. Realtime and OpenAI-style totals include cache tokens, while the
// provider delta is only added to non-cache usage.
func tieredNonCacheTokenCount(totalTokens int, params billingexpr.TokenParams) int {
	cacheTokens := int(params.CR + params.CC + params.CC1h)
	if cacheTokens < 0 {
		cacheTokens = 0
	}
	if cacheTokens > totalTokens {
		cacheTokens = totalTokens
	}
	return totalTokens - cacheTokens
}
