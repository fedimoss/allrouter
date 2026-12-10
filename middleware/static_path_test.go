package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRejectQuestionnairePathTraversal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name    string
		path    string
		blocked bool
	}{
		{"normal questionnaire file", "/static/questionnaire/0/0/hash.png", false},
		{"questionnaire dotdot", "/static/questionnaire/../go.mod", true},
		{"questionnaire backslash", `/static/questionnaire/..\go.mod`, true},
		{"other static untouched", "/static/../go.mod", false},
		{"non-static path", "/other/../static/app.js", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			ctx.Request.URL.Path = tt.path

			RejectQuestionnairePathTraversal()(ctx)

			require.Equal(t, tt.blocked, ctx.IsAborted())
			if tt.blocked {
				require.Equal(t, http.StatusNotFound, recorder.Code)
			}
		})
	}
}

// TestEncodedDotDotIsDecodedBeforeMiddleware 证明 %2e%2e 会先被 HTTP 解析器
// 解码成 ..，因此中间件检查 URL.Path 即可覆盖编码形式。
func TestEncodedDotDotIsDecodedBeforeMiddleware(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/static/questionnaire/%2e%2e/go.mod", nil)
	require.Equal(t, "/static/questionnaire/../go.mod", request.URL.Path)
}
