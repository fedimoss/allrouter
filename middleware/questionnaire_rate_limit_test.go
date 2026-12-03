package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestQuestionnaireUploadRateLimitAppliesHourlyBucket 分钟桶放行后仍受小时桶约束。
func TestQuestionnaireUploadRateLimitAppliesHourlyBucket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())

	previousMinute := questionnaireUploadRateLimitNum
	previousHourly := questionnaireUploadHourlyRateLimitNum
	previousRedisEnabled := common.RedisEnabled
	questionnaireUploadRateLimitNum = 100
	questionnaireUploadHourlyRateLimitNum = 1
	common.RedisEnabled = false
	t.Cleanup(func() {
		questionnaireUploadRateLimitNum = previousMinute
		questionnaireUploadHourlyRateLimitNum = previousHourly
		common.RedisEnabled = previousRedisEnabled
	})

	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	router := gin.New()
	router.POST("/upload", QuestionnaireUploadRateLimit(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	request := func() int {
		req := httptest.NewRequest(http.MethodPost, "/upload", nil)
		req.RemoteAddr = "192.0.2.20:1234"
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder.Code
	}

	require.Equal(t, http.StatusNoContent, request())
	require.Equal(t, http.StatusTooManyRequests, request())
}

// TestQuestionnaireSubmitRateLimitAppliesHourlyBucket 提交接口的分钟桶放行后仍受小时桶约束。
func TestQuestionnaireSubmitRateLimitAppliesHourlyBucket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())

	previousMinute := questionnaireSubmitRateLimitNum
	previousHourly := questionnaireSubmitHourlyRateLimitNum
	previousRedisEnabled := common.RedisEnabled
	questionnaireSubmitRateLimitNum = 100
	questionnaireSubmitHourlyRateLimitNum = 1
	common.RedisEnabled = false
	t.Cleanup(func() {
		questionnaireSubmitRateLimitNum = previousMinute
		questionnaireSubmitHourlyRateLimitNum = previousHourly
		common.RedisEnabled = previousRedisEnabled
	})

	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	router := gin.New()
	router.POST("/submit", QuestionnaireSubmitRateLimit(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	request := func() int {
		req := httptest.NewRequest(http.MethodPost, "/submit", nil)
		req.RemoteAddr = "192.0.2.21:1234"
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder.Code
	}

	require.Equal(t, http.StatusNoContent, request())
	require.Equal(t, http.StatusTooManyRequests, request())
}
