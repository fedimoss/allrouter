package upstreammonitor

import (
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const ModelPerformanceAdapter = "newapi_model_performance"

// ModelPerformanceGroup is the public /api/model-performance wire format.
// Internal channel identities and upstream configuration do not belong here.
type ModelPerformanceGroup struct {
	Kind           string          `json:"kind"`
	Groups         []string        `json:"groups"`
	Status         string          `json:"status"`
	Serving        *Serving        `json:"serving,omitempty"`
	Score          *float64        `json:"score,omitempty"`
	Metrics        Metrics         `json:"metrics"`
	Buckets        []Bucket        `json:"buckets,omitempty"`
	HistoryBuckets []Bucket        `json:"history_buckets,omitempty"`
	QualityBuckets []QualityBucket `json:"quality_buckets,omitempty"`
	Schedule       *Schedule       `json:"schedule,omitempty"`
	Coverage       *Coverage       `json:"coverage,omitempty"`
	FetchedAt      int64           `json:"fetched_at"`
	Cached         bool            `json:"cached"`
}

func (g ModelPerformanceGroup) Item(model, group string) Item {
	return Item{
		Name: group, Models: []string{model}, Status: g.Status, Serving: g.Serving,
		Score: g.Score, Metrics: g.Metrics, Buckets: g.Buckets, HistoryBuckets: g.HistoryBuckets,
		QualityBuckets: g.QualityBuckets, Coverage: g.Coverage, Schedule: g.Schedule,
	}
}

func (item Item) Group(snapshot Snapshot, groups []string) ModelPerformanceGroup {
	coverage := item.Coverage
	if coverage == nil {
		coverage = snapshot.Coverage
	}
	return ModelPerformanceGroup{
		Kind: snapshot.Kind, Groups: groups, Status: item.Status, Serving: item.Serving,
		Score: item.Score, Metrics: item.Metrics, Buckets: item.Buckets, HistoryBuckets: item.HistoryBuckets,
		QualityBuckets: item.QualityBuckets, Schedule: item.Schedule, Coverage: coverage,
		FetchedAt: snapshot.FetchedAt, Cached: snapshot.Cached,
	}
}

type performanceCard struct {
	Status      string   `json:"status"`
	SuccessRate *float64 `json:"success_rate"`
	CacheRate   *float64 `json:"cache_rate"`
	AvgTTFT     *float64 `json:"avg_ttft_ms"`
	AvgLatency  *float64 `json:"avg_latency_ms"`
	AvgTPS      *float64 `json:"avg_tps"`
	Buckets     []struct {
		Time        string   `json:"time"`
		Status      string   `json:"status"`
		SuccessRate *float64 `json:"success_rate"`
		HistoryOnly bool     `json:"history_only"`
	} `json:"buckets"`
}

func parseModelPerformance(data []byte, requestedGroup string) (*Snapshot, error) {
	var wire struct {
		ModelName string                     `json:"model_name"`
		Groups    []ModelPerformanceGroup    `json:"groups"`
		Group     string                     `json:"group"`
		Models    map[string]performanceCard `json:"models"`
	}
	if common.Unmarshal(data, &wire) != nil {
		return nil, errFormat
	}
	result := &Snapshot{Kind: "metrics"}
	if wire.Models != nil {
		if wire.Groups != nil || wire.ModelName != "" {
			return nil, errFormat
		}
		group := strings.TrimSpace(wire.Group)
		if requestedGroup != "" {
			if group != "" && group != requestedGroup {
				return nil, errFormat
			}
			group = requestedGroup
		}
		if group == "" {
			group = "default"
		}
		for model, row := range wire.Models {
			if strings.TrimSpace(model) == "" || row.Status == "" {
				return nil, errFormat
			}
			item := Item{Name: group, Models: []string{model}, Status: row.Status, Metrics: Metrics{
				SuccessRate: row.SuccessRate, CacheRate: row.CacheRate, TPS: row.AvgTPS,
				Duration: Latency{AvgMS: row.AvgLatency}, TTFT: Latency{AvgMS: row.AvgTTFT},
			}}
			for _, point := range row.Buckets {
				bucket := Bucket{Time: point.Time, Status: point.Status, Metrics: Metrics{SuccessRate: point.SuccessRate}}
				if point.HistoryOnly {
					item.HistoryBuckets = append(item.HistoryBuckets, bucket)
				} else {
					item.Buckets = append(item.Buckets, bucket)
				}
			}
			result.Items = append(result.Items, item)
		}
		slices.SortFunc(result.Items, func(a, b Item) int { return strings.Compare(a.Models[0], b.Models[0]) })
		return result, nil
	}
	model := strings.TrimSpace(wire.ModelName)
	if model == "" || wire.Groups == nil {
		return nil, errFormat
	}
	for _, row := range wire.Groups {
		if row.Kind == "schedule" {
			continue // Configuration is not a health measurement.
		}
		// This API returns one local group per row, even for group=all.
		if row.Kind != "metrics" || len(row.Groups) != 1 || strings.TrimSpace(row.Groups[0]) == "" {
			return nil, errFormat
		}
		if c := row.Coverage; c != nil {
			for _, ts := range []string{c.RequestedStart, c.RequestedEnd, c.CoverageStart, c.DataThrough, c.ComputedAt} {
				if ts != "" && !validTimestamp(ts) {
					return nil, errFormat
				}
			}
		}
		result.Items = append(result.Items, row.Item(model, strings.TrimSpace(row.Groups[0])))
	}
	if len(result.Items) == 1 {
		result.Coverage = result.Items[0].Coverage
	}
	return result, nil
}

// PreviewBuckets joins older history and current-window samples for the
// compact card only. Never extend the chart window or change current metrics.
func (item Item) PreviewBuckets() []Bucket {
	if len(item.HistoryBuckets) == 0 {
		return item.Buckets
	}
	byTime := make(map[time.Time]Bucket, len(item.HistoryBuckets)+len(item.Buckets))
	for _, list := range [][]Bucket{item.HistoryBuckets, item.Buckets} {
		for _, b := range list {
			at, err := time.Parse(time.RFC3339Nano, b.Time)
			if err == nil && (b.Metrics.HasRequests == nil || *b.Metrics.HasRequests) {
				byTime[at.UTC()] = b
			}
		}
	}
	times := make([]time.Time, 0, len(byTime))
	for at := range byTime {
		times = append(times, at)
	}
	slices.SortFunc(times, time.Time.Compare)
	points := make([]Bucket, 0, len(times))
	for _, at := range times {
		points = append(points, byTime[at])
	}
	return points
}
