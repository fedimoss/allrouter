package controller

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

const (
	channelTestStatusRedisKey = "new-api:channel-test:status"
	channelTestResultRedisKey = "new-api:channel-test:result"
	channelTestStatusLease    = 2 * time.Minute
)

type channelTestFailureView struct {
	ChannelID   int    `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	Model       string `json:"model,omitempty"`
	Error       string `json:"error"`
}

type channelTestModelResult struct {
	channelTestMeasurements
	Model       string    `json:"model"`
	ChannelID   int       `json:"channel_id"`
	ChannelName string    `json:"channel_name"`
	Groups      []string  `json:"groups,omitempty"`
	Success     bool      `json:"success"`
	LatencyMS   int64     `json:"latency_ms"`
	TestedAt    time.Time `json:"tested_at"`
}

// History keeps per-run model/group measurements, without channel identities.
type channelTestHistoryPoint struct {
	channelTestMeasurements
	Model        string    `json:"model"`
	Group        string    `json:"group"`
	TestedAt     time.Time `json:"tested_at"`
	MeasuredAt   time.Time `json:"measured_at,omitzero"`
	Requests     int64     `json:"requests"`
	Successes    int64     `json:"successes"`
	TotalLatency int64     `json:"total_latency"`
}

type channelTestStatusView struct {
	Enabled           bool                      `json:"enabled"`
	IntervalMinutes   float64                   `json:"interval_minutes"`
	Running           bool                      `json:"running"`
	HasResult         bool                      `json:"has_result"`
	AllHealthy        bool                      `json:"all_healthy"`
	Trigger           string                    `json:"trigger,omitempty"`
	UpdatedAt         time.Time                 `json:"updated_at"`
	LastRunStartedAt  *time.Time                `json:"last_run_started_at,omitempty"`
	LastRunFinishedAt *time.Time                `json:"last_run_finished_at,omitempty"`
	LastRunDurationMS int64                     `json:"last_run_duration_ms,omitempty"`
	TotalChannels     int                       `json:"total_channels"`
	TestedChannels    int                       `json:"tested_channels"`
	SkippedChannels   int                       `json:"skipped_channels"`
	HealthyChannels   int                       `json:"healthy_channels"`
	UnhealthyChannels int                       `json:"unhealthy_channels"`
	TotalModels       int                       `json:"total_models"`
	TestedModels      int                       `json:"tested_models"`
	HealthyModels     int                       `json:"healthy_models"`
	UnhealthyModels   int                       `json:"unhealthy_models"`
	Failures          []channelTestFailureView  `json:"failures,omitempty"`
	ModelResults      []channelTestModelResult  `json:"model_results,omitempty"`
	History           []channelTestHistoryPoint `json:"history,omitempty"`
	Error             string                    `json:"error,omitempty"`
}

// Run counters are owned by the test goroutine. Readers and the heartbeat only
// access immutable snapshots under channelTestStatusMu.
type channelTestRun struct {
	startedAt         time.Time
	totalChannels     int
	testedChannels    int
	skippedChannels   int
	healthyChannels   int
	unhealthyChannels int
	totalModels       int
	testedModels      int
	healthyModels     int
	unhealthyModels   int
	failures          []channelTestFailureView
	modelResults      []channelTestModelResult
	lastPersistedAt   time.Time
}

var (
	channelTestStatusMu      sync.RWMutex
	channelTestStatus        channelTestStatusView
	channelTestLastResult    channelTestStatusView
	channelTestPersistMu     sync.Mutex
	channelTestLastPersisted time.Time
)

func channelTestStatusConfig() (bool, float64) {
	config := operation_setting.GetMonitorSetting()
	return config.AutoTestChannelEnabled, config.AutoTestChannelMinutes
}

func channelTestAllowlist(allowlist string) map[string]bool {
	allowed := make(map[string]bool)
	for _, name := range strings.FieldsFunc(allowlist, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == '，'
	}) {
		if name = strings.TrimSpace(name); name != "" {
			allowed[name] = true
		}
	}
	return allowed
}

func filterAutomaticChannelTestModels(models []string, allowed map[string]bool) []string {
	filtered := make([]string, 0, len(models))
	seen := make(map[string]bool)
	for _, name := range models {
		name = strings.TrimSpace(name)
		if allowed[name] && !seen[name] {
			filtered = append(filtered, name)
			seen[name] = true
		}
	}
	return filtered
}

func cloneChannelTestStatus(status channelTestStatusView) channelTestStatusView {
	status.Failures = append([]channelTestFailureView(nil), status.Failures...)
	status.ModelResults = append([]channelTestModelResult(nil), status.ModelResults...)
	status.History = append([]channelTestHistoryPoint(nil), status.History...)
	for i := range status.ModelResults {
		status.ModelResults[i].Groups = append([]string(nil), status.ModelResults[i].Groups...)
	}
	if status.LastRunStartedAt != nil {
		startedAt := *status.LastRunStartedAt
		status.LastRunStartedAt = &startedAt
	}
	if status.LastRunFinishedAt != nil {
		finishedAt := *status.LastRunFinishedAt
		status.LastRunFinishedAt = &finishedAt
	}
	return status
}

func persistChannelTestStatus(status channelTestStatusView) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	data, err := common.Marshal(status)
	if err != nil {
		common.SysError("failed to marshal channel test status: " + err.Error())
		return
	}
	channelTestPersistMu.Lock()
	defer channelTestPersistMu.Unlock()
	// A delayed heartbeat must not overwrite a newer progress/final snapshot.
	if status.UpdatedAt.Before(channelTestLastPersisted) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// Keep an expired heartbeat visible as a failed run instead of silently
	// reverting workers to an older successful result after the lease expires.
	ttl := 30 * 24 * time.Hour
	pipe := common.RDB.TxPipeline()
	if !status.Running {
		pipe.Set(ctx, channelTestResultRedisKey, string(data), ttl)
	}
	pipe.Set(ctx, channelTestStatusRedisKey, string(data), ttl)
	if _, err = pipe.Exec(ctx); err != nil {
		common.SysError("failed to persist channel test status: " + err.Error())
		return
	}
	channelTestLastPersisted = status.UpdatedAt
}

func loadPersistedChannelTestStatus(key string) (channelTestStatusView, bool) {
	if !common.RedisEnabled || common.RDB == nil {
		return channelTestStatusView{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	data, err := common.RDB.Get(ctx, key).Bytes()
	if err != nil || len(data) == 0 {
		return channelTestStatusView{}, false
	}
	var status channelTestStatusView
	if err = common.Unmarshal(data, &status); err != nil {
		common.SysError("failed to unmarshal channel test status: " + err.Error())
		return channelTestStatusView{}, false
	}
	return status, true
}

func newerChannelTestStatus(local, shared channelTestStatusView) channelTestStatusView {
	if shared.UpdatedAt.After(local.UpdatedAt) {
		return shared
	}
	return local
}

func completedChannelTestStatusSnapshot() channelTestStatusView {
	channelTestStatusMu.RLock()
	status := cloneChannelTestStatus(channelTestLastResult)
	channelTestStatusMu.RUnlock()
	// Keep completed measurements available while the next run is in progress.
	if shared, ok := loadPersistedChannelTestStatus(channelTestResultRedisKey); ok {
		status = newerChannelTestStatus(status, shared)
	}
	status.Enabled, status.IntervalMinutes = channelTestStatusConfig()
	return status
}

func channelTestStatusSnapshot() channelTestStatusView {
	channelTestStatusMu.RLock()
	status := cloneChannelTestStatus(channelTestStatus)
	channelTestStatusMu.RUnlock()
	// The scheduled task runs on the master; a worker must prefer its newer
	// shared snapshot, including a completed run replacing a local running one.
	if shared, ok := loadPersistedChannelTestStatus(channelTestStatusRedisKey); ok {
		status = newerChannelTestStatus(status, shared)
	}
	if status.Running && time.Since(status.UpdatedAt) > channelTestStatusLease {
		status.Running = false
		status.AllHealthy = false
		status.Error = "Scheduled channel test heartbeat expired"
	}
	if status.UpdatedAt.IsZero() {
		status = completedChannelTestStatusSnapshot()
	}
	status.Enabled, status.IntervalMinutes = channelTestStatusConfig()
	if !status.Running && status.HasResult && status.TestedModels > 0 && status.Error == "" &&
		(status.LastRunFinishedAt == nil || time.Since(*status.LastRunFinishedAt) > channelTestFreshness(status.IntervalMinutes)) {
		status.AllHealthy = false
		status.Error = "Scheduled channel test results expired"
	}
	return status
}

func beginChannelTestStatus(totalChannels, skippedChannels, totalModels int) *channelTestRun {
	run := &channelTestRun{
		startedAt: time.Now(), totalChannels: totalChannels,
		skippedChannels: skippedChannels, totalModels: totalModels,
	}
	publishChannelTestProgress(run, true)
	return run
}

func (run *channelTestRun) snapshot() channelTestStatusView {
	return channelTestStatusView{
		Running: true, Trigger: "automatic", UpdatedAt: time.Now(),
		LastRunStartedAt: &run.startedAt, TotalChannels: run.totalChannels,
		TestedChannels: run.testedChannels, SkippedChannels: run.skippedChannels,
		HealthyChannels: run.healthyChannels, UnhealthyChannels: run.unhealthyChannels,
		TotalModels: run.totalModels, TestedModels: run.testedModels,
		HealthyModels: run.healthyModels, UnhealthyModels: run.unhealthyModels,
		Failures: append([]channelTestFailureView(nil), run.failures...),
	}
}

func publishChannelTestProgress(run *channelTestRun, force bool) {
	status := run.snapshot()
	channelTestStatusMu.Lock()
	channelTestStatus = status
	channelTestStatusMu.Unlock()
	if force || time.Since(run.lastPersistedAt) >= time.Second {
		run.lastPersistedAt = time.Now()
		persistChannelTestStatus(status)
	}
}

func startChannelTestStatusHeartbeat(run *channelTestRun) func() {
	if run == nil {
		return func() {}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				channelTestStatusMu.Lock()
				channelTestStatus.UpdatedAt = time.Now()
				status := cloneChannelTestStatus(channelTestStatus)
				channelTestStatusMu.Unlock()
				persistChannelTestStatus(status)
			}
		}
	}()
	return func() { close(stop); <-done }
}

func recordChannelTestResult(run *channelTestRun, channel *model.Channel, modelName string, latencyMS int64, err error) {
	recordMeasuredChannelTestResult(run, channel, modelName, latencyMS, err, channelTestMeasurements{})
}

// Do not persist upstream bodies, URLs or arbitrary errors in monitoring snapshots.
func channelTestFailureLabel(err error) string {
	var apiErr *types.NewAPIError
	if errors.As(err, &apiErr) && apiErr != nil {
		if apiErr.GetErrorCode() == types.ErrorCodeChannelResponseTimeExceeded {
			return "Channel response time exceeded"
		}
		if apiErr.StatusCode >= 400 && apiErr.StatusCode <= 599 {
			return "HTTP " + strconv.Itoa(apiErr.StatusCode)
		}
	}
	return "Test run failed"
}

func recordMeasuredChannelTestResult(run *channelTestRun, channel *model.Channel, modelName string, latencyMS int64, err error, measurements channelTestMeasurements) {
	if run == nil {
		return
	}
	run.testedModels++
	result := channelTestModelResult{
		Model: modelName, ChannelID: channel.Id, ChannelName: channel.Name,
		Groups:  append([]string(nil), channel.GetGroups()...),
		Success: err == nil, LatencyMS: latencyMS, TestedAt: time.Now(),
	}
	if err == nil {
		run.healthyModels++
		result.channelTestMeasurements = measurements
	} else {
		run.unhealthyModels++
		if len(run.failures) < 100 {
			run.failures = append(run.failures, channelTestFailureView{
				ChannelID: channel.Id, ChannelName: channel.Name, Model: modelName, Error: channelTestFailureLabel(err),
			})
		}
	}
	// The UI failure list is capped, but measurements must include every model.
	run.modelResults = append(run.modelResults, result)
	publishChannelTestProgress(run, false)
}

func recordChannelTestChannelResult(run *channelTestRun, err error) {
	if run == nil {
		return
	}
	run.testedChannels++
	if err == nil {
		run.healthyChannels++
	} else {
		run.unhealthyChannels++
	}
	publishChannelTestProgress(run, false)
}

func finishChannelTestStatus(run *channelTestRun, runErr error) {
	if run == nil {
		return
	}
	now := time.Now()
	status := run.snapshot()
	status.Running, status.HasResult = false, true
	status.LastRunFinishedAt = &now
	status.LastRunDurationMS = now.Sub(run.startedAt).Milliseconds()
	switch {
	case runErr != nil:
		status.Error = "Test run failed"
	case run.testedModels != run.totalModels || run.testedChannels+run.skippedChannels != run.totalChannels:
		status.Error = "Scheduled channel test stopped before all models completed"
	default:
		status.ModelResults = append([]channelTestModelResult(nil), run.modelResults...)
	}
	status.AllHealthy = status.Error == "" && run.testedModels > 0 && run.unhealthyModels == 0
	// An individual failed probe is an observation. An aborted run is not.
	status.History = appendChannelTestHistory(completedChannelTestStatusSnapshot().History, status.ModelResults, now)
	channelTestStatusMu.Lock()
	channelTestStatus, channelTestLastResult = status, status
	channelTestStatusMu.Unlock()
	persistChannelTestStatus(status)
}

type channelTestKey struct{ model, group string }

func aggregateChannelTests(results []channelTestModelResult, finished, cutoff time.Time) map[channelTestKey]channelTestHistoryPoint {
	current := make(map[channelTestKey]channelTestHistoryPoint)
	for _, result := range results {
		measured := result.TestedAt
		if measured.IsZero() {
			measured = finished // Legacy snapshots didn't always include per-model times.
		}
		if measured.Before(cutoff) {
			continue
		}
		groups := result.Groups
		if len(groups) == 0 {
			groups = []string{"default"}
		} else if slices.Contains(groups, "all") {
			groups = []string{"all"}
		}
		seen := make(map[string]bool)
		for _, group := range groups {
			if seen[group] {
				continue
			}
			seen[group] = true
			k := channelTestKey{result.Model, group}
			point := current[k]
			point.Model, point.Group, point.TestedAt = result.Model, group, finished
			sample := channelTestHistoryPoint{MeasuredAt: measured, Requests: 1, TotalLatency: result.LatencyMS}
			if result.Success {
				sample.Successes = 1
				sample.channelTestMeasurements = result.channelTestMeasurements
			}
			point.add(sample)
			current[k] = point
		}
	}
	return current
}

func appendChannelTestHistory(previous []channelTestHistoryPoint, results []channelTestModelResult, now time.Time) []channelTestHistoryPoint {
	current := aggregateChannelTests(results, now, time.Time{})
	counts := make(map[channelTestKey]int)
	history := make([]channelTestHistoryPoint, 0, len(previous)+len(current))
	// Iterate in reverse to retain the latest 48 actual observations per group.
	for k, point := range current {
		history = append(history, point)
		counts[k]++
	}
	cutoff := now.Add(-30 * 24 * time.Hour)
	for i := len(previous) - 1; i >= 0; i-- {
		point := previous[i]
		k := channelTestKey{point.Model, point.Group}
		if counts[k] >= 48 || point.TestedAt.Before(cutoff) || point.Requests <= 0 {
			continue
		}
		counts[k]++
		history = append(history, point)
	}
	// Restore chronological order within each model/group, independent of maps.
	slices.SortFunc(history, func(a, b channelTestHistoryPoint) int { return a.TestedAt.Compare(b.TestedAt) })
	return history
}

func abortChannelTestStatus(err error) {
	run := beginChannelTestStatus(0, 0, 0)
	finishChannelTestStatus(run, err)
}

func GetAutomaticChannelTestModels(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	models, err := model.EnabledChannelTestModels(c.Request.Context())
	if err != nil {
		common.ApiErrorMsg(c, "Unable to load enabled channel models")
		return
	}
	common.ApiSuccess(c, models)
}

// RootAuth is applied at the route; raw channel identities never enter the
// public model-performance response.
func GetAutomaticChannelTestStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	status := channelTestStatusSnapshot()
	status.ModelResults = nil // Only counters and bounded failure details are needed by the panel.
	status.History = nil
	common.ApiSuccess(c, status)
}
