package middleware

import (
	"context"
	_ "embed"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/go-redis/redis/v8"
)

//go:embed lua/model_rate_limit_success.lua
var modelSuccessRateLimitLua string

var modelSuccessRateLimitScript = redis.NewScript(modelSuccessRateLimitLua)

type redisModelRateLimitReservation struct {
	client *redis.Client
	keys   []string
	id     string
	window time.Duration
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

func reserveRedisModelSuccess(ctx context.Context, client *redis.Client, key string, maximum int, window time.Duration) (*redisModelRateLimitReservation, error) {
	if maximum <= 0 || window < time.Millisecond {
		return nil, fmt.Errorf("invalid model rate limit reservation")
	}
	r := &redisModelRateLimitReservation{
		client: client,
		keys:   []string{key, key + ":window"},
		id:     common.GetUUID(),
		window: window,
		done:   make(chan struct{}),
	}
	allowed, err := limiter.EvalScript(ctx, client, modelSuccessRateLimitScript, r.keys,
		"reserve", r.id, window.Milliseconds(), maximum, time.Now().Add(-window).Format(timeFormat), 0).Int()
	if err != nil || allowed != 1 {
		return nil, err
	}
	leaseCtx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go r.keepAlive(leaseCtx)
	return r, nil
}

func (r *redisModelRateLimitReservation) keepAlive(ctx context.Context) {
	defer close(r.done)
	interval := min(r.window/3, 10*time.Second)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			opCtx, cancel := context.WithTimeout(ctx, min(interval, 5*time.Second))
			_, err := limiter.EvalScript(opCtx, r.client, modelSuccessRateLimitScript, r.keys,
				"renew", r.id, r.window.Milliseconds()).Result()
			cancel()
			if err != nil && ctx.Err() == nil {
				common.SysError(fmt.Sprintf("failed to renew model rate limit reservation: %v", err))
			}
		}
	}
}

func (r *redisModelRateLimitReservation) Complete(success bool) {
	if r == nil {
		return
	}
	r.once.Do(func() {
		// Wait for any renewal to finish before releasing the slot, otherwise a
		// late renewal could recreate a reservation after a failed request.
		r.cancel()
		<-r.done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		completed := 0
		if success {
			completed = 1
		}
		if err := limiter.EvalScript(ctx, r.client, modelSuccessRateLimitScript, r.keys,
			"complete", r.id, r.window.Milliseconds(), 0, "", completed).Err(); err != nil {
			common.SysError(fmt.Sprintf("failed to complete model rate limit reservation: %v", err))
		}
	})
}
