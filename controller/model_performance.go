package controller

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/gin-gonic/gin"
)

type modelPerformanceResponse struct {
	ModelName string                             `json:"model_name"`
	Groups    []marketplaceUpstreamMonitorSource `json:"groups"`
}

// Public summaries contain only the chosen measurements, without origin or
// configuration counts. Both detail and summary use selectPerformanceGroup.
type modelPerformanceSummary struct {
	Status       string                                  `json:"status"`
	SuccessRate  *float64                                `json:"success_rate,omitempty"`
	CacheRate    *float64                                `json:"cache_rate,omitempty"`
	AvgTtftMs    *float64                                `json:"avg_ttft_ms,omitempty"`
	AvgLatencyMs *float64                                `json:"avg_latency_ms,omitempty"`
	AvgTps       *float64                                `json:"avg_tps,omitempty"`
	Buckets      []service.MarketplaceMonitorBucketPoint `json:"buckets,omitempty"`
}

func performanceFloat(value float64) *float64 { return &value }

func performanceHealth(rate float64) string {
	switch {
	case rate >= 90:
		return "healthy"
	case rate >= 70:
		return "warning"
	default:
		return "critical"
	}
}

func passivePerformanceMeasurements(row perfmetrics.Measurements) upstreammonitor.Metrics {
	metrics := upstreammonitor.Metrics{
		SuccessRate: performanceFloat(row.SuccessRate / 100),
		ErrorRate:   performanceFloat(1 - row.SuccessRate/100),
		Duration:    upstreammonitor.Latency{AvgMS: performanceFloat(float64(row.AvgLatencyMs))},
	}
	if row.HasTtft {
		metrics.TTFT.AvgMS = performanceFloat(float64(row.AvgTtftMs))
	}
	if row.HasTps {
		metrics.TPS = performanceFloat(row.AvgTps)
	}
	return metrics
}

func passivePerformanceGroup(row perfmetrics.GroupResult, bucketSeconds int64, hours int, now time.Time) marketplaceUpstreamMonitorSource {
	interval := int(bucketSeconds)
	result := marketplaceUpstreamMonitorSource{
		Kind: "metrics", Groups: []string{row.Group},
		Status: performanceHealth(row.SuccessRate), Metrics: passivePerformanceMeasurements(row.Measurements),
		FetchedAt: now.Unix(),
		Coverage: &upstreammonitor.Coverage{
			RequestedStart: now.Add(-time.Duration(hours) * time.Hour).UTC().Format(time.RFC3339),
			RequestedEnd:   now.UTC().Format(time.RFC3339), BucketSeconds: &interval,
		},
	}
	for _, bucket := range row.Series {
		result.Buckets = append(result.Buckets, upstreammonitor.Bucket{
			Time:   time.Unix(bucket.Ts, 0).UTC().Format(time.RFC3339),
			Status: performanceHealth(bucket.SuccessRate), Metrics: passivePerformanceMeasurements(bucket.Measurements),
		})
	}
	return result
}

func passiveSummaryGroup(group string, row perfmetrics.ModelSummary, hours int, now time.Time) marketplaceUpstreamMonitorSource {
	result := passivePerformanceGroup(perfmetrics.GroupResult{
		Group: group, Measurements: perfmetrics.Measurements{
			AvgLatencyMs: row.AvgLatencyMs, AvgTtftMs: row.AvgTtftMs, HasTtft: row.HasTtft,
			SuccessRate: row.SuccessRate, AvgTps: row.AvgTps, HasTps: row.HasTps,
		},
	}, perf_metrics_setting.GetBucketSeconds(), hours, now)
	for _, bucket := range row.Buckets {
		result.Buckets = append(result.Buckets, upstreammonitor.Bucket{
			Time: time.Unix(bucket.Ts, 0).UTC().Format(time.RFC3339), Status: performanceHealth(bucket.SuccessRate),
			Metrics: upstreammonitor.Metrics{SuccessRate: performanceFloat(bucket.SuccessRate / 100)},
		})
	}
	return result
}

func hasPerformanceMetrics(source marketplaceUpstreamMonitorSource) bool {
	if source.Kind != "metrics" {
		return false
	}
	m := source.Metrics
	if m.HasRequests != nil && !*m.HasRequests {
		return false
	}
	if metricsHaveValues(m) {
		return true
	}
	for _, bucket := range source.Buckets {
		if bucket.Metrics.HasRequests != nil && !*bucket.Metrics.HasRequests {
			continue
		}
		if metricsHaveValues(bucket.Metrics) {
			return true
		}
	}
	return false
}

func metricsHaveValues(metrics upstreammonitor.Metrics) bool {
	return metrics.SuccessRate != nil || metrics.ErrorRate != nil || metrics.CacheRate != nil || metrics.TPS != nil ||
		metrics.TTFT.AvgMS != nil || metrics.TTFT.P50MS != nil || metrics.TTFT.P90MS != nil || metrics.TTFT.P95MS != nil ||
		metrics.Duration.AvgMS != nil || metrics.Duration.P50MS != nil || metrics.Duration.P90MS != nil || metrics.Duration.P95MS != nil
}

func selectPerformanceGroup(observations []service.MarketplaceMonitorObservation, passive *marketplaceUpstreamMonitorSource, group string, preferPassive bool) []marketplaceUpstreamMonitorSource {
	if preferPassive && passive != nil {
		return []marketplaceUpstreamMonitorSource{*passive}
	}
	metrics, schedules := []marketplaceUpstreamMonitorSource{}, []marketplaceUpstreamMonitorSource{}
	for _, obs := range observations {
		if obs.Failed || !slices.Contains(obs.Groups, group) {
			continue
		}
		for _, item := range obs.Snapshot.Items {
			source := marketplaceUpstreamMonitorSource{
				Groups: []string{group}, Kind: obs.Snapshot.Kind, Status: item.Status,
				Serving: item.Serving, Score: item.Score, Metrics: item.Metrics,
				Buckets: item.Buckets, QualityBuckets: item.QualityBuckets, Schedule: item.Schedule,
				Coverage: obs.Snapshot.Coverage, FetchedAt: obs.Snapshot.FetchedAt, Cached: obs.Snapshot.Cached,
			}
			if hasPerformanceMetrics(source) {
				metrics = append(metrics, source)
			}
			if source.Kind == "schedule" && source.Schedule != nil {
				schedules = append(schedules, source)
			}
		}
	}
	if len(metrics) > 0 {
		return metrics
	}
	if passive != nil {
		return []marketplaceUpstreamMonitorSource{*passive}
	}
	return schedules
}

func summarizePerformanceGroups(groups []marketplaceUpstreamMonitorSource) modelPerformanceSummary {
	status := service.MarketplaceMonitorStatus{Status: "unknown"}
	for _, group := range groups {
		status.Add(service.MarketplaceMonitorObservation{Snapshot: upstreammonitor.Snapshot{
			Kind: group.Kind, Items: []upstreammonitor.Item{{Status: group.Status, Metrics: group.Metrics, Buckets: group.Buckets}},
		}})
	}
	return modelPerformanceSummary{
		Status: status.Status, SuccessRate: status.SuccessRate, CacheRate: status.CacheRate,
		AvgTtftMs: status.AvgTtftMs, AvgLatencyMs: status.AvgLatencyMs, AvgTps: status.AvgTps, Buckets: status.Buckets,
	}
}

func GetModelPerformance(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	name := strings.TrimSpace(c.Query("model"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "model is required"})
		return
	}
	visible, err := marketplaceMonitorVisibility(c)
	if err != nil {
		performanceQueryError(c, err)
		return
	}
	entry, ok := visible[name]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Model is not available"})
		return
	}
	group := strings.TrimSpace(c.Query("group"))
	if group == "all" {
		group = ""
	}
	if group != "" {
		if !slices.Contains(entry.groups, group) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Model group is not available"})
			return
		}
		entry.groups = []string{group}
	}
	slices.Sort(entry.groups)
	hours, now := performanceHours(c), time.Now()
	preferPassive := perf_metrics_setting.GetSetting().PreferPassive()
	passive, passiveErr := perfmetrics.Query(perfmetrics.QueryParams{Model: entry.baseModel, Group: group, Groups: entry.groups, Hours: hours})
	byGroup := make(map[string]marketplaceUpstreamMonitorSource)
	if passiveErr == nil && passive.Enabled {
		for _, row := range passive.Groups {
			byGroup[row.Group] = passivePerformanceGroup(row, passive.BucketSeconds, hours, now)
		}
	}
	remaining := []string{}
	for _, group := range entry.groups {
		if _, exists := byGroup[group]; !preferPassive || !exists {
			remaining = append(remaining, group)
		}
	}
	var observations map[string][]service.MarketplaceMonitorObservation
	var monitorErr error
	if len(remaining) > 0 {
		observations, monitorErr = service.FetchMarketplaceMonitors(c.Request.Context(), map[string][]string{entry.baseModel: remaining})
	}
	response := modelPerformanceResponse{ModelName: name, Groups: []marketplaceUpstreamMonitorSource{}}
	for _, group := range entry.groups {
		var sample *marketplaceUpstreamMonitorSource
		if row, exists := byGroup[group]; exists {
			sample = &row
		}
		response.Groups = append(response.Groups, selectPerformanceGroup(observations[entry.baseModel], sample, group, preferPassive)...)
	}
	if passiveErr != nil {
		common.SysError("failed to load passive model performance: " + passiveErr.Error())
	}
	if monitorErr != nil {
		common.SysError("failed to load configured model performance: " + monitorErr.Error())
	}
	if len(response.Groups) == 0 {
		// Monitoring is optional. A failed or empty source leaves the model
		// without a selected dataset and the frontend renders its empty state.
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": response})
}

// Cards request one local group. Each alias is projected onto its own visible
// groups before any selected measurements are returned.
func GetModelPerformanceSummary(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	visible, err := marketplaceMonitorVisibility(c)
	if err != nil {
		performanceQueryError(c, err)
		return
	}
	group := strings.TrimSpace(c.Query("group"))
	if group == "" {
		group = "default"
	}
	modelGroups := make(map[string][]string)
	for _, entry := range visible {
		if slices.Contains(entry.groups, group) {
			modelGroups[entry.baseModel] = []string{group}
		}
	}
	if len(modelGroups) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"models": map[string]modelPerformanceSummary{}}})
		return
	}
	hours, now := performanceHours(c), time.Now()
	preferPassive := perf_metrics_setting.GetSetting().PreferPassive()
	includeSeries := c.Query("include_series") == "1" || strings.EqualFold(c.Query("include_series"), "true")
	passive, passiveErr := perfmetrics.QuerySummaryAllWithOptions(hours, []string{group}, includeSeries, modelGroups)
	byModel := make(map[string]marketplaceUpstreamMonitorSource)
	if passiveErr == nil && passive.Enabled {
		for _, row := range passive.Models {
			byModel[row.ModelName] = passiveSummaryGroup(group, row, hours, now)
		}
	}
	remaining := make(map[string][]string)
	for base, groups := range modelGroups {
		if _, exists := byModel[base]; !preferPassive || !exists {
			remaining[base] = groups
		}
	}
	var observations map[string][]service.MarketplaceMonitorObservation
	var monitorErr error
	if len(remaining) > 0 {
		observations, monitorErr = service.FetchMarketplaceMonitors(c.Request.Context(), remaining)
	}
	models := make(map[string]modelPerformanceSummary)
	for name, entry := range visible {
		if !slices.Contains(entry.groups, group) {
			continue
		}
		var sample *marketplaceUpstreamMonitorSource
		if row, exists := byModel[entry.baseModel]; exists {
			sample = &row
		}
		selected := selectPerformanceGroup(observations[entry.baseModel], sample, group, preferPassive)
		if len(selected) > 0 {
			models[name] = summarizePerformanceGroups(selected)
		}
	}
	if passiveErr != nil {
		common.SysError("failed to load passive performance summary: " + passiveErr.Error())
	}
	if monitorErr != nil {
		common.SysError("failed to load configured performance summary: " + monitorErr.Error())
	}
	if len(models) == 0 {
		// Keep the pricing page usable when both optional monitoring sources
		// are empty or unavailable.
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"models": models}})
}
