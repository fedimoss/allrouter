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
// detail views. Explicit (model, group) configurations from the admin Channel
// Monitor page take precedence; uncovered (model, group) pairs fall back to
// legacy enabled channel monitors.
func FetchMarketplaceMonitors(ctx context.Context, modelGroups map[string][]string) (map[string][]MarketplaceMonitorObservation, error) {
	return fetchMarketplaceMonitors(ctx, modelGroups, nil, true)
}

// The unified performance handlers already batch-load the local measurements.
// Other consumers can supply a request-scoped reader, never an HTTP loopback.
func FetchMarketplaceMonitorsWithLocal(ctx context.Context, modelGroups map[string][]string, local func(string, string) (upstreammonitor.Snapshot, error)) (map[string][]MarketplaceMonitorObservation, error) {
	return fetchMarketplaceMonitors(ctx, modelGroups, local, true)
}

// FetchLocalMarketplaceMonitors resolves explicitly configured local readers
// without making any outbound HTTP requests. It is used for marked leaf reads
// to prevent a monitoring request from recursively fanning out.
func FetchLocalMarketplaceMonitors(ctx context.Context, modelGroups map[string][]string, local func(string, string) (upstreammonitor.Snapshot, error)) (map[string][]MarketplaceMonitorObservation, error) {
	return fetchMarketplaceMonitors(ctx, modelGroups, local, false)
}

func fetchMarketplaceMonitors(ctx context.Context, modelGroups map[string][]string, local func(string, string) (upstreammonitor.Snapshot, error), allowRemote bool) (map[string][]MarketplaceMonitorObservation, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	byModel := make(map[string][]MarketplaceMonitorObservation)
	covered := make(map[string]map[string]bool)

	mgConfigs, err := model.ListModelGroupUpstreamMonitorConfigs(ctx)
	if err != nil {
		return nil, err
	}
	type mgJob struct {
		cfg upstreammonitor.ModelGroupConfig
	}
	matchedConfigs := make([]mgJob, 0)
	for _, cfg := range mgConfigs {
		if !cfg.Enabled {
			continue
		}
		allowedGroups := modelGroups[cfg.Model]
		if len(allowedGroups) == 0 || !slices.Contains(allowedGroups, cfg.Group) {
			continue
		}
		if covered[cfg.Model] == nil {
			covered[cfg.Model] = make(map[string]bool)
		}
		covered[cfg.Model][cfg.Group] = true
		if cfg.Mode == "local" {
			if local != nil && cfg.Validate() == nil {
				snap, err := local(cfg.Model, cfg.Group)
				byModel[cfg.Model] = append(byModel[cfg.Model], MarketplaceMonitorObservation{Groups: []string{cfg.Group}, Snapshot: snap, Failed: err != nil})
			}
			continue // Keep this pair covered: do not fall through to legacy HTTP.
		}
		if !allowRemote {
			if snap, ok := ReadCachedModelGroupUpstreamMonitor(ctx, cfg); ok {
				byModel[cfg.Model] = append(byModel[cfg.Model], MarketplaceMonitorObservation{Groups: []string{cfg.Group}, Snapshot: snap})
			}
			continue
		}
		matchedConfigs = append(matchedConfigs, mgJob{cfg: cfg})
	}

	if len(matchedConfigs) > 0 {
		type mgResult struct {
			cfg      upstreammonitor.ModelGroupConfig
			snapshot upstreammonitor.Snapshot
			err      error
		}
		mgResults := make([]mgResult, len(matchedConfigs))
		jobs := make(chan int)
		var workers sync.WaitGroup
		for range min(4, len(matchedConfigs)) {
			workers.Go(func() {
				for i := range jobs {
					cfg := matchedConfigs[i].cfg
					snap, fetchErr := FetchModelGroupUpstreamMonitorForMarketplace(ctx, cfg)
					mgResults[i] = mgResult{cfg: cfg, snapshot: snap, err: fetchErr}
				}
			})
		}
		for i := range matchedConfigs {
			jobs <- i
		}
		close(jobs)
		workers.Wait()

		for _, res := range mgResults {
			obs := MarketplaceMonitorObservation{
				Groups:   []string{res.cfg.Group},
				Snapshot: res.snapshot,
				Failed:   res.err != nil,
			}
			byModel[res.cfg.Model] = append(byModel[res.cfg.Model], obs)
		}
	}

	// Build remaining uncovered (model, group) pairs for legacy channel monitors.
	remaining := make(map[string][]string)
	for base, groups := range modelGroups {
		for _, g := range groups {
			if covered[base] != nil && covered[base][g] {
				continue
			}
			remaining[base] = append(remaining[base], g)
		}
	}
	if len(remaining) == 0 || !allowRemote {
		return byModel, nil
	}

	targets, err := model.MarketplaceMonitorTargets(ctx, remaining)
	if err != nil {
		return nil, err
	}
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

const MarketplaceMonitorPreviewMaxBuckets = 24

type MarketplaceMonitorBucketPoint struct {
	Time        string   `json:"time"`
	Status      string   `json:"status"`
	SuccessRate *float64 `json:"success_rate,omitempty"`
	HistoryOnly bool     `json:"history_only,omitempty"`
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
	CacheRate         *float64                        `json:"cache_rate,omitempty"`
	AvgTtftMs         *float64                        `json:"avg_ttft_ms,omitempty"`
	AvgLatencyMs      *float64                        `json:"avg_latency_ms,omitempty"`
	AvgTps            *float64                        `json:"avg_tps,omitempty"`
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

func extractPreviewBuckets(item upstreammonitor.Item) []MarketplaceMonitorBucketPoint {
	buckets := item.PreviewBuckets()
	if len(buckets) == 0 {
		return nil
	}
	// Another instance may use the card endpoint as its monitoring source.
	// Preserve the boundary so backfilled bars cannot affect its window average.
	var current map[string]bool
	if len(item.HistoryBuckets) > 0 {
		current = make(map[string]bool, len(item.Buckets))
		for _, b := range item.Buckets {
			current[b.Time] = true
		}
	}
	start := 0
	if len(buckets) > MarketplaceMonitorPreviewMaxBuckets {
		start = len(buckets) - MarketplaceMonitorPreviewMaxBuckets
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
			HistoryOnly: current != nil && !current[bucket.Time],
		})
	}
	return points
}

func (s *MarketplaceMonitorStatus) maybeUpdatePreview(item upstreammonitor.Item) {
	observed := item.Metrics.HasRequests == nil || *item.Metrics.HasRequests
	var rate, cacheRate, ttft, latency, tps *float64
	if observed {
		rate = cloneFloatPtr(item.Metrics.SuccessRate)
		cacheRate = cloneFloatPtr(item.Metrics.CacheRate)
		ttft = firstLatencyFloat(item.Metrics.TTFT.AvgMS, item.Metrics.TTFT.P50MS)
		latency = firstLatencyFloat(item.Metrics.Duration.AvgMS, item.Metrics.Duration.P50MS)
		tps = cloneFloatPtr(item.Metrics.TPS)
	}
	buckets := extractPreviewBuckets(item)
	if rate == nil && cacheRate == nil && ttft == nil && latency == nil && tps == nil && len(buckets) == 0 {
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
	s.CacheRate = cacheRate
	s.AvgTtftMs = ttft
	s.AvgLatencyMs = latency
	s.AvgTps = tps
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
