package service

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/bytedance/gopkg/util/gopool"
)

const (
	upstreamMonitorSyncStartupDelay = 2 * time.Second
	upstreamMonitorSyncConcurrency  = 2
)

var (
	upstreamMonitorSyncOnce    sync.Once
	upstreamMonitorSyncRunning atomic.Bool
)

// StartUpstreamMonitorSyncTask starts the background collector that
// periodically pulls upstream monitoring snapshots and refreshes the shared
// L1/Redis cache before fresh TTL expires. In multi-node deployments with
// Redis enabled, only the master node runs the collector while other instances
// serve directly from Redis.
func StartUpstreamMonitorSyncTask() {
	upstreamMonitorSyncOnce.Do(func() {
		if !upstreamMonitorSyncEnabled() {
			logger.LogInfo(context.Background(), "upstream monitor sync task disabled by UPSTREAM_MONITOR_SYNC_ENABLED")
			return
		}
		if !common.IsMasterNode && upstreamMonitorRedisAvailable() {
			return
		}

		gopool.Go(func() {
			interval := upstreamMonitorSyncInterval()
			logger.LogInfo(context.Background(), fmt.Sprintf(
				"upstream monitor sync task started: interval=%s fresh_ttl=%s stale_ttl=%s redis=%v",
				interval, upstreamMonitorFreshTTL(), upstreamMonitorStaleTTL(), upstreamMonitorRedisAvailable(),
			))

			startupTimer := time.NewTimer(upstreamMonitorSyncStartupDelay)
			<-startupTimer.C
			runUpstreamMonitorSyncOnce(context.Background())

			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for range ticker.C {
				runUpstreamMonitorSyncOnce(context.Background())
			}
		})
	})
}

func runUpstreamMonitorSyncOnce(ctx context.Context) {
	if !upstreamMonitorSyncRunning.CompareAndSwap(false, true) {
		return
	}
	defer upstreamMonitorSyncRunning.Store(false)

	records, err := model.ListEnabledChannelUpstreamMonitors(ctx)
	if err != nil {
		logger.LogError(ctx, fmt.Sprintf("upstream monitor sync: list enabled channels failed: %v", err))
		return
	}
	if len(records) == 0 {
		return
	}

	// Deduplicate across channels that share the exact same upstream endpoint,
	// adapter, credentials, proxy, and fetch policy. When multiple channels
	// share a fetchKey, prefer one with a refresh token configured.
	unique := make([]upstreamMonitorResolvedTarget, 0, len(records))
	indexByKey := make(map[[32]byte]int, len(records))
	for _, record := range records {
		target, err := resolveUpstreamMonitorTarget(record.Channel, record.Config)
		if err != nil {
			continue
		}
		if idx, exists := indexByKey[target.fetchKey]; exists {
			if unique[idx].config.RefreshToken == "" && target.config.RefreshToken != "" {
				unique[idx] = target
			}
			continue
		}
		indexByKey[target.fetchKey] = len(unique)
		unique = append(unique, target)
	}
	if len(unique) == 0 {
		return
	}

	jobs := make(chan upstreamMonitorResolvedTarget)
	var workers sync.WaitGroup
	workerCount := min(upstreamMonitorSyncConcurrency, len(unique))
	for range workerCount {
		workers.Go(func() {
			for target := range jobs {
				syncUpstreamMonitorTarget(ctx, target)
			}
		})
	}
	for _, target := range unique {
		if ctx.Err() != nil {
			break
		}
		jobs <- target
	}
	close(jobs)
	workers.Wait()
}

func syncUpstreamMonitorTarget(ctx context.Context, target upstreamMonitorResolvedTarget) {
	if ctx.Err() != nil {
		return
	}
	now := upstreamMonitorNow()
	if entry, state := readUpstreamMonitorCache(ctx, target.fetchKey); state == upstreamMonitorCacheFresh {
		minAge := min(upstreamMonitorSyncInterval()/2, upstreamMonitorFreshTTL()/2)
		if entry.CachedAt > 0 && now.Unix()-entry.CachedAt < int64(minAge/time.Second) {
			return
		}
	}
	if _, limited := getUpstreamMonitorBackoff(ctx, upstreamMonitorOriginBackoffScope(target.originKey)); limited {
		return
	}
	if _, cooling := getUpstreamMonitorBackoff(ctx, upstreamMonitorFetchBackoffScope(target.fetchKey)); cooling {
		return
	}
	if upstreamMonitorRedisAvailable() {
		opCtx, cancel := context.WithTimeout(ctx, upstreamMonitorRedisOpTimeout)
		exists, err := common.RDB.Exists(opCtx, upstreamMonitorLockRedisKey(target.fetchKey)).Result()
		cancel()
		if err == nil && exists > 0 {
			return
		}
	}
	timeout := 20 * time.Second
	if target.config.RefreshToken != "" {
		timeout = 55 * time.Second
	}
	if pace := upstreamMonitorOriginPace(); pace > 0 {
		timeout += pace
	}
	syncCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, err := coalescedFetchUpstreamMonitor(syncCtx, target, true, true); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("upstream monitor sync failed for channel %d: %v", target.channel.Id, err))
	}
}
