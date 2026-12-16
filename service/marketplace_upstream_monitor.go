package service

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
)

// Each observation represents one configured channel for one visible model.
// Several upstream rows may match it. A schedule carries no health result.
type MarketplaceMonitorObservation struct {
	Groups   []string
	Snapshot upstreammonitor.Snapshot
	Failed   bool
}

type marketplaceMonitorFetch struct {
	target   model.MarketplaceMonitorTarget
	channel  *model.Channel
	snapshot upstreammonitor.Snapshot
	err      error
}

func fetchMarketplaceMonitor(ctx context.Context, target model.MarketplaceMonitorTarget) marketplaceMonitorFetch {
	result := marketplaceMonitorFetch{target: target}
	if ctx.Err() != nil {
		result.err = ctx.Err()
		return result
	}
	channel, config, err := result.target.LoadChannel(ctx)
	if err != nil || channel == nil {
		result.err = err
		return result
	}
	result.channel = channel
	result.snapshot, result.err = FetchChannelUpstreamMonitorForMarketplace(ctx, channel, config)
	return result
}

// FetchMarketplaceMonitors uses the same read-only path for the summary and
// detail views. Only enabled monitors enter the queue. Keep channel order
// stable and account for sources still waiting when the deadline expires.
func FetchMarketplaceMonitors(ctx context.Context, modelGroups map[string][]string) (map[string][]MarketplaceMonitorObservation, error) {
	targets, err := model.MarketplaceMonitorTargets(ctx, modelGroups)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	results := make([]marketplaceMonitorFetch, len(targets))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(4, len(targets)) {
		workers.Go(func() {
			for i := range jobs {
				results[i] = fetchMarketplaceMonitor(ctx, targets[i])
			}
		})
	}
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	workers.Wait()

	byModel := make(map[string][]MarketplaceMonitorObservation)
	for _, result := range results {
		if result.err == nil && result.channel == nil {
			continue // Disabled or removed while queued.
		}
		for base, groups := range result.target.GroupsByModel {
			obs := MarketplaceMonitorObservation{Groups: groups, Failed: result.err != nil}
			if !obs.Failed {
				mapped, _, err := model.ResolveMappedModelName(result.channel.GetModelMapping(), base)
				obs.Failed = err != nil
				if !obs.Failed {
					obs.Snapshot = matchMonitorModel(result.snapshot, mapped)
				}
			}
			byModel[base] = append(byModel[base], obs)
		}
	}
	return byModel, nil
}

// Channel group IDs have already been applied by FetchChannelUpstreamMonitor.
// Match explicit model lists exactly. For unnamed Matrix groups, use the final
// mapped model family. An opaque alias cannot identify a platform in a mixed
// response. Keep the shared cache intact for other models and the admin view.
func matchMonitorModel(snapshot upstreammonitor.Snapshot, mapped string) upstreammonitor.Snapshot {
	items := snapshot.Items
	snapshot.Items = nil
	mapped = strings.TrimSpace(mapped)
	platform := monitorModelPlatform(mapped)
	mixed := false
	if snapshot.Adapter == "sub2api_matrix" && platform == "" {
		first := ""
		for _, item := range items {
			if len(item.Models) > 0 || item.Platform == "" {
				continue
			}
			current := monitorPlatform(item.Platform)
			if first != "" && first != current {
				mixed = true
				break
			}
			first = current
		}
	}
	for _, item := range items {
		if len(item.Models) > 0 {
			if !slices.ContainsFunc(item.Models, func(candidate string) bool {
				return strings.EqualFold(strings.TrimSpace(candidate), mapped)
			}) {
				continue
			}
		} else if snapshot.Adapter == "sub2api_matrix" && item.Platform != "" {
			if mixed || (platform != "" && platform != monitorPlatform(item.Platform)) {
				continue
			}
		}
		snapshot.Items = append(snapshot.Items, item)
	}
	return snapshot
}

func monitorPlatform(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "google":
		return "gemini"
	case "xai":
		return "grok"
	case "moonshot":
		return "kimi"
	case "glm", "zai":
		return "zhipu"
	case "claude":
		return "anthropic"
	}
	return name
}

func monitorModelPlatform(mapped string) string {
	name := strings.ToLower(mapped[strings.LastIndex(mapped, "/")+1:])
	family, _, _ := strings.Cut(name, "-")
	switch family {
	case "gpt", "chatgpt", "codex", "o1", "o3", "o4", "dall", "sora", "whisper":
		return "openai"
	case "claude", "gemini", "deepseek", "grok", "kimi", "moonshot", "glm":
		return monitorPlatform(family)
	}
	return ""
}

const marketplaceMonitorPreviewMaxBuckets = 24

type MarketplaceMonitorBucketPoint struct {
	Time        string   `json:"time"`
	Status      string   `json:"status"`
	SuccessRate *float64 `json:"success_rate,omitempty"`
}

// Status and source counts use a channel as the counting unit, even if the
// channel serves several local groups or publishes multiple upstream rows.
type MarketplaceMonitorStatus struct {
	Status            string                          `json:"status"`
	ConfiguredSources int                             `json:"configured_sources"`
	ObservedSources   int                             `json:"observed_sources"`
	ScheduledSources  int                             `json:"scheduled_sources"`
	FailedSources     int                             `json:"failed_sources"`
	SuccessRate       *float64                        `json:"success_rate,omitempty"`
	AvgTtftMs         *float64                        `json:"avg_ttft_ms,omitempty"`
	AvgLatencyMs      *float64                        `json:"avg_latency_ms,omitempty"`
	Buckets           []MarketplaceMonitorBucketPoint `json:"buckets,omitempty"`

	previewSeverity int
	hasPreview      bool
}

func firstLatencyFloat(values ...*float64) *float64 {
	for _, value := range values {
		if value != nil {
			v := *value
			return &v
		}
	}
	return nil
}

func cloneFloatPtr(value *float64) *float64 {
	if value == nil {
		return nil
	}
	v := *value
	return &v
}

func extractPreviewBuckets(buckets []upstreammonitor.Bucket) []MarketplaceMonitorBucketPoint {
	if len(buckets) == 0 {
		return nil
	}
	start := 0
	if len(buckets) > marketplaceMonitorPreviewMaxBuckets {
		start = len(buckets) - marketplaceMonitorPreviewMaxBuckets
	}
	slice := buckets[start:]
	points := make([]MarketplaceMonitorBucketPoint, 0, len(slice))
	for _, bucket := range slice {
		var rate *float64
		if bucket.Metrics.HasRequests == nil || *bucket.Metrics.HasRequests {
			rate = cloneFloatPtr(bucket.Metrics.SuccessRate)
		}
		points = append(points, MarketplaceMonitorBucketPoint{
			Time:        bucket.Time,
			Status:      bucket.Status,
			SuccessRate: rate,
		})
	}
	return points
}

func (s *MarketplaceMonitorStatus) maybeUpdatePreview(item upstreammonitor.Item) {
	observed := item.Metrics.HasRequests == nil || *item.Metrics.HasRequests
	var rate, ttft, latency *float64
	if observed {
		rate = cloneFloatPtr(item.Metrics.SuccessRate)
		ttft = firstLatencyFloat(item.Metrics.TTFT.AvgMS, item.Metrics.TTFT.P50MS)
		latency = firstLatencyFloat(item.Metrics.Duration.AvgMS, item.Metrics.Duration.P50MS)
	}
	buckets := extractPreviewBuckets(item.Buckets)
	if rate == nil && ttft == nil && latency == nil && len(buckets) == 0 {
		return
	}
	severity := monitorSeverity(item.Status)
	shouldReplace := !s.hasPreview ||
		severity > s.previewSeverity ||
		(severity == s.previewSeverity && s.SuccessRate == nil && rate != nil)
	if !shouldReplace {
		return
	}
	s.SuccessRate = rate
	s.AvgTtftMs = ttft
	s.AvgLatencyMs = latency
	s.Buckets = buckets
	s.previewSeverity = severity
	s.hasPreview = true
}

func (s *MarketplaceMonitorStatus) Add(obs MarketplaceMonitorObservation) {
	s.ConfiguredSources++
	switch {
	case obs.Failed:
		s.FailedSources++
	case len(obs.Snapshot.Items) == 0:
		return
	case obs.Snapshot.Kind == "schedule":
		s.ScheduledSources++
	default:
		s.ObservedSources++
		for _, item := range obs.Snapshot.Items {
			if monitorSeverity(item.Status) > monitorSeverity(s.Status) {
				s.Status = item.Status
			}
			s.maybeUpdatePreview(item)
		}
	}
}

func monitorSeverity(status string) int {
	switch status {
	case "critical":
		return 3
	case "warning":
		return 2
	case "healthy":
		return 1
	default:
		return 0
	}
}
