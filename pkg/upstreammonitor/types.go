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
