package perfmetrics

import (
	"context"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
)

var hotBuckets sync.Map
var initOnce sync.Once

// seriesSchema is a stable client cache/schema marker. Do not change it when
// hiding fields or making response-only privacy hardening changes.
const seriesSchema = "dbcd0a3c01b55203"

func Init() {
	initOnce.Do(func() { go flushLoop() })
}

func RecordRelaySample(info *relaycommon.RelayInfo, success bool, outputTokens int64) {
	if info == nil {
		return
	}
	now := time.Now()
	hasTtft := success && info.IsStream && info.HasSendResponse()
	ttftMs := int64(0)
	if hasTtft {
		ttftMs = info.FirstResponseTime.Sub(info.StartTime).Milliseconds()
	}
	latencyMs := now.Sub(info.StartTime).Milliseconds()
	generationMs := latencyMs
	if hasTtft {
		generationMs = now.Sub(info.FirstResponseTime).Milliseconds()
	}
	if generationMs <= 0 {
		generationMs = latencyMs
	}
	if !success {
		outputTokens = 0
	}
	Record(Sample{
		Model:        info.OriginModelName,
		Group:        info.UsingGroup,
		LatencyMs:    latencyMs,
		TtftMs:       ttftMs,
		HasTtft:      hasTtft,
		Success:      success,
		OutputTokens: outputTokens,
		GenerationMs: generationMs,
	})
}

func Record(sample Sample) {
	setting := perf_metrics_setting.GetSetting()
	if !setting.ShouldCollectModel(sample.Model) {
		return
	}
	if sample.Group == "" {
		sample.Group = "default"
	}
	if sample.LatencyMs < 0 {
		sample.LatencyMs = 0
	}

	key := bucketKey{
		model:    sample.Model,
		group:    sample.Group,
		bucketTs: bucketStart(time.Now().Unix()),
	}
	actual, _ := hotBuckets.LoadOrStore(key, &atomicBucket{})
	actual.(*atomicBucket).add(sample)
	// Persist node-local deltas in the flush loop. A shared Redis total must
	// never be added on top of those rows, which would double-count requests.
}

func Query(params QueryParams) (QueryResult, error) {
	if !perf_metrics_setting.GetSetting().Enabled {
		return buildQueryResult(params.Model, nil), nil
	}
	if params.Hours <= 0 {
		params.Hours = 24
	}
	if params.Hours > 24*30 {
		params.Hours = 24 * 30
	}
	endTs := time.Now().Unix()
	startTs := endTs - int64(params.Hours)*3600
	allowedGroups := allowedGroupSet(params.Groups)

	flushMu.RLock()
	defer flushMu.RUnlock()
	merged := map[bucketKey]counters{}
	rows, err := model.GetPerfMetrics(params.Model, params.Group, startTs, endTs, params.Groups)
	if err != nil {
		return QueryResult{}, err
	}
	for _, row := range rows {
		mergeCounters(merged, bucketKey{
			model:    row.ModelName,
			group:    row.Group,
			bucketTs: row.BucketTs,
		}, counters{
			requestCount:   row.RequestCount,
			successCount:   row.SuccessCount,
			totalLatencyMs: row.TotalLatencyMs,
			ttftSumMs:      row.TtftSumMs,
			ttftCount:      row.TtftCount,
			outputTokens:   row.OutputTokens,
			generationMs:   row.GenerationMs,
		})
	}

	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if k.model != params.Model || k.bucketTs < startTs || k.bucketTs > endTs {
			return true
		}
		if params.Group != "" && k.group != params.Group {
			return true
		}
		if allowedGroups != nil {
			if _, ok := allowedGroups[k.group]; !ok {
				return true
			}
		}
		mergeCounters(merged, k, value.(*atomicBucket).snapshot())
		return true
	})

	return buildQueryResult(params.Model, merged), nil
}

func QuerySummaryAll(hours int, groups []string, visibleModelGroups ...map[string][]string) (SummaryAllResult, error) {
	return QuerySummaryAllWithOptions(hours, groups, false, visibleModelGroups...)
}

func QuerySummaryAllWithOptions(hours int, groups []string, includeSeries bool, visibleModelGroups ...map[string][]string) (SummaryAllResult, error) {
	if !perf_metrics_setting.GetSetting().Enabled {
		return SummaryAllResult{Models: []ModelSummary{}}, nil
	}
	if hours <= 0 {
		hours = 24
	}
	if hours > 24*30 {
		hours = 24 * 30
	}
	endTs := time.Now().Unix()
	startTs := endTs - int64(hours)*3600
	allowedGroups := allowedGroupSet(groups)
	visible := func(name, group string) bool {
		if len(visibleModelGroups) == 0 {
			return true
		}
		for _, allowed := range visibleModelGroups[0][name] {
			if group == allowed {
				return true
			}
		}
		return false
	}

	flushMu.RLock()
	defer flushMu.RUnlock()

	totals := map[string]counters{}
	perModelBuckets := map[string]map[int64]counters{}

	if includeSeries {
		rows, err := model.GetPerfMetricsBucketsAll(startTs, endTs, groups)
		if err != nil {
			return SummaryAllResult{}, err
		}
		for _, row := range rows {
			if row.RequestCount == 0 || !visible(row.ModelName, row.Group) {
				continue
			}
			c := counters{
				requestCount:   row.RequestCount,
				successCount:   row.SuccessCount,
				totalLatencyMs: row.TotalLatencyMs,
				ttftSumMs:      row.TtftSumMs,
				ttftCount:      row.TtftCount,
				outputTokens:   row.OutputTokens,
				generationMs:   row.GenerationMs,
			}
			cur := totals[row.ModelName]
			cur.add(c)
			totals[row.ModelName] = cur
			if perModelBuckets[row.ModelName] == nil {
				perModelBuckets[row.ModelName] = map[int64]counters{}
			}
			bc := perModelBuckets[row.ModelName][row.BucketTs]
			bc.add(c)
			perModelBuckets[row.ModelName][row.BucketTs] = bc
		}
	} else {
		rows, err := model.GetPerfMetricsSummaryAll(startTs, endTs, groups)
		if err != nil {
			return SummaryAllResult{}, err
		}
		for _, row := range rows {
			if !visible(row.ModelName, row.Group) {
				continue
			}
			cur := totals[row.ModelName]
			cur.requestCount += row.RequestCount
			cur.successCount += row.SuccessCount
			cur.totalLatencyMs += row.TotalLatencyMs
			cur.ttftSumMs += row.TtftSumMs
			cur.ttftCount += row.TtftCount
			cur.outputTokens += row.OutputTokens
			cur.generationMs += row.GenerationMs
			totals[row.ModelName] = cur
		}
	}

	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if k.bucketTs < startTs || k.bucketTs > endTs {
			return true
		}
		if !visible(k.model, k.group) {
			return true
		}
		if allowedGroups != nil {
			if _, ok := allowedGroups[k.group]; !ok {
				return true
			}
		}
		snap := value.(*atomicBucket).snapshot()
		if snap.requestCount == 0 {
			return true
		}
		cur := totals[k.model]
		cur.add(snap)
		totals[k.model] = cur
		if includeSeries {
			if perModelBuckets[k.model] == nil {
				perModelBuckets[k.model] = map[int64]counters{}
			}
			bc := perModelBuckets[k.model][k.bucketTs]
			bc.add(snap)
			perModelBuckets[k.model][k.bucketTs] = bc
		}
		return true
	})

	models := make([]ModelSummary, 0, len(totals))
	for name, total := range totals {
		if total.requestCount == 0 {
			continue
		}
		avgLatency := total.totalLatencyMs / total.requestCount
		successRate := float64(total.successCount) / float64(total.requestCount) * 100
		avgTps := 0.0
		hasTps := false
		if total.generationMs > 0 {
			avgTps = float64(total.outputTokens) / (float64(total.generationMs) / 1000.0)
			hasTps = true
		}
		avgTtft := int64(0)
		hasTtft := false
		if total.ttftCount > 0 {
			avgTtft = total.ttftSumMs / total.ttftCount
			hasTtft = true
		}
		var series []SummaryBucket
		if includeSeries && len(perModelBuckets[name]) > 0 {
			tsList := make([]int64, 0, len(perModelBuckets[name]))
			for ts := range perModelBuckets[name] {
				tsList = append(tsList, ts)
			}
			sort.Slice(tsList, func(i, j int) bool { return tsList[i] < tsList[j] })
			if len(tsList) > 24 {
				tsList = tsList[len(tsList)-24:]
			}
			series = make([]SummaryBucket, 0, len(tsList))
			for _, ts := range tsList {
				bc := perModelBuckets[name][ts]
				if bc.requestCount == 0 {
					continue
				}
				rate := float64(bc.successCount) / float64(bc.requestCount) * 100
				series = append(series, SummaryBucket{
					Ts:          ts,
					SuccessRate: math.Round(rate*100) / 100,
				})
			}
		}
		models = append(models, ModelSummary{
			ModelName:    name,
			AvgLatencyMs: avgLatency,
			AvgTtftMs:    avgTtft,
			HasTtft:      hasTtft,
			SuccessRate:  math.Round(successRate*100) / 100,
			AvgTps:       math.Round(avgTps*100) / 100,
			HasTps:       hasTps,
			Buckets:      series,
			RequestCount: total.requestCount,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].RequestCount > models[j].RequestCount
	})

	return SummaryAllResult{Enabled: true, Models: models}, nil
}

func allowedGroupSet(groups []string) map[string]struct{} {
	if groups == nil {
		return nil
	}
	allowed := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		allowed[group] = struct{}{}
	}
	return allowed
}

func bucketStart(ts int64) int64 {
	bucketSeconds := perf_metrics_setting.GetBucketSeconds()
	if bucketSeconds <= 0 {
		bucketSeconds = 3600
	}
	return ts - (ts % bucketSeconds)
}

func mergeCounters(merged map[bucketKey]counters, key bucketKey, value counters) {
	if value.requestCount == 0 {
		return
	}
	current := merged[key]
	current.add(value)
	merged[key] = current
}

func (c *counters) add(value counters) {
	c.requestCount += value.requestCount
	c.successCount += value.successCount
	c.totalLatencyMs += value.totalLatencyMs
	c.ttftSumMs += value.ttftSumMs
	c.ttftCount += value.ttftCount
	c.outputTokens += value.outputTokens
	c.generationMs += value.generationMs
}

func buildQueryResult(modelName string, merged map[bucketKey]counters) QueryResult {
	groupBuckets := map[string]map[int64]counters{}
	for key, value := range merged {
		if value.requestCount == 0 {
			continue
		}
		if _, ok := groupBuckets[key.group]; !ok {
			groupBuckets[key.group] = map[int64]counters{}
		}
		groupBuckets[key.group][key.bucketTs] = value
	}

	groups := make([]string, 0, len(groupBuckets))
	for group := range groupBuckets {
		groups = append(groups, group)
	}
	sort.Strings(groups)

	results := make([]GroupResult, 0, len(groups))
	var overall counters
	for _, group := range groups {
		buckets := groupBuckets[group]
		timestamps := make([]int64, 0, len(buckets))
		for ts := range buckets {
			timestamps = append(timestamps, ts)
		}
		sort.Slice(timestamps, func(i, j int) bool {
			return timestamps[i] < timestamps[j]
		})

		total := counters{}
		series := make([]BucketPoint, 0, len(timestamps))
		for _, ts := range timestamps {
			value := buckets[ts]
			total.add(value)
			series = append(series, BucketPoint{Ts: ts, Measurements: value.measurements()})
		}

		overall.add(total)
		results = append(results, GroupResult{
			Group:        group,
			Measurements: total.measurements(),
			Series:       series,
		})
	}

	result := QueryResult{
		Enabled:       perf_metrics_setting.GetSetting().Enabled,
		ModelName:     modelName,
		SeriesSchema:  seriesSchema,
		BucketSeconds: perf_metrics_setting.GetBucketSeconds(),
		Groups:        results,
	}
	if overall.requestCount > 0 {
		summary := overall.measurements()
		result.Summary = &summary
	}
	return result
}

func (value counters) measurements() Measurements {
	return Measurements{
		AvgTtftMs:    avg(value.ttftSumMs, value.ttftCount),
		AvgLatencyMs: avg(value.totalLatencyMs, value.requestCount),
		SuccessRate:  successRate(value),
		AvgTps:       avgTps(value),
		HasTtft:      value.ttftCount > 0,
		HasTps:       value.generationMs > 0,
	}
}

func avg(sum int64, count int64) int64 {
	if count <= 0 {
		return 0
	}
	return sum / count
}

func successRate(value counters) float64 {
	if value.requestCount <= 0 {
		return 0
	}
	return float64(value.successCount) / float64(value.requestCount) * 100
}

func avgTps(value counters) float64 {
	if value.outputTokens <= 0 || value.generationMs <= 0 {
		return 0
	}
	return float64(value.outputTokens) / (float64(value.generationMs) / 1000)
}

func recordRedis(key bucketKey, sample Sample) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	redisKey := redisBucketKey(key)
	pipe := common.RDB.TxPipeline()
	pipe.HIncrBy(ctx, redisKey, "req", 1)
	if sample.Success {
		pipe.HIncrBy(ctx, redisKey, "ok", 1)
	}
	if sample.LatencyMs > 0 {
		pipe.HIncrBy(ctx, redisKey, "lat", sample.LatencyMs)
	}
	if sample.HasTtft && sample.TtftMs >= 0 {
		pipe.HIncrBy(ctx, redisKey, "ttft", sample.TtftMs)
		pipe.HIncrBy(ctx, redisKey, "ttft_n", 1)
	}
	if sample.OutputTokens > 0 && sample.GenerationMs > 0 {
		pipe.HIncrBy(ctx, redisKey, "out", sample.OutputTokens)
		pipe.HIncrBy(ctx, redisKey, "gen_ms", sample.GenerationMs)
	}
	pipe.Expire(ctx, redisKey, time.Hour)
	_, _ = pipe.Exec(ctx)
}

func mergeRedisActiveBuckets(merged map[bucketKey]counters, params QueryParams, startTs int64, endTs int64) {
	if !common.RedisEnabled || common.RDB == nil || params.Model == "" || params.Group == "" {
		return
	}
	active := bucketStart(time.Now().Unix())
	if active < startTs || active > endTs {
		return
	}
	key := bucketKey{model: params.Model, group: params.Group, bucketTs: active}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	values, err := common.RDB.HGetAll(ctx, redisBucketKey(key)).Result()
	if err != nil || len(values) == 0 {
		return
	}
	mergeCounters(merged, key, redisCounters(values))
}

func redisBucketKey(key bucketKey) string {
	return fmt.Sprintf("perf:%s:%s:%d", key.model, key.group, key.bucketTs)
}
