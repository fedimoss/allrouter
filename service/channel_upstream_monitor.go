package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/go-redis/redis/v8"
	"golang.org/x/sync/singleflight"
)

const (
	upstreamMonitorMaxBody        = 8 << 20
	upstreamMonitorRequestTimeout = 15 * time.Second

	upstreamMonitorDefaultFreshTTL    = 120 * time.Second
	upstreamMonitorMinFreshTTL        = 15 * time.Second
	upstreamMonitorMaxFreshTTL        = 3600 * time.Second
	upstreamMonitorDefaultStaleTTL    = 30 * time.Minute
	upstreamMonitorMaxStaleTTL        = 24 * time.Hour
	upstreamMonitorDefaultSyncEvery   = 90 * time.Second
	upstreamMonitorMinSyncEvery       = 30 * time.Second
	upstreamMonitorMaxSyncEvery       = 3600 * time.Second
	upstreamMonitorDefaultOriginPace  = 1000 * time.Millisecond
	upstreamMonitorMaxOriginPace      = 30 * time.Second
	upstreamMonitorL1MaxEntries       = 256
	upstreamMonitorBackoffL1Max       = 256
	upstreamMonitorOriginPaceL1Max    = 256
	upstreamMonitorRedisOpTimeout     = 2 * time.Second
	upstreamMonitorRedisLockTTL       = 60 * time.Second
	upstreamMonitorPeerWaitMax        = 15 * time.Second
	upstreamMonitorPeerPollInterval   = 200 * time.Millisecond
	upstreamMonitor429BaseBackoff     = 60 * time.Second
	upstreamMonitor429MaxBackoff      = 10 * time.Minute
	upstreamMonitor429StrikeDecay     = 10 * time.Minute
	upstreamMonitorFailureBaseBackoff = 30 * time.Second
	upstreamMonitorFailureMaxBackoff  = 2 * time.Minute
	upstreamMonitorFailureStrikeDecay = 2 * time.Minute

	upstreamMonitorRedisSnapshotPrefix = "upstream_monitor:snapshot:v1:"
	upstreamMonitorRedisLockPrefix     = "upstream_monitor:lock:v1:"
	upstreamMonitorRedisBackoffPrefix  = "upstream_monitor:backoff:v1:"
)

type upstreamMonitorCacheState int

const (
	upstreamMonitorCacheMiss upstreamMonitorCacheState = iota
	upstreamMonitorCacheStale
	upstreamMonitorCacheFresh
)

type upstreamMonitorCacheEntry struct {
	Snapshot   upstreammonitor.Snapshot `json:"snapshot"`
	CachedAt   int64                    `json:"cached_at"`
	FreshUntil int64                    `json:"fresh_until"`
	StaleUntil int64                    `json:"stale_until"`
}

type upstreamMonitorBackoffEntry struct {
	Until   int64 `json:"until"`
	Strikes int   `json:"strikes"`
	Status  int   `json:"status"`
}

type upstreamMonitorResolvedTarget struct {
	channel   *model.Channel
	modelName string
	group     string
	config    upstreammonitor.Config
	endpoint  string
	proxy     string
	settings  system_setting.FetchSetting
	fetchKey  [32]byte
	originKey string
}

type UpstreamMonitorSyncInfo struct {
	RedisEnabled        bool `json:"redis_enabled"`
	SyncEnabled         bool `json:"sync_enabled"`
	SyncIntervalSeconds int  `json:"sync_interval_seconds"`
	CacheTTLSeconds     int  `json:"cache_ttl_seconds"`
	StaleTTLSeconds     int  `json:"stale_ttl_seconds"`
	OriginPaceMs        int  `json:"origin_pace_ms"`
}

func GetUpstreamMonitorSyncInfo() UpstreamMonitorSyncInfo {
	return UpstreamMonitorSyncInfo{
		RedisEnabled:        upstreamMonitorRedisAvailable(),
		SyncEnabled:         upstreamMonitorSyncEnabled(),
		SyncIntervalSeconds: int(upstreamMonitorSyncInterval() / time.Second),
		CacheTTLSeconds:     int(upstreamMonitorFreshTTL() / time.Second),
		StaleTTLSeconds:     int(upstreamMonitorStaleTTL() / time.Second),
		OriginPaceMs:        int(upstreamMonitorOriginPace() / time.Millisecond),
	}
}

var upstreamMonitorNow = time.Now

var upstreamMonitorCache = struct {
	sync.Mutex
	entries map[[32]byte]upstreamMonitorCacheEntry
}{entries: make(map[[32]byte]upstreamMonitorCacheEntry)}

var upstreamMonitorBackoff = struct {
	sync.Mutex
	entries map[string]upstreamMonitorBackoffEntry
}{entries: make(map[string]upstreamMonitorBackoffEntry)}

var upstreamMonitorOriginPacer = struct {
	sync.Mutex
	nextAllowed map[string]time.Time
}{nextAllowed: make(map[string]time.Time)}

var upstreamMonitorAsyncRefresh = struct {
	sync.Mutex
	inFlight map[[32]byte]struct{}
}{inFlight: make(map[[32]byte]struct{})}

var upstreamMonitorRequests singleflight.Group

var upstreamMonitorUnlockScript = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0
`)

type upstreamMonitorHTTPError struct {
	status     int
	canRefresh bool
	retryAfter time.Duration
	refresh    bool
	reason     string
}

func (e *upstreamMonitorHTTPError) Error() string {
	if e.reason != "" {
		return fmt.Sprintf("Upstream monitor authentication failed: %s (HTTP %d)", e.reason, e.status)
	}
	if e.refresh {
		return fmt.Sprintf("Upstream monitor refresh HTTP %d", e.status)
	}
	return fmt.Sprintf("Upstream monitor HTTP %d", e.status)
}

func upstreamMonitorEnvInt(name string, defaultVal int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return defaultVal
	}
	return v
}

func upstreamMonitorFreshTTL() time.Duration {
	secs := upstreamMonitorEnvInt("UPSTREAM_MONITOR_CACHE_TTL_SECONDS", int(upstreamMonitorDefaultFreshTTL/time.Second))
	d := time.Duration(secs) * time.Second
	if d < upstreamMonitorMinFreshTTL {
		return upstreamMonitorMinFreshTTL
	}
	if d > upstreamMonitorMaxFreshTTL {
		return upstreamMonitorMaxFreshTTL
	}
	return d
}

func upstreamMonitorStaleTTL() time.Duration {
	fresh := upstreamMonitorFreshTTL()
	secs := upstreamMonitorEnvInt("UPSTREAM_MONITOR_STALE_TTL_SECONDS", int(upstreamMonitorDefaultStaleTTL/time.Second))
	d := time.Duration(secs) * time.Second
	if d < fresh {
		return fresh
	}
	if d > upstreamMonitorMaxStaleTTL {
		return upstreamMonitorMaxStaleTTL
	}
	return d
}

func upstreamMonitorSyncInterval() time.Duration {
	secs := upstreamMonitorEnvInt("UPSTREAM_MONITOR_SYNC_INTERVAL_SECONDS", int(upstreamMonitorDefaultSyncEvery/time.Second))
	d := time.Duration(secs) * time.Second
	if d < upstreamMonitorMinSyncEvery {
		return upstreamMonitorMinSyncEvery
	}
	if d > upstreamMonitorMaxSyncEvery {
		return upstreamMonitorMaxSyncEvery
	}
	return d
}

func upstreamMonitorSyncEnabled() bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("UPSTREAM_MONITOR_SYNC_ENABLED")))
	switch raw {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

func upstreamMonitorOriginPace() time.Duration {
	ms := upstreamMonitorEnvInt("UPSTREAM_MONITOR_ORIGIN_PACE_MS", int(upstreamMonitorDefaultOriginPace/time.Millisecond))
	if ms < 0 {
		return 0
	}
	d := time.Duration(ms) * time.Millisecond
	if d > upstreamMonitorMaxOriginPace {
		return upstreamMonitorMaxOriginPace
	}
	return d
}

func upstreamMonitorRedisAvailable() bool {
	return common.RedisEnabled && common.RDB != nil
}

// upstreamMonitorFetchKey hashes only the attributes that affect the raw HTTP
// response (adapter, resolved URL, exact credentials, proxy, fetch policy).
// Per-channel GroupIDs are applied after reading from cache so multiple local
// channels pointing to the same upstream endpoint share one snapshot and one
// outbound request, while distinct credentials remain strictly isolated.
func upstreamMonitorFetchKey(config upstreammonitor.Config, endpoint, proxy string, settings system_setting.FetchSetting) ([32]byte, error) {
	headerNames := make([]string, 0, len(config.Headers))
	for name := range config.Headers {
		headerNames = append(headerNames, name)
	}
	sort.Strings(headerNames)
	headersFlat := make([]string, 0, len(headerNames)*2)
	for _, name := range headerNames {
		headersFlat = append(headersFlat, name, config.Headers[name])
	}
	// A refresh-only request has no Authorization yet. It must neither
	// coalesce with a public request nor return another session's snapshot.
	fingerprint, err := common.Marshal([]any{config.Adapter, endpoint, headersFlat, proxy, settings, config.RefreshToken})
	return sha256.Sum256(fingerprint), err
}

func upstreamMonitorOriginKey(endpoint string) string {
	origin, err := upstreammonitor.EndpointOrigin(endpoint)
	if err != nil {
		origin = endpoint
	}
	sum := sha256.Sum256([]byte(origin))
	return hex.EncodeToString(sum[:])
}

func resolveUpstreamMonitorTarget(channel *model.Channel, config upstreammonitor.Config) (upstreamMonitorResolvedTarget, error) {
	config.Normalize()
	if err := config.Validate(); err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	if !config.Enabled {
		return upstreamMonitorResolvedTarget{}, errors.New("Upstream monitoring is disabled")
	}
	endpoint, err := upstreammonitor.ResolveEndpoint(channel.GetBaseURL(), config.Endpoint)
	if err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	if err := config.CheckHeadersOrigin(endpoint); err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	// GetSetting repairs invalid settings by saving the channel. Monitoring is a
	// read-only operation, so parse locally and leave invalid data untouched.
	var channelSettings dto.ChannelSettings
	if channel.Setting != nil && *channel.Setting != "" && common.UnmarshalJsonStr(*channel.Setting, &channelSettings) != nil {
		return upstreamMonitorResolvedTarget{}, errors.New("Invalid channel proxy configuration")
	}
	proxy := channelSettings.Proxy
	settings := *system_setting.GetFetchSetting()
	fetchKey, err := upstreamMonitorFetchKey(config, endpoint, proxy, settings)
	if err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	return upstreamMonitorResolvedTarget{
		channel:   channel,
		config:    config,
		endpoint:  endpoint,
		proxy:     proxy,
		settings:  settings,
		fetchKey:  fetchKey,
		originKey: upstreamMonitorOriginKey(endpoint),
	}, nil
}

func resolveModelGroupUpstreamMonitorTarget(cfg upstreammonitor.ModelGroupConfig) (upstreamMonitorResolvedTarget, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	if !cfg.Enabled {
		return upstreamMonitorResolvedTarget{}, errors.New("Upstream monitoring is disabled")
	}
	if cfg.Mode != "upstream" {
		return upstreamMonitorResolvedTarget{}, errors.New("Monitor is not in upstream mode")
	}
	endpoint, err := upstreammonitor.ResolveEndpoint("", cfg.Config.Endpoint)
	if err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	if err := cfg.Config.CheckHeadersOrigin(endpoint); err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	settings := *system_setting.GetFetchSetting()
	fetchKey, err := upstreamMonitorFetchKey(cfg.Config, endpoint, cfg.Proxy, settings)
	if err != nil {
		return upstreamMonitorResolvedTarget{}, err
	}
	return upstreamMonitorResolvedTarget{
		modelName: cfg.Model,
		group:     cfg.Group,
		config:    cfg.Config,
		endpoint:  endpoint,
		proxy:     cfg.Proxy,
		settings:  settings,
		fetchKey:  fetchKey,
		originKey: upstreamMonitorOriginKey(endpoint),
	}, nil
}

func modelPerformanceEndpointModel(endpoint string) string {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return ""
	}
	if strings.HasSuffix(strings.TrimSuffix(parsed.Path, "/"), "/model-performance/summary") {
		return ""
	}
	return strings.TrimSpace(parsed.Query().Get("model"))
}

func projectModelGroupSnapshot(snapshot upstreammonitor.Snapshot, cfg upstreammonitor.ModelGroupConfig, cached bool) upstreammonitor.Snapshot {
	filtered := upstreammonitor.FilterGroupSelectors(snapshot, cfg.Config.GroupIDs, cfg.UpstreamChannels)
	targetModel := strings.TrimSpace(cfg.UpstreamModel)
	if targetModel == "" && snapshot.Adapter == upstreammonitor.ModelPerformanceAdapter {
		targetModel = modelPerformanceEndpointModel(cfg.Config.Endpoint)
	}
	if targetModel == "" {
		targetModel = strings.TrimSpace(cfg.Model)
	}
	if targetModel != "" {
		filtered = matchMonitorModel(filtered, targetModel)
	}
	filtered.Cached = cached
	return filtered
}

func upstreamMonitorSnapshotRedisKey(fetchKey [32]byte) string {
	return upstreamMonitorRedisSnapshotPrefix + hex.EncodeToString(fetchKey[:])
}

func upstreamMonitorLockRedisKey(fetchKey [32]byte) string {
	return upstreamMonitorRedisLockPrefix + hex.EncodeToString(fetchKey[:])
}

func upstreamMonitorOriginBackoffScope(originKey string) string {
	return "origin:" + originKey
}

func upstreamMonitorFetchBackoffScope(fetchKey [32]byte) string {
	return "fetch:" + hex.EncodeToString(fetchKey[:])
}

func writeUpstreamMonitorL1Cache(fetchKey [32]byte, entry upstreamMonitorCacheEntry, now time.Time) {
	nowUnix := now.Unix()
	upstreamMonitorCache.Lock()
	defer upstreamMonitorCache.Unlock()
	for k, old := range upstreamMonitorCache.entries {
		if nowUnix >= old.StaleUntil {
			delete(upstreamMonitorCache.entries, k)
		}
	}
	if _, exists := upstreamMonitorCache.entries[fetchKey]; !exists && len(upstreamMonitorCache.entries) >= upstreamMonitorL1MaxEntries {
		var oldestKey [32]byte
		var oldestFresh int64
		first := true
		for k, old := range upstreamMonitorCache.entries {
			if first || old.FreshUntil < oldestFresh {
				oldestKey = k
				oldestFresh = old.FreshUntil
				first = false
			}
		}
		if !first {
			delete(upstreamMonitorCache.entries, oldestKey)
		}
	}
	upstreamMonitorCache.entries[fetchKey] = entry
}

func readUpstreamMonitorRedisCache(ctx context.Context, fetchKey [32]byte) (upstreamMonitorCacheEntry, bool) {
	if !upstreamMonitorRedisAvailable() {
		return upstreamMonitorCacheEntry{}, false
	}
	opCtx, cancel := context.WithTimeout(ctx, upstreamMonitorRedisOpTimeout)
	defer cancel()
	raw, err := common.RDB.Get(opCtx, upstreamMonitorSnapshotRedisKey(fetchKey)).Result()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			common.SysError("failed to read upstream monitor cache from Redis: " + err.Error())
		}
		return upstreamMonitorCacheEntry{}, false
	}
	var entry upstreamMonitorCacheEntry
	if err := common.UnmarshalJsonStr(raw, &entry); err != nil {
		return upstreamMonitorCacheEntry{}, false
	}
	return entry, true
}

func writeUpstreamMonitorCache(fetchKey [32]byte, snapshot upstreammonitor.Snapshot, now time.Time) {
	freshTTL := upstreamMonitorFreshTTL()
	staleTTL := upstreamMonitorStaleTTL()
	entry := upstreamMonitorCacheEntry{
		Snapshot:   snapshot,
		CachedAt:   now.Unix(),
		FreshUntil: now.Add(freshTTL).Unix(),
		StaleUntil: now.Add(staleTTL).Unix(),
	}
	writeUpstreamMonitorL1Cache(fetchKey, entry, now)
	if !upstreamMonitorRedisAvailable() {
		return
	}
	encoded, err := common.Marshal(entry)
	if err != nil {
		common.SysError("failed to marshal upstream monitor cache entry: " + err.Error())
		return
	}
	opCtx, cancel := context.WithTimeout(context.Background(), upstreamMonitorRedisOpTimeout)
	defer cancel()
	if err := common.RDB.Set(opCtx, upstreamMonitorSnapshotRedisKey(fetchKey), string(encoded), staleTTL).Err(); err != nil {
		common.SysError("failed to write upstream monitor cache to Redis: " + err.Error())
	}
}

func readUpstreamMonitorCache(ctx context.Context, fetchKey [32]byte) (upstreamMonitorCacheEntry, upstreamMonitorCacheState) {
	now := upstreamMonitorNow()
	nowUnix := now.Unix()

	upstreamMonitorCache.Lock()
	l1Entry, l1Found := upstreamMonitorCache.entries[fetchKey]
	upstreamMonitorCache.Unlock()

	if l1Found && nowUnix < l1Entry.FreshUntil {
		return l1Entry, upstreamMonitorCacheFresh
	}

	var bestStale upstreamMonitorCacheEntry
	hasStale := false
	if l1Found && nowUnix < l1Entry.StaleUntil {
		bestStale = l1Entry
		hasStale = true
	}

	if redisEntry, ok := readUpstreamMonitorRedisCache(ctx, fetchKey); ok && nowUnix < redisEntry.StaleUntil {
		if !hasStale || redisEntry.FreshUntil >= bestStale.FreshUntil {
			writeUpstreamMonitorL1Cache(fetchKey, redisEntry, now)
			if nowUnix < redisEntry.FreshUntil {
				return redisEntry, upstreamMonitorCacheFresh
			}
			return redisEntry, upstreamMonitorCacheStale
		}
	}

	if hasStale {
		return bestStale, upstreamMonitorCacheStale
	}
	return upstreamMonitorCacheEntry{}, upstreamMonitorCacheMiss
}

func getUpstreamMonitorBackoff(ctx context.Context, scope string) (upstreamMonitorBackoffEntry, bool) {
	nowUnix := upstreamMonitorNow().Unix()
	upstreamMonitorBackoff.Lock()
	l1, found := upstreamMonitorBackoff.entries[scope]
	upstreamMonitorBackoff.Unlock()
	if found && nowUnix < l1.Until {
		return l1, true
	}
	if !upstreamMonitorRedisAvailable() {
		return upstreamMonitorBackoffEntry{}, false
	}
	opCtx, cancel := context.WithTimeout(ctx, upstreamMonitorRedisOpTimeout)
	defer cancel()
	raw, err := common.RDB.Get(opCtx, upstreamMonitorRedisBackoffPrefix+scope).Result()
	if err != nil {
		return upstreamMonitorBackoffEntry{}, false
	}
	var entry upstreamMonitorBackoffEntry
	if err := common.UnmarshalJsonStr(raw, &entry); err != nil {
		return upstreamMonitorBackoffEntry{}, false
	}
	if nowUnix < entry.Until {
		storeUpstreamMonitorL1Backoff(scope, entry, nowUnix)
		return entry, true
	}
	return upstreamMonitorBackoffEntry{}, false
}

func readPreviousUpstreamMonitorBackoff(scope string) upstreamMonitorBackoffEntry {
	upstreamMonitorBackoff.Lock()
	l1, found := upstreamMonitorBackoff.entries[scope]
	upstreamMonitorBackoff.Unlock()
	if found {
		return l1
	}
	if !upstreamMonitorRedisAvailable() {
		return upstreamMonitorBackoffEntry{}
	}
	opCtx, cancel := context.WithTimeout(context.Background(), upstreamMonitorRedisOpTimeout)
	defer cancel()
	raw, err := common.RDB.Get(opCtx, upstreamMonitorRedisBackoffPrefix+scope).Result()
	if err != nil {
		return upstreamMonitorBackoffEntry{}
	}
	var entry upstreamMonitorBackoffEntry
	if common.UnmarshalJsonStr(raw, &entry) != nil {
		return upstreamMonitorBackoffEntry{}
	}
	return entry
}

func storeUpstreamMonitorL1Backoff(scope string, entry upstreamMonitorBackoffEntry, nowUnix int64) {
	upstreamMonitorBackoff.Lock()
	defer upstreamMonitorBackoff.Unlock()
	for k, old := range upstreamMonitorBackoff.entries {
		if nowUnix >= old.Until+int64(upstreamMonitor429StrikeDecay/time.Second) {
			delete(upstreamMonitorBackoff.entries, k)
		}
	}
	if _, exists := upstreamMonitorBackoff.entries[scope]; !exists && len(upstreamMonitorBackoff.entries) >= upstreamMonitorBackoffL1Max {
		for k := range upstreamMonitorBackoff.entries {
			delete(upstreamMonitorBackoff.entries, k)
			break
		}
	}
	upstreamMonitorBackoff.entries[scope] = entry
}

func saveUpstreamMonitorBackoff(scope string, entry upstreamMonitorBackoffEntry, ttl time.Duration, nowUnix int64) {
	storeUpstreamMonitorL1Backoff(scope, entry, nowUnix)
	if !upstreamMonitorRedisAvailable() {
		return
	}
	encoded, err := common.Marshal(entry)
	if err != nil {
		return
	}
	opCtx, cancel := context.WithTimeout(context.Background(), upstreamMonitorRedisOpTimeout)
	defer cancel()
	_ = common.RDB.Set(opCtx, upstreamMonitorRedisBackoffPrefix+scope, string(encoded), ttl).Err()
}

func recordUpstreamMonitorRateLimit(originKey string, retryAfter time.Duration) {
	now := upstreamMonitorNow()
	nowUnix := now.Unix()
	scope := upstreamMonitorOriginBackoffScope(originKey)
	prev := readPreviousUpstreamMonitorBackoff(scope)
	strikes := prev.Strikes + 1
	if prev.Until > 0 && nowUnix > prev.Until+int64(upstreamMonitor429StrikeDecay/time.Second) {
		strikes = 1
	}
	if strikes > 6 {
		strikes = 6
	}
	delay := retryAfter
	if delay <= 0 {
		delay = upstreamMonitor429BaseBackoff << (strikes - 1)
	}
	if delay > upstreamMonitor429MaxBackoff {
		delay = upstreamMonitor429MaxBackoff
	}
	entry := upstreamMonitorBackoffEntry{
		Until:   now.Add(delay).Unix(),
		Strikes: strikes,
		Status:  http.StatusTooManyRequests,
	}
	saveUpstreamMonitorBackoff(scope, entry, delay+upstreamMonitor429StrikeDecay, nowUnix)
}

func recordUpstreamMonitorFailureCooldown(fetchKey [32]byte, status int) {
	now := upstreamMonitorNow()
	nowUnix := now.Unix()
	scope := upstreamMonitorFetchBackoffScope(fetchKey)
	prev := readPreviousUpstreamMonitorBackoff(scope)
	strikes := prev.Strikes + 1
	if prev.Until > 0 && nowUnix > prev.Until+int64(upstreamMonitorFailureStrikeDecay/time.Second) {
		strikes = 1
	}
	if strikes > 4 {
		strikes = 4
	}
	delay := min(time.Duration(strikes)*upstreamMonitorFailureBaseBackoff, upstreamMonitorFailureMaxBackoff)
	entry := upstreamMonitorBackoffEntry{
		Until:   now.Add(delay).Unix(),
		Strikes: strikes,
		Status:  status,
	}
	saveUpstreamMonitorBackoff(scope, entry, delay+upstreamMonitorFailureStrikeDecay, nowUnix)
}

func clearUpstreamMonitorBackoff(scope string) {
	upstreamMonitorBackoff.Lock()
	delete(upstreamMonitorBackoff.entries, scope)
	upstreamMonitorBackoff.Unlock()
	if !upstreamMonitorRedisAvailable() {
		return
	}
	opCtx, cancel := context.WithTimeout(context.Background(), upstreamMonitorRedisOpTimeout)
	defer cancel()
	_ = common.RDB.Del(opCtx, upstreamMonitorRedisBackoffPrefix+scope).Err()
}

func tryAcquireUpstreamMonitorLock(ctx context.Context, fetchKey [32]byte) (token string, acquired bool, redisErr error) {
	if !upstreamMonitorRedisAvailable() {
		return "", true, nil
	}
	token = common.GetUUID()
	opCtx, cancel := context.WithTimeout(ctx, upstreamMonitorRedisOpTimeout)
	defer cancel()
	ok, err := common.RDB.SetNX(opCtx, upstreamMonitorLockRedisKey(fetchKey), token, upstreamMonitorRedisLockTTL).Result()
	if err != nil {
		common.SysError("failed to acquire upstream monitor Redis lock: " + err.Error())
		return "", true, err
	}
	return token, ok, nil
}

func releaseUpstreamMonitorLock(fetchKey [32]byte, token string) {
	if token == "" || !upstreamMonitorRedisAvailable() {
		return
	}
	opCtx, cancel := context.WithTimeout(context.Background(), upstreamMonitorRedisOpTimeout)
	defer cancel()
	_ = upstreamMonitorUnlockScript.Run(opCtx, common.RDB, []string{upstreamMonitorLockRedisKey(fetchKey)}, token).Err()
}

func waitForPeerUpstreamMonitorCache(ctx context.Context, fetchKey [32]byte) (upstreamMonitorCacheEntry, bool) {
	if !upstreamMonitorRedisAvailable() {
		return upstreamMonitorCacheEntry{}, false
	}
	waitCtx, cancel := context.WithTimeout(ctx, upstreamMonitorPeerWaitMax)
	defer cancel()
	ticker := time.NewTicker(upstreamMonitorPeerPollInterval)
	defer ticker.Stop()

	lockKey := upstreamMonitorLockRedisKey(fetchKey)
	for {
		select {
		case <-waitCtx.Done():
			return upstreamMonitorCacheEntry{}, false
		case <-ticker.C:
			if entry, state := readUpstreamMonitorCache(waitCtx, fetchKey); state != upstreamMonitorCacheMiss {
				return entry, true
			}
			opCtx, opCancel := context.WithTimeout(waitCtx, upstreamMonitorRedisOpTimeout)
			exists, err := common.RDB.Exists(opCtx, lockKey).Result()
			opCancel()
			if err != nil || exists == 0 {
				if entry, state := readUpstreamMonitorCache(waitCtx, fetchKey); state != upstreamMonitorCacheMiss {
					return entry, true
				}
				return upstreamMonitorCacheEntry{}, false
			}
		}
	}
}

func paceUpstreamMonitorOrigin(ctx context.Context, originKey string) error {
	pace := upstreamMonitorOriginPace()
	if pace <= 0 {
		return nil
	}
	now := upstreamMonitorNow()
	upstreamMonitorOriginPacer.Lock()
	if len(upstreamMonitorOriginPacer.nextAllowed) >= upstreamMonitorOriginPaceL1Max {
		for k, ts := range upstreamMonitorOriginPacer.nextAllowed {
			if !now.Before(ts) {
				delete(upstreamMonitorOriginPacer.nextAllowed, k)
			}
		}
		if len(upstreamMonitorOriginPacer.nextAllowed) >= upstreamMonitorOriginPaceL1Max {
			for k := range upstreamMonitorOriginPacer.nextAllowed {
				delete(upstreamMonitorOriginPacer.nextAllowed, k)
				break
			}
		}
	}
	slot := upstreamMonitorOriginPacer.nextAllowed[originKey]
	if slot.Before(now) {
		slot = now
	}
	upstreamMonitorOriginPacer.nextAllowed[originKey] = slot.Add(pace)
	wait := slot.Sub(now)
	upstreamMonitorOriginPacer.Unlock()

	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		d := time.Duration(secs) * time.Second
		if d < 5*time.Second {
			return 5 * time.Second
		}
		if d > upstreamMonitor429MaxBackoff {
			return upstreamMonitor429MaxBackoff
		}
		return d
	}
	if ts, err := http.ParseTime(raw); err == nil {
		d := ts.Sub(now)
		if d <= 0 {
			return 0
		}
		if d < 5*time.Second {
			return 5 * time.Second
		}
		if d > upstreamMonitor429MaxBackoff {
			return upstreamMonitor429MaxBackoff
		}
		return d
	}
	return 0
}

func filterCachedSnapshot(snapshot upstreammonitor.Snapshot, groupIDs []int, cached bool) upstreammonitor.Snapshot {
	filtered := upstreammonitor.FilterGroups(snapshot, groupIDs)
	filtered.Cached = cached
	return filtered
}

// FetchChannelUpstreamMonitor only sends explicitly configured monitor headers.
// Relay API keys and header overrides are deliberately not inherited. Snapshots
// are cached across L1 memory and Redis (when enabled) by unique upstream fetch
// fingerprint, with per-channel GroupID filtering applied on read.
func FetchChannelUpstreamMonitor(ctx context.Context, channel *model.Channel, config upstreammonitor.Config) (upstreammonitor.Snapshot, error) {
	target, err := resolveUpstreamMonitorTarget(channel, config)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	entry, state := readUpstreamMonitorCache(ctx, target.fetchKey)
	if state == upstreamMonitorCacheFresh {
		return filterCachedSnapshot(entry.Snapshot, target.config.GroupIDs, true), nil
	}
	if _, limited := getUpstreamMonitorBackoff(ctx, upstreamMonitorOriginBackoffScope(target.originKey)); limited {
		if state == upstreamMonitorCacheStale {
			return filterCachedSnapshot(entry.Snapshot, target.config.GroupIDs, true), nil
		}
		return upstreammonitor.Snapshot{}, &upstreamMonitorHTTPError{status: http.StatusTooManyRequests}
	}
	snapshot, err := coalescedFetchUpstreamMonitor(ctx, target, false, false)
	if err != nil {
		var httpErr *upstreamMonitorHTTPError
		if state == upstreamMonitorCacheStale && errors.As(err, &httpErr) && httpErr.status == http.StatusTooManyRequests {
			return filterCachedSnapshot(entry.Snapshot, target.config.GroupIDs, true), nil
		}
		return upstreammonitor.Snapshot{}, err
	}
	return upstreammonitor.FilterGroups(snapshot, target.config.GroupIDs), nil
}

// FetchChannelUpstreamMonitorForMarketplace reads from the shared L1/Redis cache
// using Stale-While-Revalidate so user traffic never amplifies upstream request
// rate. Fresh and stale entries return immediately; stale entries schedule at
// most one deduplicated background refresh. Only a cold cache miss falls back
// to a coalesced, distributed-locked upstream fetch.
func FetchChannelUpstreamMonitorForMarketplace(ctx context.Context, channel *model.Channel, config upstreammonitor.Config) (upstreammonitor.Snapshot, error) {
	target, err := resolveUpstreamMonitorTarget(channel, config)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	entry, state := readUpstreamMonitorCache(ctx, target.fetchKey)
	switch state {
	case upstreamMonitorCacheFresh:
		return filterCachedSnapshot(entry.Snapshot, target.config.GroupIDs, true), nil
	case upstreamMonitorCacheStale:
		triggerAsyncUpstreamMonitorRefresh(target)
		return filterCachedSnapshot(entry.Snapshot, target.config.GroupIDs, true), nil
	}
	if _, limited := getUpstreamMonitorBackoff(ctx, upstreamMonitorOriginBackoffScope(target.originKey)); limited {
		return upstreammonitor.Snapshot{}, &upstreamMonitorHTTPError{status: http.StatusTooManyRequests}
	}
	if _, cooling := getUpstreamMonitorBackoff(ctx, upstreamMonitorFetchBackoffScope(target.fetchKey)); cooling {
		return upstreammonitor.Snapshot{}, errors.New("Upstream monitor is temporarily backing off after a recent failure")
	}
	snapshot, err := coalescedFetchUpstreamMonitor(ctx, target, false, false)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	return upstreammonitor.FilterGroups(snapshot, target.config.GroupIDs), nil
}

func triggerAsyncUpstreamMonitorRefresh(target upstreamMonitorResolvedTarget) {
	if _, limited := getUpstreamMonitorBackoff(context.Background(), upstreamMonitorOriginBackoffScope(target.originKey)); limited {
		return
	}
	if _, cooling := getUpstreamMonitorBackoff(context.Background(), upstreamMonitorFetchBackoffScope(target.fetchKey)); cooling {
		return
	}
	upstreamMonitorAsyncRefresh.Lock()
	if _, running := upstreamMonitorAsyncRefresh.inFlight[target.fetchKey]; running {
		upstreamMonitorAsyncRefresh.Unlock()
		return
	}
	upstreamMonitorAsyncRefresh.inFlight[target.fetchKey] = struct{}{}
	upstreamMonitorAsyncRefresh.Unlock()

	if target.channel != nil {
		channelCopy := *target.channel
		target.channel = &channelCopy
	}
	gopool.Go(func() {
		defer func() {
			upstreamMonitorAsyncRefresh.Lock()
			delete(upstreamMonitorAsyncRefresh.inFlight, target.fetchKey)
			upstreamMonitorAsyncRefresh.Unlock()
		}()
		timeout := 20 * time.Second
		if target.config.RefreshToken != "" {
			timeout = 55 * time.Second
		}
		refreshCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_, _ = coalescedFetchUpstreamMonitor(refreshCtx, target, true, true)
	})
}

// TriggerChannelUpstreamMonitorWarmup asynchronously populates the shared cache
// after an admin enables or updates a channel's upstream monitor configuration.
func TriggerChannelUpstreamMonitorWarmup(channel *model.Channel, config upstreammonitor.Config) {
	if channel == nil || channel.Status != common.ChannelStatusEnabled || !config.Enabled {
		return
	}
	channelCopy := *channel
	target, err := resolveUpstreamMonitorTarget(&channelCopy, config)
	if err != nil {
		return
	}
	if _, state := readUpstreamMonitorCache(context.Background(), target.fetchKey); state == upstreamMonitorCacheFresh {
		return
	}
	triggerAsyncUpstreamMonitorRefresh(target)
}

// FetchModelGroupUpstreamMonitor fetches monitoring data for a (model, group)
// configuration in direct/admin mode. Manual mode returns immediately without
// hitting any external service; upstream mode shares the L1/Redis cache, lock,
// pacing, and 429 backoff with all other monitors pointing at the same URL.
func FetchModelGroupUpstreamMonitor(ctx context.Context, cfg upstreammonitor.ModelGroupConfig) (upstreammonitor.Snapshot, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	if !cfg.Enabled {
		return upstreammonitor.Snapshot{}, errors.New("Upstream monitoring is disabled")
	}
	if cfg.Mode == "manual" {
		return upstreammonitor.BuildManualSnapshot(cfg.Model, cfg.Group, cfg.Manual, upstreamMonitorNow()), nil
	}
	target, err := resolveModelGroupUpstreamMonitorTarget(cfg)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	entry, state := readUpstreamMonitorCache(ctx, target.fetchKey)
	if state == upstreamMonitorCacheFresh {
		return projectModelGroupSnapshot(entry.Snapshot, cfg, true), nil
	}
	if _, limited := getUpstreamMonitorBackoff(ctx, upstreamMonitorOriginBackoffScope(target.originKey)); limited {
		if state == upstreamMonitorCacheStale {
			return projectModelGroupSnapshot(entry.Snapshot, cfg, true), nil
		}
		return upstreammonitor.Snapshot{}, &upstreamMonitorHTTPError{status: http.StatusTooManyRequests}
	}
	snapshot, err := coalescedFetchUpstreamMonitor(ctx, target, false, false)
	if err != nil {
		var httpErr *upstreamMonitorHTTPError
		if state == upstreamMonitorCacheStale && errors.As(err, &httpErr) && httpErr.status == http.StatusTooManyRequests {
			return projectModelGroupSnapshot(entry.Snapshot, cfg, true), nil
		}
		return upstreammonitor.Snapshot{}, err
	}
	return projectModelGroupSnapshot(snapshot, cfg, snapshot.Cached), nil
}

// FetchModelGroupUpstreamMonitorForMarketplace reads a (model, group) monitor
// for model-square views using Stale-While-Revalidate so user traffic never
// amplifies upstream request rate.
func FetchModelGroupUpstreamMonitorForMarketplace(ctx context.Context, cfg upstreammonitor.ModelGroupConfig) (upstreammonitor.Snapshot, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	if !cfg.Enabled {
		return upstreammonitor.Snapshot{}, errors.New("Upstream monitoring is disabled")
	}
	if cfg.Mode == "manual" {
		return upstreammonitor.BuildManualSnapshot(cfg.Model, cfg.Group, cfg.Manual, upstreamMonitorNow()), nil
	}
	target, err := resolveModelGroupUpstreamMonitorTarget(cfg)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	entry, state := readUpstreamMonitorCache(ctx, target.fetchKey)
	switch state {
	case upstreamMonitorCacheFresh:
		return projectModelGroupSnapshot(entry.Snapshot, cfg, true), nil
	case upstreamMonitorCacheStale:
		triggerAsyncUpstreamMonitorRefresh(target)
		return projectModelGroupSnapshot(entry.Snapshot, cfg, true), nil
	}
	if _, limited := getUpstreamMonitorBackoff(ctx, upstreamMonitorOriginBackoffScope(target.originKey)); limited {
		return upstreammonitor.Snapshot{}, &upstreamMonitorHTTPError{status: http.StatusTooManyRequests}
	}
	if _, cooling := getUpstreamMonitorBackoff(ctx, upstreamMonitorFetchBackoffScope(target.fetchKey)); cooling {
		return upstreammonitor.Snapshot{}, errors.New("Upstream monitor is temporarily backing off after a recent failure")
	}
	snapshot, err := coalescedFetchUpstreamMonitor(ctx, target, false, false)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	return projectModelGroupSnapshot(snapshot, cfg, snapshot.Cached), nil
}

// ReadCachedModelGroupUpstreamMonitor reads only from local/Redis cache (or
// builds a manual snapshot) without issuing any outbound HTTP request.
func ReadCachedModelGroupUpstreamMonitor(ctx context.Context, cfg upstreammonitor.ModelGroupConfig) (upstreammonitor.Snapshot, bool) {
	cfg.Normalize()
	if !cfg.Enabled || cfg.Validate() != nil {
		return upstreammonitor.Snapshot{}, false
	}
	if cfg.Mode == "manual" {
		return upstreammonitor.BuildManualSnapshot(cfg.Model, cfg.Group, cfg.Manual, upstreamMonitorNow()), true
	}
	target, err := resolveModelGroupUpstreamMonitorTarget(cfg)
	if err != nil {
		return upstreammonitor.Snapshot{}, false
	}
	entry, state := readUpstreamMonitorCache(ctx, target.fetchKey)
	if state == upstreamMonitorCacheMiss {
		return upstreammonitor.Snapshot{}, false
	}
	return projectModelGroupSnapshot(entry.Snapshot, cfg, true), true
}

// TriggerModelGroupUpstreamMonitorWarmup asynchronously warms Redis/L1 after
// saving an enabled upstream (model, group) configuration.
func TriggerModelGroupUpstreamMonitorWarmup(cfg upstreammonitor.ModelGroupConfig) {
	cfg.Normalize()
	if !cfg.Enabled || cfg.Mode != "upstream" {
		return
	}
	target, err := resolveModelGroupUpstreamMonitorTarget(cfg)
	if err != nil {
		return
	}
	if _, state := readUpstreamMonitorCache(context.Background(), target.fetchKey); state == upstreamMonitorCacheFresh {
		return
	}
	triggerAsyncUpstreamMonitorRefresh(target)
}

func coalescedFetchUpstreamMonitor(ctx context.Context, target upstreamMonitorResolvedTarget, forceRefresh bool, background bool) (upstreammonitor.Snapshot, error) {
	sfKey := hex.EncodeToString(target.fetchKey[:])
	result := upstreamMonitorRequests.DoChan(sfKey, func() (any, error) {
		if !forceRefresh {
			if entry, state := readUpstreamMonitorCache(context.Background(), target.fetchKey); state == upstreamMonitorCacheFresh {
				snapshot := entry.Snapshot
				snapshot.Cached = true
				return snapshot, nil
			}
		}
		if _, limited := getUpstreamMonitorBackoff(context.Background(), upstreamMonitorOriginBackoffScope(target.originKey)); limited {
			return nil, &upstreamMonitorHTTPError{status: http.StatusTooManyRequests}
		}

		timeout := 15 * time.Second
		if target.config.RefreshToken != "" {
			timeout = 50 * time.Second // GET, refresh POST, and one retry; each is bounded to 15s.
		}
		if pace := upstreamMonitorOriginPace(); pace > 0 {
			timeout += pace
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()

		token, acquired, _ := tryAcquireUpstreamMonitorLock(fetchCtx, target.fetchKey)
		if !acquired {
			if background {
				if entry, state := readUpstreamMonitorCache(fetchCtx, target.fetchKey); state != upstreamMonitorCacheMiss {
					snapshot := entry.Snapshot
					snapshot.Cached = true
					return snapshot, nil
				}
			}
			if entry, ok := waitForPeerUpstreamMonitorCache(fetchCtx, target.fetchKey); ok {
				snapshot := entry.Snapshot
				snapshot.Cached = true
				return snapshot, nil
			}
			if background {
				return nil, errors.New("Upstream monitor refresh already in progress")
			}
			if _, limited := getUpstreamMonitorBackoff(fetchCtx, upstreamMonitorOriginBackoffScope(target.originKey)); limited {
				return nil, &upstreamMonitorHTTPError{status: http.StatusTooManyRequests}
			}
			token, acquired, _ = tryAcquireUpstreamMonitorLock(fetchCtx, target.fetchKey)
			if !acquired {
				return nil, errors.New("Upstream monitor refresh already in progress")
			}
		}
		defer releaseUpstreamMonitorLock(target.fetchKey, token)

		if !forceRefresh {
			if entry, state := readUpstreamMonitorCache(fetchCtx, target.fetchKey); state == upstreamMonitorCacheFresh {
				snapshot := entry.Snapshot
				snapshot.Cached = true
				return snapshot, nil
			}
		}

		if err := common.ValidateURLWithFetchSetting(target.endpoint, target.settings.EnableSSRFProtection, target.settings.AllowPrivateIp, target.settings.DomainFilterMode, target.settings.IpFilterMode, target.settings.DomainList, target.settings.IpList, target.settings.AllowedPorts, target.settings.ApplyIPFilterForDomain); err != nil {
			return nil, errors.New("Upstream monitor URL is blocked by fetch settings")
		}
		baseClient, err := NewProxyHttpClient(target.proxy)
		if err != nil {
			return nil, errors.New("Invalid channel proxy configuration")
		}
		if err := paceUpstreamMonitorOrigin(fetchCtx, target.originKey); err != nil {
			return nil, err
		}
		snapshot, effectiveConfig, err := fetchUpstreamMonitorWithRefresh(fetchCtx, target, baseClient)
		if err != nil {
			var httpErr *upstreamMonitorHTTPError
			if errors.As(err, &httpErr) && httpErr.status == http.StatusTooManyRequests {
				recordUpstreamMonitorRateLimit(target.originKey, httpErr.retryAfter)
			} else {
				status := 0
				if errors.As(err, &httpErr) {
					status = httpErr.status
				}
				recordUpstreamMonitorFailureCooldown(target.fetchKey, status)
			}
			return nil, err
		}

		clearUpstreamMonitorBackoff(upstreamMonitorOriginBackoffScope(target.originKey))
		clearUpstreamMonitorBackoff(upstreamMonitorFetchBackoffScope(target.fetchKey))

		effectiveKey, err := upstreamMonitorFetchKey(effectiveConfig, target.endpoint, target.proxy, target.settings)
		if err != nil {
			return nil, err
		}
		now := upstreamMonitorNow()
		writeUpstreamMonitorCache(effectiveKey, snapshot, now)
		if effectiveKey != target.fetchKey {
			clearUpstreamMonitorBackoff(upstreamMonitorFetchBackoffScope(effectiveKey))
		}
		return snapshot, nil
	})
	select {
	case <-ctx.Done():
		return upstreammonitor.Snapshot{}, ctx.Err()
	case value := <-result:
		if value.Err != nil {
			return upstreammonitor.Snapshot{}, value.Err
		}
		if value.Val == nil {
			return upstreammonitor.Snapshot{}, nil
		}
		return value.Val.(upstreammonitor.Snapshot), nil
	}
}

// A gateway reading another gateway's performance API must not trigger a
// second upstream fetch, including when a URL points back to this instance.
const MonitorReadHeader = "X-New-Api-Monitor-Read"

func fetchUpstreamMonitor(ctx context.Context, baseClient *http.Client, endpoint string, config upstreammonitor.Config) (upstreammonitor.Snapshot, error) {
	// Disable redirects and the cookie jar so monitor credentials cannot follow
	// a redirect, and login HTML cannot be mistaken for an empty healthy result.
	client := &http.Client{Transport: baseClient.Transport, Timeout: upstreamMonitorRequestTimeout, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return upstreammonitor.Snapshot{}, errors.New("Invalid upstream monitor URL")
	}
	request.Header.Set("Accept", "application/json")
	for name, value := range config.Headers {
		request.Header.Set(name, value)
	}
	request.Header.Set(MonitorReadHeader, "1")
	response, err := client.Do(request)
	if err != nil {
		// Do not expose URLs (which may contain query tokens), headers, or bodies.
		return upstreammonitor.Snapshot{}, errors.New("Unable to fetch upstream monitor data; check URL, authentication and network")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var retryAfter time.Duration
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable {
			retryAfter = parseRetryAfter(response.Header.Get("Retry-After"), upstreamMonitorNow())
		}
		httpErr := &upstreamMonitorHTTPError{status: response.StatusCode, retryAfter: retryAfter}
		if response.StatusCode == http.StatusUnauthorized && strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "application/json") {
			httpErr.reason = upstreamMonitorAuthReason(response.Body)
			// The upstream has explicitly rejected the session, not just the access token.
			httpErr.canRefresh = httpErr.reason == ""
		}
		return upstreammonitor.Snapshot{}, httpErr
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, upstreamMonitorMaxBody+1))
	if err != nil {
		return upstreammonitor.Snapshot{}, errors.New("Unable to read upstream monitor response")
	}
	if len(body) > upstreamMonitorMaxBody {
		return upstreammonitor.Snapshot{}, errors.New("Upstream monitor response exceeds 8 MiB")
	}
	var summaryGroup string
	if strings.HasSuffix(strings.TrimSuffix(request.URL.Path, "/"), "/model-performance/summary") {
		summaryGroup = strings.TrimSpace(request.URL.Query().Get("group"))
	}
	snapshot, err := upstreammonitor.ParseWithSummaryGroup(config.Adapter, body, summaryGroup)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	snapshot.FetchedAt = upstreamMonitorNow().Unix()
	snapshot.Cached = false
	return *snapshot, nil
}
