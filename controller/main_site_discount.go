package controller

import (
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func authorizeMainSiteDiscounts(c *gin.Context) bool {
	if c.GetInt("role") == common.RoleRootUser && common.GetContextKeyInt(c, constant.ContextKeyProviderId) == 0 {
		return true
	}
	c.AbortWithStatus(http.StatusForbidden)
	return false
}

func mainSiteDiscountGroups(modelName string) ([]string, error) {
	configured := billingGroupNames()
	if modelName == "" {
		return configured, nil
	}
	groups, err := model.ListModelPaidQuotaEligibleGroups(modelName)
	if err != nil {
		return nil, err
	}
	groups = slices.DeleteFunc(groups, func(group string) bool { return !slices.Contains(configured, group) })
	slices.Sort(groups)
	return groups, nil
}

func GetMainSiteDiscountSettings(c *gin.Context) {
	if !authorizeMainSiteDiscounts(c) {
		return
	}
	modelName := strings.TrimSpace(c.Query("model"))
	groups, err := mainSiteDiscountGroups(modelName)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	settings, defaults, err := model.LoadMainSiteDiscountSettings(modelName)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"settings": settings,
		"defaults": defaults,
		"groups":   groups,
	})
}

func UpdateMainSiteDiscountSettings(c *gin.Context) {
	if !authorizeMainSiteDiscounts(c) {
		return
	}
	var settings model.MainSiteDiscountSettings
	if err := common.DecodeJson(c.Request.Body, &settings); err != nil {
		common.ApiError(c, err)
		return
	}
	modelName := strings.TrimSpace(c.Query("model"))
	groups, err := mainSiteDiscountGroups(modelName)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for group := range settings.Groups {
		if !slices.Contains(groups, group) {
			common.ApiErrorMsg(c, "Unknown billing group: "+group)
			return
		}
	}
	if modelName == "" {
		err = model.SetMainSiteDiscountSettings("", settings)
	} else {
		if settings.Cache != nil {
			common.ApiErrorMsg(c, "Cache discount is a main-site default")
			return
		}
		changes := make(map[string]*float64, len(groups))
		for _, group := range groups {
			changes[group] = nil
		}
		for group, ratio := range settings.Groups {
			changes[group] = &ratio
		}
		err = model.UpdateMainSiteModelDiscountGroups(modelName, changes)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func ListMainSiteModelDiscountRules(c *gin.Context) {
	if !authorizeMainSiteDiscounts(c) {
		return
	}
	models, rules, err := model.ListMainSiteModelDiscountRules(billingGroupNames())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"models": models, "rules": rules})
}

func PatchMainSiteModelDiscountGroups(c *gin.Context) {
	if !authorizeMainSiteDiscounts(c) {
		return
	}
	modelName := strings.TrimSpace(c.Query("model"))
	var request struct {
		Groups map[string]*float64 `json:"groups"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiError(c, err)
		return
	}
	if modelName == "" || utf8.RuneCountInString(modelName) > 255 || len(request.Groups) == 0 {
		common.ApiErrorMsg(c, "Select a model and at least one billing group")
		return
	}
	groups, err := mainSiteDiscountGroups(modelName)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for group, ratio := range request.Groups {
		if group == "" || (ratio != nil && !slices.Contains(groups, group)) {
			common.ApiErrorMsg(c, "Unknown billing group: "+group)
			return
		}
	}
	if err := model.UpdateMainSiteModelDiscountGroups(modelName, request.Groups); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func RemoveMainSiteModelDiscountRule(c *gin.Context) {
	if !authorizeMainSiteDiscounts(c) {
		return
	}
	var request struct {
		Key   string `json:"rule_key"`
		Group string `json:"group_name"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiError(c, err)
		return
	}
	if request.Group == "" {
		common.ApiErrorMsg(c, "Billing group is required")
		return
	}
	if err := model.RemoveMainSiteModelDiscountGroup(request.Key, request.Group); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
