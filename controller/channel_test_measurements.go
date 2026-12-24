package controller

import (
	"time"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// Persist only additive counters. Missing metrics in older snapshots have zero
// denominators, so they cannot turn an unreported value into a measured zero.
type channelTestMeasurements struct {
	TTFTCount    int64 `json:"ttft_count,omitempty"`
	TotalTTFT    int64 `json:"total_ttft_ms,omitempty"`
	OutputTokens int64 `json:"output_tokens,omitempty"`
	GenerationMS int64 `json:"generation_ms,omitempty"`
	CacheHits    int64 `json:"cache_hits,omitempty"`
	CacheInput   int64 `json:"cache_input,omitempty"`
}

func measureChannelTest(info *relaycommon.RelayInfo, usage *dto.Usage, start, end time.Time) (m channelTestMeasurements) {
	if info == nil || usage == nil || !end.After(start) {
		return m
	}
	elapsed := end.Sub(start).Milliseconds()
	if first := info.FirstResponseTime; info.IsStream && info.HasSendResponse() && !first.Before(start) && !first.After(end) {
		m.TTFTCount, m.TotalTTFT = 1, first.Sub(start).Milliseconds()
		if generation := end.Sub(first).Milliseconds(); generation > 0 {
			elapsed = generation
		}
	}
	output := usage.CompletionTokens
	if output == 0 {
		output = usage.OutputTokens
	}
	if output > 0 && elapsed > 0 {
		m.OutputTokens, m.GenerationMS = int64(output), elapsed
	}
	input := usage.PromptTokens
	if input == 0 {
		input = usage.InputTokens
	}
	hits := usage.PromptTokensDetails.CachedTokens
	if hits == 0 {
		hits = usage.PromptCacheHitTokens
	}
	if hits == 0 && usage.InputTokensDetails != nil {
		hits = usage.InputTokensDetails.CachedTokens
	}
	if hits == 0 {
		if info.ChannelTestCachedTokens == nil {
			return m
		}
		hits = *info.ChannelTestCachedTokens
	}
	if usage.UsageSemantic == "anthropic" {
		// Anthropic's input_tokens excludes reads and cache creation.
		writes := max(usage.PromptTokensDetails.CachedCreationTokens, usage.ClaudeCacheCreation5mTokens+usage.ClaudeCacheCreation1hTokens)
		input += hits + writes
	}
	if input > 0 && hits >= 0 && hits <= input {
		m.CacheHits, m.CacheInput = int64(hits), int64(input)
	}
	return m
}

func (p *channelTestHistoryPoint) add(other channelTestHistoryPoint) {
	at := other.MeasuredAt
	if at.IsZero() {
		at = other.TestedAt
	}
	if at.After(p.MeasuredAt) {
		p.MeasuredAt = at
	}
	p.Requests += other.Requests
	p.Successes += other.Successes
	p.TotalLatency += other.TotalLatency
	p.TTFTCount += other.TTFTCount
	p.TotalTTFT += other.TotalTTFT
	p.OutputTokens += other.OutputTokens
	p.GenerationMS += other.GenerationMS
	p.CacheHits += other.CacheHits
	p.CacheInput += other.CacheInput
}

func (p channelTestHistoryPoint) metrics() upstreammonitor.Metrics {
	if p.Requests <= 0 {
		return upstreammonitor.Metrics{}
	}
	hasRequests := true
	rate := float64(p.Successes) / float64(p.Requests)
	m := upstreammonitor.Metrics{
		HasRequests: &hasRequests, SuccessRate: &rate, ErrorRate: performanceFloat(1 - rate),
		Duration: upstreammonitor.Latency{AvgMS: performanceFloat(float64(p.TotalLatency) / float64(p.Requests))},
	}
	if p.TTFTCount > 0 {
		m.TTFT.AvgMS = performanceFloat(float64(p.TotalTTFT) / float64(p.TTFTCount))
	}
	if p.GenerationMS > 0 {
		m.TPS = performanceFloat(float64(p.OutputTokens) * 1000 / float64(p.GenerationMS))
	}
	if p.CacheInput > 0 {
		m.CacheRate = performanceFloat(float64(p.CacheHits) / float64(p.CacheInput))
	}
	return m
}

func channelTestFreshness(minutes float64) time.Duration {
	return max(2*automaticChannelTestInterval(minutes), 5*time.Minute)
}
