package upstreammonitor

import (
	"bytes"
	"encoding/json" // RawMessage only; decoding goes through common.
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type health struct {
	Overall string   `json:"overall"`
	Score   *float64 `json:"score"`
}

type matrixItem struct {
	Platform string   `json:"platform"`
	GroupID  int      `json:"group_id"`
	Name     string   `json:"group_name"`
	Model    string   `json:"model"`
	Models   []string `json:"models"`
	Metrics  Metrics  `json:"metrics"`
	Health   health   `json:"health"`
	Serving  *Serving `json:"serving"`
	Buckets  []struct {
		Start   string  `json:"bucket_start"`
		Metrics Metrics `json:"metrics"`
		Health  health  `json:"health"`
	} `json:"buckets"`
	QualityEnabled *bool `json:"quality_enabled"`
	QualityBuckets []struct {
		Start    string `json:"bucket_start"`
		Checked  int64  `json:"checked"`
		Degraded int64  `json:"degraded"`
	} `json:"quality_buckets"`
}

var errFormat = errors.New("Unrecognized upstream monitor response format")

// Parse accepts the sub2api code/data envelope, the new-api success/data
// envelope, or an unwrapped normalized response. Detection uses structure, never
// hostnames. A new provider format only needs another parser here.
func Parse(adapter string, body []byte) (*Snapshot, error) {
	return ParseWithSummaryGroup(adapter, body, "")
}

// ParseWithSummaryGroup supplies the requested group for older performance
// summaries that do not echo it. It must not relabel another group's data.
func ParseWithSummaryGroup(adapter string, body []byte, summaryGroup string) (*Snapshot, error) {
	data := bytes.TrimSpace(body)
	var envelope struct {
		Code    *int            `json:"code"`
		Success *bool           `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if len(data) == 0 {
		return nil, errFormat
	}
	if data[0] == '{' {
		if err := common.Unmarshal(data, &envelope); err != nil {
			return nil, errFormat
		}
		if (envelope.Code != nil && *envelope.Code != 0) || (envelope.Success != nil && !*envelope.Success) {
			return nil, errors.New("Upstream monitor reported an error")
		}
		if len(envelope.Data) > 0 {
			data = bytes.TrimSpace(envelope.Data)
		}
	}
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return nil, errFormat
	}
	if adapter == "" || adapter == "auto" {
		if data[0] == '[' {
			adapter = "sub2api_quality"
		} else {
			var shape struct {
				Kind        string          `json:"kind"`
				Items       json.RawMessage `json:"items"`
				GroupBy     string          `json:"group_by"`
				ModelName   string          `json:"model_name"`
				Groups      json.RawMessage `json:"groups"`
				Models      json.RawMessage `json:"models"`
				Summary     json.RawMessage `json:"summary"`
				HourlyStats json.RawMessage `json:"hourly_stats"`
				Stats       json.RawMessage `json:"stats"`
			}
			if common.Unmarshal(data, &shape) != nil {
				return nil, errFormat
			}
			switch {
			case len(shape.Items) > 0 && (shape.Kind == "metrics" || shape.Kind == "schedule"):
				adapter = "normalized"
			case len(shape.Items) > 0 && shape.GroupBy != "":
				adapter = "sub2api_matrix"
			case shape.ModelName != "" && len(shape.Groups) > 0, len(shape.Models) > 0 && shape.Models[0] == '{':
				adapter = ModelPerformanceAdapter
			case len(shape.Summary) > 0 || len(shape.HourlyStats) > 0 || len(shape.Stats) > 0:
				adapter = "newapi_monitor_stats"
			case looksLikeNewAPIMonitorStatsMap(data):
				adapter = "newapi_monitor_stats"
			default:
				return nil, errFormat
			}
		}
	}
	var result *Snapshot
	var err error
	switch adapter {
	case ModelPerformanceAdapter:
		result, err = parseModelPerformance(data, summaryGroup)
	case "sub2api_matrix":
		result, err = parseMatrix(data)
	case "newapi_monitor_stats":
		result, err = parseNewAPIMonitorStats(data)
	case "sub2api_quality":
		result, err = parseQuality(data)
	case "normalized":
		result = &Snapshot{}
		if common.Unmarshal(data, result) != nil || (result.Kind != "metrics" && result.Kind != "schedule") || result.Items == nil {
			err = errFormat
		}
	default:
		err = errors.New("Unsupported upstream monitor format")
	}
	if err != nil {
		return nil, err
	}
	result.Adapter = adapter
	result.TotalItems = len(result.Items)
	result.Cached = false
	if result.Items == nil {
		result.Items = []Item{}
	}
	for i := range result.Items {
		item := &result.Items[i]
		if result.Kind == "schedule" {
			// A schedule is configuration, even if a third-party normalized source
			// accidentally includes metric fields alongside the schedule.
			item.Status = "unknown"
			item.Serving = nil
			item.Score = nil
			item.Metrics = Metrics{}
			item.Buckets = nil
			item.HistoryBuckets = nil
			item.QualityEnabled = nil
			item.QualityBuckets = nil
		}
		if (item.GroupID <= 0 && item.Name == "" && item.Platform == "") || !validMetrics(item.Metrics) || !validNumber(item.Score, 100) {
			return nil, errFormat
		}
		item.Status = normalizeStatus(item.Status)
		if s := item.Serving; s != nil {
			s.State = strings.ToLower(strings.TrimSpace(s.State))
			if s.State != "available" && s.State != "unavailable" {
				s.State = "unknown"
			}
			if !validTimestamp(s.CheckedAt) {
				s.CheckedAt = ""
			}
		}
		if item.Schedule != nil {
			if item.Schedule.IntervalMinutes != nil && *item.Schedule.IntervalMinutes < 0 {
				return nil, errFormat
			}
			if item.Schedule.NextRunAt != "" && !validTimestamp(item.Schedule.NextRunAt) {
				return nil, errFormat
			}
		}
		for _, buckets := range [][]Bucket{item.Buckets, item.HistoryBuckets} {
			for j := range buckets {
				if !validTimestamp(buckets[j].Time) || !validMetrics(buckets[j].Metrics) || !validNumber(buckets[j].Score, 100) {
					return nil, errFormat
				}
				buckets[j].Status = normalizeStatus(buckets[j].Status)
			}
			sort.SliceStable(buckets, func(i, j int) bool { return timestampBefore(buckets[i].Time, buckets[j].Time) })
		}
		for _, bucket := range item.QualityBuckets {
			if !validTimestamp(bucket.Time) || bucket.Checked < 0 || bucket.Degraded < 0 || bucket.Degraded > bucket.Checked {
				return nil, errFormat
			}
		}
		sort.SliceStable(item.QualityBuckets, func(i, j int) bool { return timestampBefore(item.QualityBuckets[i].Time, item.QualityBuckets[j].Time) })
	}
	return result, nil
}

func validTimestamp(value string) bool {
	_, err := time.Parse(time.RFC3339Nano, value)
	return err == nil
}

func timestampBefore(left, right string) bool {
	l, _ := time.Parse(time.RFC3339Nano, left)
	r, _ := time.Parse(time.RFC3339Nano, right)
	return l.Before(r)
}

func validNumber(value *float64, maximum float64) bool {
	return value == nil || (!math.IsNaN(*value) && !math.IsInf(*value, 0) && *value >= 0 && *value <= maximum)
}

func validMetrics(metrics Metrics) bool {
	if !validNumber(metrics.TPS, math.MaxFloat64) {
		return false
	}
	if metrics.RequestCount != nil && *metrics.RequestCount < 0 {
		return false
	}
	if !validNumber(metrics.SuccessRate, 1) || !validNumber(metrics.RawSuccessRate, 1) || !validNumber(metrics.ErrorRate, 1) || !validNumber(metrics.CacheRate, 1) {
		return false
	}
	for _, latency := range []Latency{metrics.TTFT, metrics.Duration} {
		for _, value := range []*float64{latency.P50MS, latency.P90MS, latency.P95MS, latency.AvgMS} {
			if !validNumber(value, math.MaxFloat64) {
				return false
			}
		}
	}
	return true
}

func parseMatrix(data []byte) (*Snapshot, error) {
	var matrix struct {
		GroupBy  string       `json:"group_by"`
		Coverage *Coverage    `json:"coverage"`
		Items    []matrixItem `json:"items"`
	}
	if common.Unmarshal(data, &matrix) != nil || matrix.Items == nil {
		return nil, errFormat
	}
	result := &Snapshot{Kind: "metrics", Coverage: matrix.Coverage}
	for _, entry := range matrix.Items {
		if entry.GroupID <= 0 && entry.Platform == "" && entry.Name == "" {
			return nil, errFormat
		}
		models := entry.Models
		if entry.Model != "" {
			found := false
			for _, name := range models {
				if name == entry.Model {
					found = true
					break
				}
			}
			if !found {
				models = append([]string{entry.Model}, models...)
			}
		}
		item := Item{
			GroupID: entry.GroupID, Name: entry.Name, Platform: entry.Platform, Models: models,
			Status: entry.Health.Overall, Score: entry.Health.Score, Serving: entry.Serving,
			Metrics: entry.Metrics, QualityEnabled: entry.QualityEnabled,
		}
		for _, bucket := range entry.Buckets {
			item.Buckets = append(item.Buckets, Bucket{Time: bucket.Start, Metrics: bucket.Metrics, Status: bucket.Health.Overall, Score: bucket.Health.Score})
		}
		for _, bucket := range entry.QualityBuckets {
			item.QualityBuckets = append(item.QualityBuckets, QualityBucket{Time: bucket.Start, Checked: bucket.Checked, Degraded: bucket.Degraded})
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

func parseQuality(data []byte) (*Snapshot, error) {
	var groups []struct {
		GroupID         int      `json:"group_id"`
		Model           string   `json:"model"`
		Models          []string `json:"models"`
		Enabled         *bool    `json:"enabled"`
		IntervalMinutes *int     `json:"interval_minutes"`
		NextRunAt       string   `json:"next_run_at"`
	}
	if common.Unmarshal(data, &groups) != nil || groups == nil {
		return nil, errFormat
	}
	result := &Snapshot{Kind: "schedule"}
	for _, group := range groups {
		if group.GroupID <= 0 || group.Enabled == nil || group.IntervalMinutes == nil {
			return nil, errFormat
		}
		models := group.Models
		if group.Model != "" {
			found := false
			for _, name := range models {
				found = found || name == group.Model
			}
			if !found {
				models = append([]string{group.Model}, models...)
			}
		}
		result.Items = append(result.Items, Item{GroupID: group.GroupID, Name: fmt.Sprintf("#%d", group.GroupID), Models: models, Status: "unknown", Schedule: &Schedule{Enabled: group.Enabled, IntervalMinutes: group.IntervalMinutes, NextRunAt: group.NextRunAt}})
	}
	return result, nil
}

func normalizeStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "healthy":
		return "healthy"
	case "warning":
		return "warning"
	case "critical":
		return "critical"
	default:
		return "unknown"
	}
}

func FilterGroups(snapshot Snapshot, groupIDs []int) Snapshot {
	if len(groupIDs) == 0 {
		return snapshot
	}
	allowed := make(map[int]bool, len(groupIDs))
	for _, id := range groupIDs {
		allowed[id] = true
	}
	items := make([]Item, 0)
	for _, item := range snapshot.Items {
		if allowed[item.GroupID] {
			items = append(items, item)
		}
	}
	snapshot.Items = items
	return snapshot
}

func FilterItemsByNames(snapshot Snapshot, names []string) Snapshot {
	if len(names) == 0 {
		return snapshot
	}
	allowed := make(map[string]bool, len(names))
	for _, name := range names {
		trimmed := strings.ToLower(strings.TrimSpace(name))
		if trimmed != "" {
			allowed[trimmed] = true
		}
	}
	if len(allowed) == 0 {
		return snapshot
	}
	items := make([]Item, 0)
	for _, item := range snapshot.Items {
		if allowed[strings.ToLower(strings.TrimSpace(item.Name))] {
			items = append(items, item)
		}
	}
	snapshot.Items = items
	return snapshot
}

// FilterGroupSelectors keeps items matching either an upstream numeric
// group_id (sub2api) or an upstream group/channel name (new-api, normalized,
// or sub2api). Numeric selectors also match string names when GroupID == 0.
func FilterGroupSelectors(snapshot Snapshot, groupIDs []int, groupNames []string) Snapshot {
	if len(groupIDs) == 0 && len(groupNames) == 0 {
		return snapshot
	}
	allowedIDs := make(map[int]bool, len(groupIDs))
	allowedIDStrings := make(map[string]bool, len(groupIDs))
	for _, id := range groupIDs {
		if id > 0 {
			allowedIDs[id] = true
			allowedIDStrings[strconv.Itoa(id)] = true
		}
	}
	allowedNames := make(map[string]bool, len(groupNames))
	for _, name := range groupNames {
		trimmed := strings.ToLower(strings.TrimSpace(name))
		if trimmed != "" {
			allowedNames[trimmed] = true
		}
	}
	if len(allowedIDs) == 0 && len(allowedNames) == 0 {
		return snapshot
	}
	items := make([]Item, 0)
	for _, item := range snapshot.Items {
		trimmedName := strings.TrimSpace(item.Name)
		if (item.GroupID > 0 && allowedIDs[item.GroupID]) ||
			(trimmedName != "" && allowedNames[strings.ToLower(trimmedName)]) ||
			(item.GroupID == 0 && trimmedName != "" && allowedIDStrings[trimmedName]) {
			items = append(items, item)
		}
	}
	snapshot.Items = items
	return snapshot
}

type newAPIMonitorStatRow struct {
	HourTimestamp int64    `json:"hour_timestamp"`
	Timestamp     int64    `json:"timestamp"`
	TotalCount    *int64   `json:"total_count"`
	Total         *int64   `json:"total"`
	SuccessCount  *int64   `json:"success_count"`
	Success       *int64   `json:"success"`
	FailCount     *int64   `json:"fail_count"`
	Failed        *int64   `json:"failed"`
	SuccessRate   *float64 `json:"success_rate"`
	AvgLatency    *float64 `json:"avg_latency"`
	CacheHitRate  *float64 `json:"cache_hit_rate"`
	AvgFirstToken *float64 `json:"avg_first_token"`
}

type newAPIMonitorGroupStats struct {
	Stats       []newAPIMonitorStatRow `json:"stats"`
	HourlyStats []newAPIMonitorStatRow `json:"hourly_stats"`
	Summary     *newAPIMonitorStatRow  `json:"summary"`
}

func (r newAPIMonitorStatRow) ts() int64 {
	if r.HourTimestamp > 0 {
		return r.HourTimestamp
	}
	return r.Timestamp
}

func (r newAPIMonitorStatRow) total() int64 {
	if r.TotalCount != nil {
		return *r.TotalCount
	}
	if r.Total != nil {
		return *r.Total
	}
	return 0
}

func (r newAPIMonitorStatRow) fail() (int64, bool) {
	if r.FailCount != nil {
		return *r.FailCount, true
	}
	if r.Failed != nil {
		return *r.Failed, true
	}
	return 0, false
}

func (r newAPIMonitorStatRow) toMetrics() (Metrics, string) {
	total := r.total()
	if total <= 0 {
		hasReq := false
		return Metrics{HasRequests: &hasReq}, "unknown"
	}
	hasReq := true
	reqCount := total
	var successRate *float64
	if r.SuccessRate != nil && !math.IsNaN(*r.SuccessRate) && !math.IsInf(*r.SuccessRate, 0) {
		v := math.Max(0, math.Min(1, *r.SuccessRate/100.0))
		successRate = &v
	}
	var errorRate *float64
	if fails, ok := r.fail(); ok && fails >= 0 && total > 0 {
		v := math.Max(0, math.Min(1, float64(fails)/float64(total)))
		errorRate = &v
	} else if successRate != nil {
		v := math.Max(0, math.Min(1, 1.0-*successRate))
		errorRate = &v
	}
	var cacheRate *float64
	if r.CacheHitRate != nil && !math.IsNaN(*r.CacheHitRate) && !math.IsInf(*r.CacheHitRate, 0) {
		v := math.Max(0, math.Min(1, *r.CacheHitRate/100.0))
		cacheRate = &v
	}
	var durationMs *float64
	if r.AvgLatency != nil && !math.IsNaN(*r.AvgLatency) && !math.IsInf(*r.AvgLatency, 0) && *r.AvgLatency >= 0 {
		v := *r.AvgLatency * 1000.0
		durationMs = &v
	}
	var ttftMs *float64
	if r.AvgFirstToken != nil && !math.IsNaN(*r.AvgFirstToken) && !math.IsInf(*r.AvgFirstToken, 0) && *r.AvgFirstToken >= 0 {
		v := *r.AvgFirstToken * 1000.0
		ttftMs = &v
	}
	return Metrics{
		HasRequests:  &hasReq,
		RequestCount: &reqCount,
		SuccessRate:  successRate,
		ErrorRate:    errorRate,
		CacheRate:    cacheRate,
		TTFT:         Latency{AvgMS: ttftMs},
		Duration:     Latency{AvgMS: durationMs},
	}, deriveStatusFromFraction(successRate)
}

func isNewAPIGroupStatsObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var probe struct {
		Stats       json.RawMessage `json:"stats"`
		HourlyStats json.RawMessage `json:"hourly_stats"`
		Summary     json.RawMessage `json:"summary"`
	}
	if common.Unmarshal(trimmed, &probe) != nil {
		return false
	}
	return len(probe.Stats) > 0 || len(probe.HourlyStats) > 0 || len(probe.Summary) > 0
}

func looksLikeNewAPIMonitorStatsMap(data []byte) bool {
	if len(data) == 0 || data[0] != '{' {
		return false
	}
	var top map[string]json.RawMessage
	if common.Unmarshal(data, &top) != nil || len(top) == 0 {
		return false
	}
	for _, rawVal := range top {
		if isNewAPIGroupStatsObject(rawVal) {
			return true
		}
		trimmed := bytes.TrimSpace(rawVal)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			var nested map[string]json.RawMessage
			if common.Unmarshal(trimmed, &nested) == nil {
				for _, inner := range nested {
					if isNewAPIGroupStatsObject(inner) {
						return true
					}
				}
			}
		}
	}
	return false
}

func buildNewAPIMonitorItem(modelName, groupName string, entry newAPIMonitorGroupStats, minTs, maxTs *int64) Item {
	var metrics Metrics
	status := "unknown"
	if entry.Summary != nil {
		metrics, status = entry.Summary.toMetrics()
	}
	rows := entry.Stats
	if len(rows) == 0 {
		rows = entry.HourlyStats
	}
	buckets := make([]Bucket, 0, len(rows))
	for _, row := range rows {
		ts := row.ts()
		if ts <= 0 {
			continue
		}
		if *minTs == 0 || ts < *minTs {
			*minTs = ts
		}
		if ts > *maxTs {
			*maxTs = ts
		}
		bMetrics, bStatus := row.toMetrics()
		buckets = append(buckets, Bucket{
			Time:    time.Unix(ts, 0).UTC().Format(time.RFC3339),
			Status:  bStatus,
			Metrics: bMetrics,
		})
	}
	var models []string
	if strings.TrimSpace(modelName) != "" {
		models = []string{strings.TrimSpace(modelName)}
	}
	name := strings.TrimSpace(groupName)
	if name == "" {
		name = "default"
	}
	return Item{
		Name:    name,
		Models:  models,
		Status:  status,
		Metrics: metrics,
		Buckets: buckets,
	}
}

func sortNewAPIMonitorItems(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		var mi, mj string
		if len(items[i].Models) > 0 {
			mi = items[i].Models[0]
		}
		if len(items[j].Models) > 0 {
			mj = items[j].Models[0]
		}
		if mi != mj {
			return mi < mj
		}
		var ri, rj int64
		if items[i].Metrics.RequestCount != nil {
			ri = *items[i].Metrics.RequestCount
		}
		if items[j].Metrics.RequestCount != nil {
			rj = *items[j].Metrics.RequestCount
		}
		if ri != rj {
			return ri > rj
		}
		return items[i].Name < items[j].Name
	})
}

// parseNewAPIMonitorStats parses the new-api /api/monitor/stats/model protocol:
//   - Shape A (full): { "<model>": { "<group>": { "stats": [...], "summary": {...} } } }
//   - Shape B (single-model map): { "<group>": { "stats": [...], "summary": {...} } }
//   - Shape C (single-entry object): { "model": "...", "channel": "...", "summary": {...}, "hourly_stats": [...] }
func parseNewAPIMonitorStats(data []byte) (*Snapshot, error) {
	if len(data) == 0 || data[0] != '{' {
		return nil, errFormat
	}
	var minTs, maxTs int64
	items := make([]Item, 0)

	// Shape C: single-entry object with top-level summary/stats/hourly_stats.
	if isNewAPIGroupStatsObject(data) {
		var single struct {
			Model       string                 `json:"model"`
			Channel     string                 `json:"channel"`
			Group       string                 `json:"group"`
			Summary     *newAPIMonitorStatRow  `json:"summary"`
			Stats       []newAPIMonitorStatRow `json:"stats"`
			HourlyStats []newAPIMonitorStatRow `json:"hourly_stats"`
		}
		if common.Unmarshal(data, &single) != nil {
			return nil, errFormat
		}
		groupName := single.Channel
		if groupName == "" {
			groupName = single.Group
		}
		items = append(items, buildNewAPIMonitorItem(single.Model, groupName, newAPIMonitorGroupStats{
			Stats:       single.Stats,
			HourlyStats: single.HourlyStats,
			Summary:     single.Summary,
		}, &minTs, &maxTs))
	} else {
		var top map[string]json.RawMessage
		if common.Unmarshal(data, &top) != nil || len(top) == 0 {
			return nil, errFormat
		}
		topKeys := make([]string, 0, len(top))
		hasNamedModel := false
		for k := range top {
			topKeys = append(topKeys, k)
			if strings.TrimSpace(k) != "" {
				hasNamedModel = true
			}
		}
		sort.Strings(topKeys)

		for _, topKey := range topKeys {
			rawVal := top[topKey]
			// Shape B: direct group -> {stats, summary}
			if isNewAPIGroupStatsObject(rawVal) {
				var entry newAPIMonitorGroupStats
				if common.Unmarshal(rawVal, &entry) != nil {
					continue
				}
				items = append(items, buildNewAPIMonitorItem("", topKey, entry, &minTs, &maxTs))
				continue
			}
			// Shape A: model -> { group -> {stats, summary} }
			if strings.TrimSpace(topKey) == "" && hasNamedModel {
				continue
			}
			var groupsMap map[string]newAPIMonitorGroupStats
			if common.Unmarshal(rawVal, &groupsMap) != nil || len(groupsMap) == 0 {
				continue
			}
			groupKeys := make([]string, 0, len(groupsMap))
			for gk := range groupsMap {
				groupKeys = append(groupKeys, gk)
			}
			sort.Strings(groupKeys)
			for _, gk := range groupKeys {
				entry := groupsMap[gk]
				if entry.Summary == nil && len(entry.Stats) == 0 && len(entry.HourlyStats) == 0 {
					continue
				}
				items = append(items, buildNewAPIMonitorItem(topKey, gk, entry, &minTs, &maxTs))
			}
		}
	}

	if len(items) == 0 {
		return nil, errFormat
	}
	sortNewAPIMonitorItems(items)
	var coverage *Coverage
	if minTs > 0 && maxTs > 0 {
		bucketSec := 3600
		startStr := time.Unix(minTs, 0).UTC().Format(time.RFC3339)
		endStr := time.Unix(maxTs+int64(bucketSec), 0).UTC().Format(time.RFC3339)
		coverage = &Coverage{
			RequestedStart: startStr,
			RequestedEnd:   endStr,
			CoverageStart:  startStr,
			DataThrough:    endStr,
			BucketSeconds:  &bucketSec,
		}
	}
	return &Snapshot{
		Kind:     "metrics",
		Coverage: coverage,
		Items:    items,
	}, nil
}
