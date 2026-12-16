package controller

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"

	"github.com/gin-gonic/gin"
)

func performanceHours(c *gin.Context) int {
	hours, err := strconv.Atoi(c.Query("hours"))
	if err != nil || hours <= 0 {
		return 24
	}
	if hours > 24*30 {
		return 24 * 30
	}
	return hours
}

func performanceQueryError(c *gin.Context, err error) {
	common.SysError("failed to load model performance: " + err.Error())
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "Unable to load model performance"})
}

func GetPerfMetricsSummary(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	visible, err := marketplaceMonitorVisibility(c)
	if err != nil {
		performanceQueryError(c, err)
		return
	}
	filterGroup := strings.TrimSpace(c.Query("group"))
	if filterGroup == "all" {
		filterGroup = ""
	}
	includeSeries := c.Query("include_series") == "1" || strings.EqualFold(c.Query("include_series"), "true")

	modelGroups := make(map[string][]string)
	groupSet := make(map[string]bool)
	for _, item := range visible {
		for _, group := range item.groups {
			if filterGroup != "" && group != filterGroup {
				continue
			}
			if !common.StringsContains(modelGroups[item.baseModel], group) {
				modelGroups[item.baseModel] = append(modelGroups[item.baseModel], group)
			}
			groupSet[group] = true
		}
	}
	groups := make([]string, 0, len(groupSet))
	for group := range groupSet {
		groups = append(groups, group)
	}
	result, err := perfmetrics.QuerySummaryAllWithOptions(performanceHours(c), groups, includeSeries, modelGroups)
	if err != nil {
		performanceQueryError(c, err)
		return
	}
	byBase := make(map[string]perfmetrics.ModelSummary)
	for _, summary := range result.Models {
		byBase[summary.ModelName] = summary
	}
	result.Models = []perfmetrics.ModelSummary{}
	for publicName, entry := range visible {
		if filterGroup != "" && !common.StringsContains(entry.groups, filterGroup) {
			continue
		}
		if summary, ok := byBase[entry.baseModel]; ok {
			summary.ModelName = publicName
			result.Models = append(result.Models, summary)
		}
	}
	sort.Slice(result.Models, func(i, j int) bool { return result.Models[i].ModelName < result.Models[j].ModelName })
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func GetPerfMetrics(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	modelName := strings.TrimSpace(c.Query("model"))
	if modelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "model is required",
		})
		return
	}

	visible, err := marketplaceMonitorVisibility(c)
	if err != nil {
		performanceQueryError(c, err)
		return
	}
	entry, ok := visible[modelName]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Model is not available"})
		return
	}
	group := strings.TrimSpace(c.Query("group"))
	if group == "all" {
		group = ""
	}
	if group != "" && !common.StringsContains(entry.groups, group) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Model group is not available"})
		return
	}
	result, err := perfmetrics.Query(perfmetrics.QueryParams{
		Model:  entry.baseModel,
		Group:  group,
		Groups: entry.groups,
		Hours:  performanceHours(c),
	})
	if err != nil {
		performanceQueryError(c, err)
		return
	}

	result.ModelName = modelName

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}
