package controller

import (
	"time"

	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/gin-gonic/gin"
)

// A monitor read is a leaf, not another fan-out. This flag never grants access:
// public endpoints still resolve visibility and aliases before selecting data.
func isMonitorRead(c *gin.Context) bool {
	return c.GetHeader(service.MonitorReadHeader) == "1"
}

func readMarketplaceMonitors(c *gin.Context, groups map[string][]string, summary bool) (map[string][]service.MarketplaceMonitorObservation, error) {
	local := newLocalMonitorReader(summary)
	if isMonitorRead(c) {
		return service.FetchLocalMarketplaceMonitors(c.Request.Context(), groups, local)
	}
	return service.FetchMarketplaceMonitorsWithLocal(c.Request.Context(), groups, local)
}

// A performance request already loaded both local sources, with the caller's
// window and visible groups. An explicit local monitor must reuse that data,
// not run a second query with the management preview's default window.
type localPerformance struct {
	passive, active *marketplaceUpstreamMonitorSource
	priority        string
}

func (p localPerformance) preferred() *marketplaceUpstreamMonitorSource {
	if p.priority == "active_first" {
		return p.active
	}
	if p.priority == "passive_first" && p.passive != nil && hasPerformanceMetrics(*p.passive) {
		return p.passive
	}
	return nil
}

func (p localPerformance) snapshot(modelName, group string, now time.Time, err error) (upstreammonitor.Snapshot, error) {
	selected := selectPerformanceGroup(nil, p.passive, p.active, group, p.priority)
	snap := upstreammonitor.Snapshot{Adapter: upstreammonitor.ModelPerformanceAdapter, Kind: "metrics", FetchedAt: now.Unix(), Items: []upstreammonitor.Item{}}
	if len(selected) == 0 {
		return snap, err
	}
	source := selected[0]
	snap.Items = append(snap.Items, source.Item(modelName, group))
	snap.TotalItems, snap.Coverage, snap.FetchedAt = 1, source.Coverage, source.FetchedAt
	return snap, nil
}

type localPerformanceBatch map[channelTestKey]localPerformance

func (batch localPerformanceBatch) configured(c *gin.Context, now time.Time) (map[string][]service.MarketplaceMonitorObservation, error) {
	remaining := make(map[string][]string)
	for key, p := range batch {
		if p.preferred() == nil {
			remaining[key.model] = append(remaining[key.model], key.group)
		}
	}
	if len(remaining) == 0 {
		return nil, nil
	}
	local := func(modelName, group string) (upstreammonitor.Snapshot, error) {
		return batch[channelTestKey{modelName, group}].snapshot(modelName, group, now, nil)
	}
	if isMonitorRead(c) {
		return service.FetchLocalMarketplaceMonitors(c.Request.Context(), remaining, local)
	}
	return service.FetchMarketplaceMonitorsWithLocal(c.Request.Context(), remaining, local)
}

// Used by management previews and legacy monitor views only. The unified
// performance endpoints already read these measurements directly. This reader
// is used synchronously within one request; batch card queries once per group.
func newLocalMonitorReader(summary bool) func(string, string) (upstreammonitor.Snapshot, error) {
	now := time.Now()
	setting := perf_metrics_setting.GetSetting()
	var index *activePerformanceIndex
	byGroup := make(map[string]map[string]marketplaceUpstreamMonitorSource)
	queryErrors := make(map[string]error)
	return func(modelName, group string) (upstreammonitor.Snapshot, error) {
		if index == nil {
			active := indexActivePerformance(completedChannelTestStatusSnapshot(), now, 24, 24*30)
			index = &active
		}
		active := index.group(modelName, group)
		priority := setting.DisplayPriorityForModel(modelName)
		var passive *marketplaceUpstreamMonitorSource
		var err error
		if setting.Enabled && (priority != "active_first" || active == nil) {
			if summary {
				if _, ok := byGroup[group]; !ok {
					rows, queryErr := perfmetrics.QuerySummaryAllWithOptions(24, []string{group}, true)
					queryErrors[group] = queryErr
					byGroup[group] = make(map[string]marketplaceUpstreamMonitorSource)
					for _, row := range rows.Models {
						byGroup[group][row.ModelName] = passiveSummaryGroup(group, row, 24, now)
					}
				}
				err = queryErrors[group]
				if sample, ok := byGroup[group][modelName]; ok {
					passive = &sample
				}
			} else {
				scope := marketplaceModelScope{baseModel: modelName, groups: []string{group}}
				rows, queryErr := localPassiveGroups(scope, group, 24, 24*30, now)
				err = queryErr
				if sample, ok := rows[group]; ok {
					passive = &sample
				}
			}
		}
		p := localPerformance{passive: passive, active: active, priority: priority}
		return p.snapshot(modelName, group, now, err)
	}
}
