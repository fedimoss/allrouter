package controller

import (
	"net/http"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

func canManageModelPaidQuotaRules(c *gin.Context) bool {
	return c.GetInt("role") == common.RoleRootUser && common.GetContextKeyInt(c, constant.ContextKeyProviderId) == 0
}

func paidQuotaRuleGroupNames() []string {
	groups := make([]string, 0)
	for group := range ratio_setting.GetGroupRatioCopy() {
		if group != "" && group != "auto" {
			groups = append(groups, group)
		}
	}
	sort.Strings(groups)
	return groups
}

func ListMainModelPaidQuotaRules(c *gin.Context) {
	if !canManageModelPaidQuotaRules(c) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	rules, err := model.ListModelPaidQuotaRules(0)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var legacyRules map[string]bool
	if err := common.UnmarshalJsonStr(ratio_setting.ModelPaidQuotaOnly2JSONString(), &legacyRules); err != nil {
		common.ApiError(c, err)
		return
	}
	legacyModels := make([]string, 0)
	for name, enabled := range legacyRules {
		if enabled {
			legacyModels = append(legacyModels, name)
		}
	}
	sort.Strings(legacyModels)
	common.ApiSuccess(c, gin.H{"groups": paidQuotaRuleGroupNames(), "rules": rules, "legacy_models": legacyModels})
}

func ListMainPaidQuotaRuleGroupModels(c *gin.Context) {
	if !canManageModelPaidQuotaRules(c) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	group := strings.TrimSpace(c.Query("group"))
	if !slices.Contains(paidQuotaRuleGroupNames(), group) {
		common.ApiErrorMsg(c, "请选择有效的调用分组")
		return
	}
	hidden := make(map[string]bool)
	for _, pricing := range model.GetPricing() {
		if pricing.MarketplaceHidden {
			hidden[pricing.ModelName] = true
		}
	}
	type candidate struct {
		ModelName         string `json:"model_name"`
		MarketplaceHidden bool   `json:"marketplace_hidden"`
	}
	models := make([]candidate, 0)
	for _, name := range model.GetGroupEnabledModels(group) {
		models = append(models, candidate{ModelName: name, MarketplaceHidden: hidden[name]})
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ModelName < models[j].ModelName })
	common.ApiSuccess(c, models)
}

func UpdateMainModelPaidQuotaRule(c *gin.Context) {
	if !canManageModelPaidQuotaRules(c) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	var req struct {
		GroupName string `json:"group_name"`
		ModelName string `json:"model_name"`
		Enabled   *bool  `json:"enabled"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	req.GroupName = strings.TrimSpace(req.GroupName)
	req.ModelName = strings.TrimSpace(req.ModelName)
	if req.Enabled == nil || req.GroupName == "" || req.ModelName == "" || utf8.RuneCountInString(req.GroupName) > 64 || utf8.RuneCountInString(req.ModelName) > 255 {
		common.ApiErrorMsg(c, "请选择分组、模型和开关状态")
		return
	}
	if *req.Enabled && (!slices.Contains(paidQuotaRuleGroupNames(), req.GroupName) || !slices.Contains(model.GetGroupEnabledModels(req.GroupName), req.ModelName)) {
		common.ApiErrorMsg(c, "该模型在所选分组下没有启用的渠道")
		return
	}
	if err := model.SetMainModelPaidQuotaRule(req.GroupName, req.ModelName, *req.Enabled); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func providerPaidQuotaRuleGroups(baseModel string) ([]string, error) {
	groups, err := model.ListModelPaidQuotaEligibleGroups(baseModel)
	if err != nil {
		return nil, err
	}
	configuredGroups := paidQuotaRuleGroupNames()
	groups = slices.DeleteFunc(groups, func(group string) bool { return !slices.Contains(configuredGroups, group) })
	sort.Strings(groups)
	return groups, nil
}

func ListProviderPaidQuotaRuleGroups(c *gin.Context) {
	if !canManageModelPaidQuotaRules(c) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	providerId, ok := parseProviderAdminId(c)
	if !ok {
		return
	}
	baseModel := strings.TrimSpace(c.Query("base_model_name"))
	if baseModel == "" {
		common.ApiSuccess(c, []string{})
		return
	}
	if !isMarketplaceModelVisible(baseModel, getProviderMarketplaceVisibleModelNames(c, providerId)) {
		common.ApiSuccess(c, []string{})
		return
	}
	groups, err := providerPaidQuotaRuleGroups(baseModel)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, groups)
}
