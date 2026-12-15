package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type marketplaceModelScope struct {
	baseModel string
	groups    []string
}

// Apply the same model, provider-alias and group visibility as /api/pricing.
func marketplaceMonitorVisibility(c *gin.Context) (map[string]marketplaceModelScope, error) {
	providerID := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	pricing, baseByPublic, err := loadProviderPricingView(providerID, filterHiddenMarketplacePricing(model.GetPricing()))
	if err != nil {
		return nil, err
	}
	usableGroups, _, _ := getPricingVisibilityContext(c)
	visible := make(map[string]marketplaceModelScope)
	for _, item := range filterPricingByUsableGroups(pricing, usableGroups) {
		entry := marketplaceModelScope{baseModel: item.ModelName, groups: []string{}}
		if providerID > 0 {
			entry.baseModel = baseByPublic[item.ModelName]
		}
		// Groups without a custom ratio are still visible on the pricing page.
		for group := range usableGroups {
			if common.StringsContains(item.EnableGroup, "all") || common.StringsContains(item.EnableGroup, group) {
				entry.groups = append(entry.groups, group)
			}
		}
		visible[item.ModelName] = entry
	}
	return visible, nil
}
