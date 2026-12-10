package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestQuestionnaireFileHeaders 验证问卷目录响应头：图片内联、文档强制下载、
// 目录和其他静态路径不受影响。
func TestQuestionnaireFileHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		path       string
		attachment bool
		nosniff    bool
	}{
		{"image stays inline", "/static/questionnaire/0/0/hash.png", false, true},
		{"text forces download", "/static/questionnaire/0/0/hash.txt", true, true},
		{"pdf forces download", "/static/questionnaire/0/0/hash.pdf", true, true},
		{"directory has no disposition", "/static/questionnaire/0/0/", false, true},
		{"other static untouched", "/static/assets/index.js", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			ctx.Request.URL.Path = tt.path

			QuestionnaireFileHeaders()(ctx)

			require.Equal(t, tt.nosniff, recorder.Header().Get("X-Content-Type-Options") == "nosniff")
			require.Equal(t, tt.attachment, recorder.Header().Get("Content-Disposition") == "attachment")
		})
	}
}
