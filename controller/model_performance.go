package controller

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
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
	Group        string                                  `json:"group,omitempty"`
	Status       string                                  `json:"status"`
	SuccessRate  *float64                                `json:"success_rate,omitempty"`
	CacheRate    *float64                                `json:"cache_rate,omitempty"`
	AvgTtftMs    *float64                                `json:"avg_ttft_ms,omitempty"`
	AvgLatencyMs *float64                                `json:"avg_latency_ms,omitempty"`
	AvgTps       *float64                                `json:"avg_tps,omitempty"`
	Buckets      []service.MarketplaceMonitorBucketPoint `json:"buckets,omitempty"`
}

func performanceFloat(value float64) *float64 { return &value }

func performanceHistoryHours(c *gin.Context, hours int) int {
	historyHours, err := strconv.Atoi(c.Query("history_hours"))
	if err != nil || historyHours <= hours {
		return hours
	}
	return min(historyHours, 24*30)
}

func compactPerformanceHistory(buckets []upstreammonitor.Bucket) []upstreammonitor.Bucket {
	points := make([]upstreammonitor.Bucket, 0, len(buckets))
	for _, bucket := range buckets {
		if bucket.Metrics.SuccessRate == nil || (bucket.Metrics.HasRequests != nil && !*bucket.Metrics.HasRequests) {
			continue
		}
		points = append(points, bucket)
	}
	if len(points) > 48 {
		points = points[len(points)-48:]
	}
	return points
}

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

func selectPerformanceGroup(observations []service.MarketplaceMonitorObservation, passive, active *marketplaceUpstreamMonitorSource, group string, priority string) []marketplaceUpstreamMonitorSource {
	local := localPerformance{passive: passive, active: active, priority: priority}
	if preferred := local.preferred(); preferred != nil {
		return []marketplaceUpstreamMonitorSource{*preferred}
	}
	metrics, schedules := []marketplaceUpstreamMonitorSource{}, []marketplaceUpstreamMonitorSource{}
	for _, obs := range observations {
		if obs.Failed || !slices.Contains(obs.Groups, group) {
			continue
		}
		for _, item := range obs.Snapshot.Items {
			source := item.Group(obs.Snapshot, []string{group})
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
	if passive != nil && hasPerformanceMetrics(*passive) {
		return []marketplaceUpstreamMonitorSource{*passive}
	}
	if active != nil {
		return []marketplaceUpstreamMonitorSource{*active}
	}
	return schedules
}

type activePerformanceIndex struct {
	current      map[channelTestKey]channelTestHistoryPoint
	history      map[channelTestKey][]channelTestHistoryPoint
	now          time.Time
	start        time.Time
	historyStart time.Time
	finished     time.Time
}

// Index the run once per request. The card endpoint may project thousands of
// models, each with up to 48 observations and multiple public aliases.
func indexActivePerformance(status channelTestStatusView, now time.Time, hours, historyHours int) activePerformanceIndex {
	cutoff := now.Add(-channelTestFreshness(status.IntervalMinutes))
	if !status.Enabled || !status.HasResult || status.Error != "" || len(status.ModelResults) == 0 ||
		status.LastRunFinishedAt == nil || status.LastRunFinishedAt.Before(cutoff) {
		return activePerformanceIndex{}
	}
	index := activePerformanceIndex{
		now: now, start: now.Add(-time.Duration(hours) * time.Hour), finished: *status.LastRunFinishedAt,
		historyStart: now.Add(-time.Duration(max(hours, historyHours)) * time.Hour),
		history:      make(map[channelTestKey][]channelTestHistoryPoint),
	}
	if index.start.After(cutoff) {
		cutoff = index.start
	}
	index.current = aggregateChannelTests(status.ModelResults, index.finished, cutoff)
	for _, point := range status.History {
		// The most recent run is already represented by the fresh results above.
		if point.Requests <= 0 || point.TestedAt.Before(index.historyStart) || !point.TestedAt.Before(index.finished) {
			continue
		}
		key := channelTestKey{point.Model, point.Group}
		index.history[key] = append(index.history[key], point)
	}
	return index
}

func (index activePerformanceIndex) group(modelName, group string) *marketplaceUpstreamMonitorSource {
	keys := []channelTestKey{{modelName, group}}
	if group != "all" {
		keys = append(keys, channelTestKey{modelName, "all"})
	}
	var current channelTestHistoryPoint
	for _, key := range keys {
		current.add(index.current[key])
	}
	if current.Requests == 0 || current.MeasuredAt.Before(index.start) {
		return nil
	}
	metrics := current.metrics()
	source := &marketplaceUpstreamMonitorSource{
		Kind: "metrics", Groups: []string{group}, Metrics: metrics,
		Status: performanceHealth(*metrics.SuccessRate * 100), FetchedAt: current.MeasuredAt.Unix(),
		Coverage: &upstreammonitor.Coverage{
			RequestedStart: index.start.UTC().Format(time.RFC3339),
			RequestedEnd:   index.now.UTC().Format(time.RFC3339),
			DataThrough:    current.MeasuredAt.UTC().Format(time.RFC3339),
		},
	}
	// Join wildcard and explicit channels by run, not by their individual
	// completion times. Label each point with the actual last probe time.
	byRun := map[time.Time]channelTestHistoryPoint{index.finished.UTC(): current}
	for _, key := range keys {
		for _, point := range index.history[key] {
			run := point.TestedAt.UTC()
			merged := byRun[run]
			merged.add(point)
			byRun[run] = merged
		}
	}
	points := make([]channelTestHistoryPoint, 0, len(byRun))
	for _, point := range byRun {
		if !point.MeasuredAt.Before(index.historyStart) {
			points = append(points, point)
		}
	}
	slices.SortFunc(points, func(a, b channelTestHistoryPoint) int { return a.MeasuredAt.Compare(b.MeasuredAt) })
	for _, point := range points[max(0, len(points)-48):] {
		m := point.metrics()
		bucket := upstreammonitor.Bucket{
			Time:   point.MeasuredAt.UTC().Format(time.RFC3339Nano),
			Status: performanceHealth(*m.SuccessRate * 100), Metrics: m,
		}
		if !point.MeasuredAt.Before(index.start) {
			source.Buckets = append(source.Buckets, bucket)
		}
		source.HistoryBuckets = append(source.HistoryBuckets, bucket)
	}
	return source
}

func activePerformanceGroup(status channelTestStatusView, modelName, group string, now time.Time) *marketplaceUpstreamMonitorSource {
	return indexActivePerformance(status, now, 24, 24*30).group(modelName, group)
}

func summarizePerformanceGroups(groups []marketplaceUpstreamMonitorSource) modelPerformanceSummary {
	status := service.MarketplaceMonitorStatus{Status: "unknown"}
	for _, group := range groups {
		status.Add(service.MarketplaceMonitorObservation{Snapshot: upstreammonitor.Snapshot{
			Kind: group.Kind, Items: []upstreammonitor.Item{group.Item("", "")},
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
	monitorSettings := perf_metrics_setting.GetSetting()
	historyHours := performanceHistoryHours(c, hours)
	activeIndex := indexActivePerformance(completedChannelTestStatusSnapshot(), now, hours, historyHours)
	byGroup, passiveErr := localPassiveGroups(entry, group, hours, historyHours, now)
	response := modelPerformanceResponse{ModelName: name, Groups: []marketplaceUpstreamMonitorSource{}}
	priority := monitorSettings.DisplayPriorityForModel(entry.baseModel)
	batch := make(localPerformanceBatch, len(entry.groups))
	for _, group := range entry.groups {
		p := localPerformance{priority: priority, active: activeIndex.group(entry.baseModel, group)}
		if row, exists := byGroup[group]; exists {
			p.passive = &row
		}
		batch[channelTestKey{entry.baseModel, group}] = p
	}
	observations, monitorErr := batch.configured(c, now)
	for _, group := range entry.groups {
		p := batch[channelTestKey{entry.baseModel, group}]
		response.Groups = append(response.Groups, selectPerformanceGroup(observations[entry.baseModel], p.passive, p.active, group, p.priority)...)
	}
	if passiveErr != nil {
		common.SysError("failed to load passive model performance: " + passiveErr.Error())
	}
	if monitorErr != nil {
		common.SysError("failed to load configured model performance: " + monitorErr.Error())
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": response})
}

func localPassiveGroups(entry marketplaceModelScope, group string, hours, historyHours int, now time.Time) (map[string]marketplaceUpstreamMonitorSource, error) {
	passive, passiveErr := perfmetrics.Query(perfmetrics.QueryParams{Model: entry.baseModel, Group: group, Groups: entry.groups, Hours: hours})
	byGroup := make(map[string]marketplaceUpstreamMonitorSource)
	if passiveErr == nil && passive.Enabled {
		for _, row := range passive.Groups {
			byGroup[row.Group] = passivePerformanceGroup(row, passive.BucketSeconds, hours, now)
		}
	}
	// Backfill only the compact history bars for groups that already have
	// current-window metrics. A group with no current-window observations must
	// not appear with historical green bars next to an empty success rate.
	sparseGroups := make([]string, 0, len(entry.groups))
	for _, group := range entry.groups {
		if source, exists := byGroup[group]; exists && len(compactPerformanceHistory(source.Buckets)) < 48 {
			sparseGroups = append(sparseGroups, group)
		}
	}
	if historyHours > hours && len(sparseGroups) > 0 {
		history, historyErr := perfmetrics.Query(perfmetrics.QueryParams{Model: entry.baseModel, Group: group, Groups: sparseGroups, Hours: historyHours})
		if historyErr != nil {
			common.SysError("failed to load model performance history: " + historyErr.Error())
		} else {
			for _, row := range history.Groups {
				source, exists := byGroup[row.Group]
				if !exists {
					continue
				}
				source.HistoryBuckets = compactPerformanceHistory(passivePerformanceGroup(row, history.BucketSeconds, historyHours, now).Buckets)
				byGroup[row.Group] = source
			}
		}
	}
	return byGroup, passiveErr
}

// Older observations are only for preview bars. Do not add their counters to
// the current window or include them when choosing a preferred data source.
func (batch localPerformanceBatch) backfillCards(c *gin.Context, group string, now time.Time, hours, historyHours int, passiveEnabled bool) {
	if !passiveEnabled {
		return
	}
	var names []string
	for key, p := range batch {
		if key.group != group {
			continue
		}
		if p.passive != nil && len(p.passive.Buckets) < service.MarketplaceMonitorPreviewMaxBuckets &&
			!(p.priority == "active_first" && p.active != nil) {
			names = append(names, key.model)
		}
	}
	if len(names) == 0 {
		return
	}
	rows, err := model.GetPerfMetricHistory(c.Request.Context(), names, group,
		now.Unix()-int64(historyHours)*3600, now.Unix()-int64(hours)*3600, service.MarketplaceMonitorPreviewMaxBuckets)
	if err != nil {
		common.SysError("failed to load performance card history: " + err.Error())
		return
	}
	for _, row := range rows {
		source := batch[channelTestKey{row.ModelName, group}].passive
		if source == nil || row.RequestCount <= 0 {
			continue
		}
		rate := float64(row.SuccessCount) / float64(row.RequestCount)
		source.HistoryBuckets = append(source.HistoryBuckets, upstreammonitor.Bucket{
			Time: time.Unix(row.BucketTs, 0).UTC().Format(time.RFC3339), Status: performanceHealth(rate * 100),
			Metrics: upstreammonitor.Metrics{SuccessRate: performanceFloat(rate)},
		})
	}
}

func summaryCandidateGroups(entryGroups []string, requestedGroup string) []string {
	if requestedGroup != "all" {
		if slices.Contains(entryGroups, requestedGroup) {
			return []string{requestedGroup}
		}
		return nil
	}
	if slices.Contains(entryGroups, "default") {
		return []string{"default"}
	}
	if len(entryGroups) == 0 {
		return nil
	}
	groups := append([]string(nil), entryGroups...)
	slices.Sort(groups)
	return groups
}

// Cards request one local group, or "all" (which prefers "default" and falls
// back to a model's visible groups when "default" is not enabled for it).
// Each alias is projected onto its own visible groups before any selected
// measurements are returned.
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
	modelsByGroup := make(map[string]map[string][]string)
	for _, entry := range visible {
		for _, g := range summaryCandidateGroups(entry.groups, group) {
			if modelsByGroup[g] == nil {
				modelsByGroup[g] = make(map[string][]string)
			}
			modelsByGroup[g][entry.baseModel] = []string{g}
		}
	}
	if len(modelsByGroup) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"group": group, "models": map[string]modelPerformanceSummary{}}})
		return
	}
	queryGroups := make([]string, 0, len(modelsByGroup))
	for g := range modelsByGroup {
		queryGroups = append(queryGroups, g)
	}
	slices.Sort(queryGroups)

	hours, now := performanceHours(c), time.Now()
	monitorSettings := perf_metrics_setting.GetSetting()
	includeSeries := c.Query("include_series") == "1" || strings.EqualFold(c.Query("include_series"), "true")
	historyHours := performanceHistoryHours(c, hours)
	activeIndex := indexActivePerformance(completedChannelTestStatusSnapshot(), now, hours, historyHours)
	batch := make(localPerformanceBatch)
	var passiveErr error
	for _, g := range queryGroups {
		passive, err := perfmetrics.QuerySummaryAllWithOptions(hours, []string{g}, includeSeries, modelsByGroup[g])
		if err != nil && passiveErr == nil {
			passiveErr = err
		}
		if err == nil && passive.Enabled {
			for _, row := range passive.Models {
				sample := passiveSummaryGroup(g, row, hours, now)
				batch[channelTestKey{row.ModelName, g}] = localPerformance{passive: &sample}
			}
		}
		for baseModel := range modelsByGroup[g] {
			key := channelTestKey{baseModel, g}
			p := batch[key]
			p.priority = monitorSettings.DisplayPriorityForModel(baseModel)
			if p.preferred() == nil {
				p.active = activeIndex.group(baseModel, g)
			}
			batch[key] = p
		}
		if includeSeries && historyHours > hours {
			batch.backfillCards(c, g, now, hours, historyHours, err == nil && passive.Enabled)
		}
	}
	observations, monitorErr := batch.configured(c, now)
	models := make(map[string]modelPerformanceSummary)
	for name, entry := range visible {
		for _, g := range summaryCandidateGroups(entry.groups, group) {
			p := batch[channelTestKey{entry.baseModel, g}]
			selected := selectPerformanceGroup(observations[entry.baseModel], p.passive, p.active, g, p.priority)
			if len(selected) > 0 {
				summary := summarizePerformanceGroups(selected)
				summary.Group = g
				if !includeSeries {
					summary.Buckets = nil
				}
				models[name] = summary
				break
			}
		}
	}
	if passiveErr != nil {
		common.SysError("failed to load passive performance summary: " + passiveErr.Error())
	}
	if monitorErr != nil {
		common.SysError("failed to load configured performance summary: " + monitorErr.Error())
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"group": group, "models": models}})
}
