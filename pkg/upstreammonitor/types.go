// Package upstreammonitor normalizes monitoring published by upstream gateways.
// It does not run probes or alter local routing, billing, or channel status.
package upstreammonitor

type Config struct {
	Enabled  bool              `json:"enabled"`
	Adapter  string            `json:"adapter"`
	Endpoint string            `json:"endpoint"`
	GroupIDs []int             `json:"group_ids"`
	Headers  map[string]string `json:"headers,omitempty"`
	// Persist the origin authorized when headers were entered, independently of
	// a root-relative Endpoint and later channel BaseURL edits.
	HeadersOrigin string `json:"headers_origin,omitempty"`
	// A refresh token opts into the same-origin Sub2API session refresh protocol.
	// Its origin is independent of the separately editable request headers.
	RefreshToken       string `json:"refresh_token,omitempty"`
	RefreshTokenOrigin string `json:"refresh_token_origin,omitempty"`
	RefreshSessionID   string `json:"refresh_session_id,omitempty"`
	// Server-managed Unix time, computed from the last successful exchange.
	// Zero means the expiry of the configured Bearer is not yet known.
	RefreshAt int64 `json:"refresh_at,omitempty"`
}

// SessionTokens must be persisted as one unit before using the access token.
type SessionTokens struct {
	AccessToken  string
	RefreshToken string
	RefreshAt    int64
}

type Latency struct {
	P50MS *float64 `json:"p50_ms,omitempty"`
	P90MS *float64 `json:"p90_ms,omitempty"`
	P95MS *float64 `json:"p95_ms,omitempty"`
	AvgMS *float64 `json:"avg_ms,omitempty"`
}

// Pointers preserve zero values and distinguish redacted/missing metrics. Rates
// are upstream-reported fractions, never inferred from potentially hidden counts.
type Metrics struct {
	HasRequests    *bool    `json:"has_requests,omitempty"`
	RequestCount   *int64   `json:"request_count,omitempty"`
	SuccessRate    *float64 `json:"success_rate,omitempty"`
	RawSuccessRate *float64 `json:"raw_success_rate,omitempty"`
	ErrorRate      *float64 `json:"error_rate,omitempty"`
	CacheRate      *float64 `json:"cache_rate,omitempty"`
	TPS            *float64 `json:"tps,omitempty"`
	TTFT           Latency  `json:"ttft"`
	Duration       Latency  `json:"duration"`
}

type Bucket struct {
	Time    string   `json:"time"`
	Status  string   `json:"status"`
	Score   *float64 `json:"score,omitempty"`
	Metrics Metrics  `json:"metrics"`
}

type QualityBucket struct {
	Time     string `json:"time"`
	Checked  int64  `json:"checked"`
	Degraded int64  `json:"degraded"`
}

type Schedule struct {
	Enabled         *bool  `json:"enabled,omitempty"`
	IntervalMinutes *int   `json:"interval_minutes,omitempty"`
	NextRunAt       string `json:"next_run_at,omitempty"`
}

// Serving is a point-in-time observation, independent of interval health.
type Serving struct {
	State     string `json:"state"`
	CheckedAt string `json:"checked_at,omitempty"`
}

type Item struct {
	GroupID        int             `json:"group_id"`
	Name           string          `json:"name"`
	Platform       string          `json:"platform,omitempty"`
	Models         []string        `json:"models,omitempty"`
	Status         string          `json:"status"`
	Serving        *Serving        `json:"serving,omitempty"`
	Score          *float64        `json:"score,omitempty"`
	Metrics        Metrics         `json:"metrics"`
	Buckets        []Bucket        `json:"buckets,omitempty"`
	HistoryBuckets []Bucket        `json:"history_buckets,omitempty"`
	Coverage       *Coverage       `json:"coverage,omitempty"`
	QualityEnabled *bool           `json:"quality_enabled,omitempty"`
	QualityBuckets []QualityBucket `json:"quality_buckets,omitempty"`
	Schedule       *Schedule       `json:"schedule,omitempty"`
}

type Coverage struct {
	RequestedStart        string `json:"requested_start,omitempty"`
	RequestedEnd          string `json:"requested_end,omitempty"`
	CoverageStart         string `json:"coverage_start,omitempty"`
	DataThrough           string `json:"data_through,omitempty"`
	ComputedAt            string `json:"computed_at,omitempty"`
	AggregationLagSeconds *int64 `json:"aggregation_lag_seconds,omitempty"`
	CoverageComplete      *bool  `json:"coverage_complete,omitempty"`
	BucketSeconds         *int   `json:"bucket_seconds,omitempty"`
}

type Snapshot struct {
	Adapter    string    `json:"adapter"`
	Kind       string    `json:"kind"` // metrics or schedule
	FetchedAt  int64     `json:"fetched_at"`
	Cached     bool      `json:"cached"`
	TotalItems int       `json:"total_items"`
	Coverage   *Coverage `json:"coverage,omitempty"`
	Items      []Item    `json:"items"`
}

type ManualBucket struct {
	Time         string   `json:"time,omitempty"`
	Status       string   `json:"status,omitempty"`
	SuccessRate  *float64 `json:"success_rate,omitempty"`
	AvgLatencyMs *float64 `json:"avg_latency_ms,omitempty"`
	AvgTtftMs    *float64 `json:"avg_ttft_ms,omitempty"`
}

type ManualMetrics struct {
	Status        string         `json:"status,omitempty"` // healthy|warning|critical|unknown|auto
	Score         *float64       `json:"score,omitempty"`
	SuccessRate   *float64       `json:"success_rate,omitempty"` // 0..1 fraction
	ErrorRate     *float64       `json:"error_rate,omitempty"`   // 0..1 fraction
	CacheRate     *float64       `json:"cache_rate,omitempty"`   // 0..1 fraction
	AvgTtftMs     *float64       `json:"avg_ttft_ms,omitempty"`
	P50TtftMs     *float64       `json:"p50_ttft_ms,omitempty"`
	P95TtftMs     *float64       `json:"p95_ttft_ms,omitempty"`
	AvgLatencyMs  *float64       `json:"avg_latency_ms,omitempty"`
	P50LatencyMs  *float64       `json:"p50_latency_ms,omitempty"`
	P95LatencyMs  *float64       `json:"p95_latency_ms,omitempty"`
	TPS           *float64       `json:"tps,omitempty"`
	ServingState  string         `json:"serving_state,omitempty"`  // available|unavailable|unknown
	BucketCount   int            `json:"bucket_count,omitempty"`   // 0 => default 24 when Buckets empty
	BucketSeconds int            `json:"bucket_seconds,omitempty"` // 0 => default 3600
	Buckets       []ManualBucket `json:"buckets,omitempty"`
	UpdatedAt     int64          `json:"updated_at,omitempty"`
}

type ModelGroupConfig struct {
	Model            string         `json:"model"`
	Group            string         `json:"group"`
	Enabled          bool           `json:"enabled"`
	Mode             string         `json:"mode"` // "upstream" | "manual" | "local"
	Config           Config         `json:"config"`
	Proxy            string         `json:"proxy,omitempty"`
	UpstreamModel    string         `json:"upstream_model,omitempty"`
	UpstreamChannels []string       `json:"upstream_channels,omitempty"`
	Manual           *ManualMetrics `json:"manual,omitempty"`
	UpdatedAt        int64          `json:"updated_at,omitempty"`
}
