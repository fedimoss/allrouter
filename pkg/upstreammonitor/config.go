package upstreammonitor

import (
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
)

func (c *Config) Normalize() {
	c.Adapter = strings.TrimSpace(c.Adapter)
	if c.Adapter == "" {
		c.Adapter = "auto"
	}
	c.Endpoint = strings.TrimSpace(c.Endpoint)
	c.RefreshToken = strings.TrimSpace(c.RefreshToken)
	seen := make(map[int]bool)
	ids := make([]int, 0, len(c.GroupIDs))
	for _, id := range c.GroupIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	c.GroupIDs = ids
}

func (c Config) Validate() error {
	switch c.Adapter {
	case "auto", "sub2api_matrix", "newapi_monitor_stats", ModelPerformanceAdapter, "sub2api_quality", "normalized":
	default:
		return errors.New("Unsupported upstream monitor format")
	}
	if c.Endpoint != "" {
		if _, err := ResolveEndpoint("https://channel.invalid", c.Endpoint); err != nil {
			return err
		}
	} else if c.Enabled {
		return errors.New("Upstream monitor URL is required")
	}
	if len(c.GroupIDs) > 200 {
		return errors.New("Too many upstream group IDs")
	}
	for _, id := range c.GroupIDs {
		if id <= 0 {
			return errors.New("Upstream group IDs must be positive integers")
		}
	}
	const maxHeaders = 20
	if len(c.Headers) > maxHeaders {
		return errors.New("Too many upstream monitor headers")
	}
	if c.RefreshToken != "" && !ValidSessionToken(c.RefreshToken) {
		return errors.New("Invalid upstream monitor refresh token")
	}
	seenHeaders := make(map[string]bool, len(c.Headers))
	for name, value := range c.Headers {
		if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) || len(name)+len(value) > 16384 {
			return errors.New("Invalid upstream monitor header")
		}
		canonicalName := strings.ToLower(name)
		if seenHeaders[canonicalName] {
			return errors.New("Invalid upstream monitor header")
		}
		seenHeaders[canonicalName] = true
		switch strings.ToLower(name) {
		case "host", "connection", "content-length", "transfer-encoding", "proxy-authorization", "proxy-connection", "upgrade", "trailer", "te":
			return errors.New("Unsupported upstream monitor header")
		}
	}
	// Check room for Authorization before consuming a single-use refresh token.
	if c.RefreshToken != "" && len(c.Headers) == maxHeaders && !seenHeaders["authorization"] {
		return errors.New("Too many upstream monitor headers")
	}
	return nil
}

var ErrAuthenticationOrigin = errors.New("Monitor authentication must be replaced when the target origin changes")

func EndpointOrigin(endpoint string) (string, error) {
	resolved, err := ResolveEndpoint("", endpoint)
	if err != nil {
		return "", err
	}
	u, _ := url.Parse(resolved)
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return strings.ToLower(u.Scheme + "://" + u.Hostname() + ":" + port), nil
}

// CheckHeadersOrigin must run before reading cached results or issuing requests.
// Unknown origins from legacy configurations require explicitly re-entering the
// headers; inferring an origin after a BaseURL edit could disclose credentials.
func (c Config) CheckHeadersOrigin(endpoint string) error {
	if len(c.Headers) == 0 && c.RefreshToken == "" {
		return nil
	}
	origin, err := EndpointOrigin(endpoint)
	if err != nil {
		return err
	}
	if (len(c.Headers) > 0 && c.HeadersOrigin != origin) || (c.RefreshToken != "" && c.RefreshTokenOrigin != origin) {
		return ErrAuthenticationOrigin
	}
	return nil
}

// ValidSessionToken accepts opaque tokens without whitespace, control bytes,
// or unbounded input. Access tokens must also be safe in a Bearer header.
func ValidSessionToken(token string) bool {
	if len(token) == 0 || len(token) > 8192 {
		return false
	}
	for i := range token {
		if token[i] <= ' ' || token[i] >= 127 {
			return false
		}
	}
	return true
}

func (c Config) Authorization() string {
	for name, value := range c.Headers {
		if strings.EqualFold(name, "Authorization") {
			return value
		}
	}
	return ""
}

// SetAccessToken replaces a case-insensitive Authorization header without
// mutating the caller's map (which may be used by another in-flight request).
func (c *Config) SetAccessToken(token string, origin string) {
	headers := make(map[string]string, len(c.Headers)+1)
	for name, value := range c.Headers {
		if !strings.EqualFold(name, "Authorization") {
			headers[name] = value
		}
	}
	headers["Authorization"] = "Bearer " + token
	c.Headers = headers
	c.HeadersOrigin = origin
}

// Root-relative paths resolve against the channel's origin, even if its API
// base URL contains /v1. Credentials must be explicitly supplied as headers.
func ResolveEndpoint(baseURL, endpoint string) (string, error) {
	invalid := errors.New("Upstream monitor URL must be HTTP(S) or a root-relative path without credentials or fragment")
	if len(endpoint) > 4096 || strings.ContainsAny(endpoint, "\\\r\n\t") {
		return "", invalid
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return "", invalid
	}
	if !u.IsAbs() {
		if !strings.HasPrefix(endpoint, "/") || strings.HasPrefix(endpoint, "//") || u.Host != "" {
			return "", invalid
		}
		base, err := url.Parse(baseURL)
		if err != nil || base.User != nil {
			return "", invalid
		}
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return "", invalid
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", invalid
		}
	}
	return u.String(), nil
}

func (m *ModelGroupConfig) Normalize() {
	m.Model = strings.TrimSpace(m.Model)
	m.Group = strings.TrimSpace(m.Group)
	m.Mode = strings.ToLower(strings.TrimSpace(m.Mode))
	if m.Mode == "" {
		m.Mode = "upstream"
	}
	m.Proxy = strings.TrimSpace(m.Proxy)
	m.UpstreamModel = strings.TrimSpace(m.UpstreamModel)
	seenChannels := make(map[string]bool, len(m.UpstreamChannels))
	channels := make([]string, 0, len(m.UpstreamChannels))
	for _, ch := range m.UpstreamChannels {
		ch = strings.TrimSpace(ch)
		if ch == "" {
			continue
		}
		key := strings.ToLower(ch)
		if seenChannels[key] {
			continue
		}
		seenChannels[key] = true
		channels = append(channels, ch)
	}
	m.UpstreamChannels = channels
	m.Config.Enabled = m.Enabled && m.Mode == "upstream"
	m.Config.Normalize()
	if m.Manual != nil {
		m.Manual.Status = strings.ToLower(strings.TrimSpace(m.Manual.Status))
		if m.Manual.Status == "" {
			m.Manual.Status = "auto"
		}
		m.Manual.ServingState = strings.ToLower(strings.TrimSpace(m.Manual.ServingState))
		if m.Manual.ServingState == "" {
			m.Manual.ServingState = "unknown"
		}
	}
}

func validOptionalFloat(v *float64, minVal, maxVal float64) bool {
	if v == nil {
		return true
	}
	return !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= minVal && *v <= maxVal
}

func (m ModelGroupConfig) Validate() error {
	if m.Model == "" || len(m.Model) > 200 {
		return errors.New("Model name is required")
	}
	if m.Group == "" || len(m.Group) > 128 {
		return errors.New("Group name is required")
	}
	if len(m.UpstreamModel) > 200 {
		return errors.New("Upstream model name is too long")
	}
	if len(m.UpstreamChannels) > 50 {
		return errors.New("Too many upstream channels")
	}
	if len(m.Proxy) > 512 {
		return errors.New("Proxy URL is too long")
	}
	switch m.Mode {
	case "local":
		// Local reads are bound to the configured model and group. No URLs,
		// authentication, proxying or cross-group remapping are allowed.
		if m.Config.Endpoint != "" || m.Proxy != "" || len(m.Config.Headers) != 0 || m.Config.RefreshToken != "" ||
			m.UpstreamModel != "" || len(m.UpstreamChannels) != 0 || len(m.Config.GroupIDs) != 0 || m.Manual != nil {
			return errors.New("Invalid local monitor configuration")
		}
	case "upstream":
		cfg := m.Config
		cfg.Enabled = m.Enabled
		if err := cfg.Validate(); err != nil {
			return err
		}
		if cfg.Endpoint != "" {
			u, err := url.Parse(cfg.Endpoint)
			if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
				return errors.New("Upstream monitor URL must be a full HTTP(S) URL")
			}
		} else if m.Enabled {
			return errors.New("Upstream monitor URL is required")
		}
	case "manual":
		if m.Manual == nil {
			if m.Enabled {
				return errors.New("Manual metrics are required in manual mode")
			}
			return nil
		}
		switch m.Manual.Status {
		case "", "auto", "healthy", "warning", "critical", "unknown":
		default:
			return errors.New("Invalid manual health status")
		}
		switch m.Manual.ServingState {
		case "", "available", "unavailable", "unknown":
		default:
			return errors.New("Invalid manual serving state")
		}
		if !validOptionalFloat(m.Manual.Score, 0, 100) ||
			!validOptionalFloat(m.Manual.SuccessRate, 0, 1) ||
			!validOptionalFloat(m.Manual.ErrorRate, 0, 1) ||
			!validOptionalFloat(m.Manual.CacheRate, 0, 1) ||
			!validOptionalFloat(m.Manual.AvgTtftMs, 0, math.MaxFloat64) ||
			!validOptionalFloat(m.Manual.P50TtftMs, 0, math.MaxFloat64) ||
			!validOptionalFloat(m.Manual.P95TtftMs, 0, math.MaxFloat64) ||
			!validOptionalFloat(m.Manual.AvgLatencyMs, 0, math.MaxFloat64) ||
			!validOptionalFloat(m.Manual.P50LatencyMs, 0, math.MaxFloat64) ||
			!validOptionalFloat(m.Manual.P95LatencyMs, 0, math.MaxFloat64) ||
			!validOptionalFloat(m.Manual.TPS, 0, math.MaxFloat64) {
			return errors.New("Invalid manual metric value")
		}
		if m.Manual.BucketCount < 0 || m.Manual.BucketCount > 48 {
			return errors.New("Manual bucket count must be between 0 and 48")
		}
		if m.Manual.BucketSeconds < 0 || m.Manual.BucketSeconds > 86400 {
			return errors.New("Manual bucket seconds must be between 0 and 86400")
		}
		if len(m.Manual.Buckets) > 48 {
			return errors.New("Too many manual buckets")
		}
		for _, b := range m.Manual.Buckets {
			if !validOptionalFloat(b.SuccessRate, 0, 1) ||
				!validOptionalFloat(b.AvgLatencyMs, 0, math.MaxFloat64) ||
				!validOptionalFloat(b.AvgTtftMs, 0, math.MaxFloat64) {
				return errors.New("Invalid manual bucket value")
			}
			if b.Time != "" {
				if _, err := time.Parse(time.RFC3339Nano, b.Time); err != nil {
					return errors.New("Invalid manual bucket timestamp")
				}
			}
		}
	default:
		return errors.New("Unsupported monitor mode")
	}
	return nil
}

func cloneFloat(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func deriveStatusFromFraction(rate *float64) string {
	if rate == nil {
		return "unknown"
	}
	switch {
	case *rate >= 0.90:
		return "healthy"
	case *rate >= 0.70:
		return "warning"
	default:
		return "critical"
	}
}

// BuildManualSnapshot converts an admin-authored ManualMetrics configuration
// into a standard Snapshot so model cards, tables, and performance charts
// render manual metrics with the exact same pipeline as upstream monitors.
func BuildManualSnapshot(modelName, group string, manual *ManualMetrics, now time.Time) Snapshot {
	if now.IsZero() {
		now = time.Now()
	}
	if manual == nil {
		return Snapshot{Adapter: "manual", Kind: "metrics", FetchedAt: now.Unix(), Items: []Item{}}
	}
	hasRequests := true
	errorRate := cloneFloat(manual.ErrorRate)
	if errorRate == nil && manual.SuccessRate != nil {
		v := math.Max(0, math.Min(1, 1-*manual.SuccessRate))
		errorRate = &v
	}
	status := normalizeStatus(manual.Status)
	if manual.Status == "" || manual.Status == "auto" {
		status = deriveStatusFromFraction(manual.SuccessRate)
	}
	bucketSeconds := manual.BucketSeconds
	if bucketSeconds <= 0 {
		bucketSeconds = 3600
	}
	bucketDuration := time.Duration(bucketSeconds) * time.Second
	alignedEnd := now.UTC().Truncate(bucketDuration)
	if alignedEnd.IsZero() {
		alignedEnd = now.UTC()
	}

	var buckets []Bucket
	if len(manual.Buckets) > 0 {
		count := len(manual.Buckets)
		for idx, mb := range manual.Buckets {
			ts := mb.Time
			if ts == "" {
				offset := time.Duration(count-1-idx) * bucketDuration
				ts = alignedEnd.Add(-offset).Format(time.RFC3339)
			}
			bRate := cloneFloat(mb.SuccessRate)
			if bRate == nil {
				bRate = cloneFloat(manual.SuccessRate)
			}
			bErr := (*float64)(nil)
			if bRate != nil {
				v := math.Max(0, math.Min(1, 1-*bRate))
				bErr = &v
			}
			bStatus := normalizeStatus(mb.Status)
			if mb.Status == "" || mb.Status == "auto" {
				bStatus = deriveStatusFromFraction(bRate)
			}
			bLat := cloneFloat(mb.AvgLatencyMs)
			if bLat == nil {
				bLat = cloneFloat(manual.AvgLatencyMs)
			}
			bTtft := cloneFloat(mb.AvgTtftMs)
			if bTtft == nil {
				bTtft = cloneFloat(manual.AvgTtftMs)
			}
			buckets = append(buckets, Bucket{
				Time:   ts,
				Status: bStatus,
				Score:  cloneFloat(manual.Score),
				Metrics: Metrics{
					HasRequests: &hasRequests,
					SuccessRate: bRate,
					ErrorRate:   bErr,
					CacheRate:   cloneFloat(manual.CacheRate),
					TPS:         cloneFloat(manual.TPS),
					TTFT:        Latency{AvgMS: bTtft, P50MS: cloneFloat(manual.P50TtftMs), P95MS: cloneFloat(manual.P95TtftMs)},
					Duration:    Latency{AvgMS: bLat, P50MS: cloneFloat(manual.P50LatencyMs), P95MS: cloneFloat(manual.P95LatencyMs)},
				},
			})
		}
	} else {
		count := manual.BucketCount
		if count <= 0 {
			count = 24
		}
		buckets = make([]Bucket, 0, count)
		for idx := range count {
			offset := time.Duration(count-1-idx) * bucketDuration
			ts := alignedEnd.Add(-offset).Format(time.RFC3339)
			buckets = append(buckets, Bucket{
				Time:   ts,
				Status: status,
				Score:  cloneFloat(manual.Score),
				Metrics: Metrics{
					HasRequests: &hasRequests,
					SuccessRate: cloneFloat(manual.SuccessRate),
					ErrorRate:   cloneFloat(errorRate),
					CacheRate:   cloneFloat(manual.CacheRate),
					TPS:         cloneFloat(manual.TPS),
					TTFT:        Latency{AvgMS: cloneFloat(manual.AvgTtftMs), P50MS: cloneFloat(manual.P50TtftMs), P95MS: cloneFloat(manual.P95TtftMs)},
					Duration:    Latency{AvgMS: cloneFloat(manual.AvgLatencyMs), P50MS: cloneFloat(manual.P50LatencyMs), P95MS: cloneFloat(manual.P95LatencyMs)},
				},
			})
		}
	}

	var serving *Serving
	if manual.ServingState == "available" || manual.ServingState == "unavailable" {
		checkedAt := now.UTC().Format(time.RFC3339)
		if manual.UpdatedAt > 0 {
			checkedAt = time.Unix(manual.UpdatedAt, 0).UTC().Format(time.RFC3339)
		}
		serving = &Serving{State: manual.ServingState, CheckedAt: checkedAt}
	}

	startStr := ""
	endStr := alignedEnd.Add(bucketDuration).Format(time.RFC3339)
	if len(buckets) > 0 {
		startStr = buckets[0].Time
	}
	bs := bucketSeconds
	coverage := &Coverage{
		RequestedStart: startStr,
		RequestedEnd:   endStr,
		CoverageStart:  startStr,
		DataThrough:    now.UTC().Format(time.RFC3339),
		ComputedAt:     now.UTC().Format(time.RFC3339),
		BucketSeconds:  &bs,
	}

	models := []string{}
	if modelName != "" {
		models = []string{modelName}
	}
	item := Item{
		Name:    group,
		Models:  models,
		Status:  status,
		Serving: serving,
		Score:   cloneFloat(manual.Score),
		Metrics: Metrics{
			HasRequests: &hasRequests,
			SuccessRate: cloneFloat(manual.SuccessRate),
			ErrorRate:   errorRate,
			CacheRate:   cloneFloat(manual.CacheRate),
			TPS:         cloneFloat(manual.TPS),
			TTFT:        Latency{AvgMS: cloneFloat(manual.AvgTtftMs), P50MS: cloneFloat(manual.P50TtftMs), P95MS: cloneFloat(manual.P95TtftMs)},
			Duration:    Latency{AvgMS: cloneFloat(manual.AvgLatencyMs), P50MS: cloneFloat(manual.P50LatencyMs), P95MS: cloneFloat(manual.P95LatencyMs)},
		},
		Buckets: buckets,
	}
	return Snapshot{
		Adapter:    "manual",
		Kind:       "metrics",
		FetchedAt:  now.Unix(),
		Cached:     false,
		TotalItems: 1,
		Coverage:   coverage,
		Items:      []Item{item},
	}
}
