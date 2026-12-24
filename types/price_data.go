package types

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

type GroupRatioInfo struct {
	GroupRatio        float64
	GroupSpecialRatio float64
	HasSpecialRatio   bool
}

type PriceData struct {
	FreeModel            bool
	ModelPrice           float64
	ModelRatio           float64
	CompletionRatio      float64
	CacheRatio           float64
	CacheCreationRatio   float64
	CacheCreation5mRatio float64
	CacheCreation1hRatio float64
	ImageRatio           float64
	AudioRatio           float64
	AudioCompletionRatio float64
	OtherRatios          map[string]float64
	UsePrice             bool
	BillingMode          string
	BillingUnit          string
	Resolution           string
	UnitPrice            float64
	UnitCount            float64
	OutputCount          int
	BaseQuota            int
	ProviderBaseQuota    int
	Quota                int // 按次计费的最终额度（MJ / Task）
	QuotaToPreConsume    int // 按量计费的预消耗额度
	// UserDiscount is the per-user model discount applied to wallet-funded
	// input/output token charges. Values outside (0,1] mean no discount.
	UserDiscount     float64
	GroupRatioInfo   GroupRatioInfo
	MainSiteDiscount MainSiteDiscount
}

type MainSiteDiscount struct {
	Ratio      float64 `json:"ratio,omitempty"`
	CacheRatio float64 `json:"cache_ratio,omitempty"`
}

func (d MainSiteDiscount) Active() bool {
	return (d.Ratio > 0 && d.Ratio < 1) || (d.CacheRatio > 0 && d.CacheRatio < 1)
}

func (d MainSiteDiscount) Apply(quota, cacheQuota decimal.Decimal) decimal.Decimal {
	if !d.Active() || !quota.IsPositive() {
		return quota
	}
	cacheQuota = decimal.Min(decimal.Max(cacheQuota, decimal.Zero), quota)
	nonCacheQuota := quota.Sub(cacheQuota)
	if d.Ratio > 0 && d.Ratio < 1 {
		nonCacheQuota = nonCacheQuota.Mul(decimal.NewFromFloat(d.Ratio))
	}
	if d.CacheRatio > 0 && d.CacheRatio < 1 {
		cacheQuota = cacheQuota.Mul(decimal.NewFromFloat(d.CacheRatio))
	}
	return nonCacheQuota.Add(cacheQuota)
}

func (d MainSiteDiscount) ApplyNonCacheQuota(quota int) int {
	if quota <= 0 || d.Ratio <= 0 || d.Ratio >= 1 {
		return quota
	}
	return max(1, common.QuotaFromDecimal(d.Apply(decimal.NewFromInt(int64(quota)), decimal.Zero)))
}

// EffectiveUserDiscount normalizes an optional user discount for billing.
func (p *PriceData) EffectiveUserDiscount() float64 {
	if p == nil || p.UserDiscount <= 0 || p.UserDiscount > 1 {
		return 1
	}
	return p.UserDiscount
}

func (p *PriceData) AddOtherRatio(key string, ratio float64) {
	if p.OtherRatios == nil {
		p.OtherRatios = make(map[string]float64)
	}
	if ratio <= 0 {
		return
	}
	p.OtherRatios[key] = ratio
}

func (p *PriceData) ApplyOtherRatiosToDecimal(value decimal.Decimal) decimal.Decimal {
	if p == nil || len(p.OtherRatios) == 0 {
		return value
	}
	for _, otherRatio := range p.OtherRatios {
		value = value.Mul(decimal.NewFromFloat(otherRatio))
	}
	return value
}

func (p *PriceData) ToSetting() string {
	return fmt.Sprintf("ModelPrice: %f, ModelRatio: %f, CompletionRatio: %f, CacheRatio: %f, GroupRatio: %f, UsePrice: %t, CacheCreationRatio: %f, CacheCreation5mRatio: %f, CacheCreation1hRatio: %f, QuotaToPreConsume: %d, ImageRatio: %f, AudioRatio: %f, AudioCompletionRatio: %f", p.ModelPrice, p.ModelRatio, p.CompletionRatio, p.CacheRatio, p.GroupRatioInfo.GroupRatio, p.UsePrice, p.CacheCreationRatio, p.CacheCreation5mRatio, p.CacheCreation1hRatio, p.QuotaToPreConsume, p.ImageRatio, p.AudioRatio, p.AudioCompletionRatio)
}
