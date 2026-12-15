package upstreammonitor

import (
	"bytes"
	"encoding/json" // RawMessage only; decoding goes through common.
	"errors"
	"fmt"
	"math"
	"sort"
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
				Kind    string          `json:"kind"`
				Items   json.RawMessage `json:"items"`
				GroupBy string          `json:"group_by"`
			}
			if common.Unmarshal(data, &shape) != nil || len(shape.Items) == 0 {
				return nil, errFormat
			}
			switch {
			case shape.Kind == "metrics" || shape.Kind == "schedule":
				adapter = "normalized"
			case shape.GroupBy != "":
				adapter = "sub2api_matrix"
			default:
				return nil, errFormat
			}
		}
	}
	var result *Snapshot
	var err error
	switch adapter {
	case "sub2api_matrix":
		result, err = parseMatrix(data)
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
		for j := range item.Buckets {
			if !validTimestamp(item.Buckets[j].Time) || !validMetrics(item.Buckets[j].Metrics) || !validNumber(item.Buckets[j].Score, 100) {
				return nil, errFormat
			}
			item.Buckets[j].Status = normalizeStatus(item.Buckets[j].Status)
		}
		for _, bucket := range item.QualityBuckets {
			if !validTimestamp(bucket.Time) || bucket.Checked < 0 || bucket.Degraded < 0 || bucket.Degraded > bucket.Checked {
				return nil, errFormat
			}
		}
		sort.SliceStable(item.Buckets, func(i, j int) bool { return timestampBefore(item.Buckets[i].Time, item.Buckets[j].Time) })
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
