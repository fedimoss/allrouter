package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

func TestRedisRateLimitersPreserveCanceledRequestErrorHandling(t *testing.T) {
	previousGinMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	previousRedisClient := common.RDB
	previousRedisEnabled := common.RedisEnabled
	server := miniredis.RunT(t)
	common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	common.RedisEnabled = true
	t.Cleanup(func() {
		gin.SetMode(previousGinMode)
		_ = common.RDB.Close()
		common.RDB = previousRedisClient
		common.RedisEnabled = previousRedisEnabled
	})

	for _, limiter := range []struct {
		name       string
		middleware gin.HandlerFunc
	}{
		{name: "IP limiter", middleware: rateLimitFactory(1, 30, "CANCEL-IP")},
		{name: "user limiter", middleware: userRateLimitFactory(1, 30, "CANCEL-USER")},
	} {
		t.Run(limiter.name, func(t *testing.T) {
			for _, test := range []struct {
				name       string
				deadline   bool
				wantStatus int
			}{
				{name: "client canceled", wantStatus: http.StatusOK},
				{name: "deadline exceeded", deadline: true, wantStatus: http.StatusOK},
			} {
				t.Run(test.name, func(t *testing.T) {
					server.FlushAll()
					ctx, cancel := context.WithCancel(context.Background())
					if test.deadline {
						cancel()
						ctx, cancel = context.WithDeadline(context.Background(), time.Unix(0, 0))
					}
					cancel()
					request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
					request.RemoteAddr = "192.0.2.10:12345"
					recorder := httptest.NewRecorder()
					downstreamCalled := false
					router := gin.New()
					router.GET("/", func(c *gin.Context) { c.Set("id", 9) }, limiter.middleware, func(c *gin.Context) {
						downstreamCalled = true
					})

					router.ServeHTTP(recorder, request)

					require.Equal(t, test.wantStatus, recorder.Code)
					require.True(t, downstreamCalled)
					require.Empty(t, recorder.Body.String())
				})
			}
		})
	}
}
