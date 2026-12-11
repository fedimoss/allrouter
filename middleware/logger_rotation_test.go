package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGinLoggersFollowRotation(t *testing.T) {
	common.LogWriterMu.Lock()
	originalOut, originalErr := gin.DefaultWriter, gin.DefaultErrorWriter
	var firstOut, firstErr, secondOut, secondErr bytes.Buffer
	gin.DefaultWriter, gin.DefaultErrorWriter = &firstOut, &firstErr
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter, gin.DefaultErrorWriter = originalOut, originalErr
		common.LogWriterMu.Unlock()
	})
	server := gin.New()
	server.Use(gin.CustomRecoveryWithWriter(common.ErrorLogWriter, func(c *gin.Context, _ any) {
		c.AbortWithStatus(http.StatusInternalServerError)
	}))
	SetUpLogger(server)
	server.GET("/before", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	server.GET("/after", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	server.GET("/panic", func(c *gin.Context) { panic("rotation test panic") })
	request := func(path string, status int) {
		t.Helper()
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, status, recorder.Code)
	}
	request("/before", http.StatusOK)
	request("/panic", http.StatusInternalServerError)
	require.Contains(t, firstOut.String(), "GET /before")
	require.Contains(t, firstErr.String(), "rotation test panic")
	firstOut.Reset()
	firstErr.Reset()
	common.LogWriterMu.Lock()
	gin.DefaultWriter, gin.DefaultErrorWriter = &secondOut, &secondErr
	common.LogWriterMu.Unlock()
	request("/after", http.StatusOK)
	request("/panic", http.StatusInternalServerError)
	require.Contains(t, secondOut.String(), "GET /after")
	require.Contains(t, secondErr.String(), "rotation test panic")
	require.Empty(t, firstOut.String())
	require.Empty(t, firstErr.String())
}
