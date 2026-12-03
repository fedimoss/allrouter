package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/gin-gonic/gin"
)

// 问卷上传限流参数（仅用于 /api/user/questionnaire/screenshot 与 /attachment）。
// 独立于通用 UploadRateLimit，避免影响其他上传功能。
var (
	// 分钟桶：5 次 / 60 秒。
	questionnaireUploadRateLimitNum            = 5
	questionnaireUploadRateLimitDuration int64 = 60
	// 小时桶：20 次 / 3600 秒。
	questionnaireUploadHourlyRateLimitNum            = 20
	questionnaireUploadHourlyRateLimitDuration int64 = 3600
)

// 问卷提交限流参数（仅用于 POST /api/user/questionnaire）。
// 独立于上传桶和其他全局限流，避免影响其他接口。
var (
	// 分钟桶：5 次 / 60 秒。
	questionnaireSubmitRateLimitNum            = 5
	questionnaireSubmitRateLimitDuration int64 = 60
	// 小时桶：20 次 / 3600 秒。
	questionnaireSubmitHourlyRateLimitNum            = 20
	questionnaireSubmitHourlyRateLimitDuration int64 = 3600
)

// QuestionnaireUploadRateLimit 问卷附件上传专用限流。
// 分钟桶通过后才消耗小时桶配额，避免被分钟桶拦下的请求提前耗尽小时额度。
func QuestionnaireUploadRateLimit() func(c *gin.Context) {
	// 分钟桶使用 QUP 标记，小时桶使用 QUPH 标记，两者互不干扰。
	minuteLimiter := rateLimitFactory(questionnaireUploadRateLimitNum, questionnaireUploadRateLimitDuration, "QUP")
	hourLimiter := rateLimitFactory(questionnaireUploadHourlyRateLimitNum, questionnaireUploadHourlyRateLimitDuration, "QUPH")
	return func(c *gin.Context) {
		// 先检查分钟桶。
		minuteLimiter(c)
		// 分钟桶未拦截时才消耗小时桶配额。
		if !c.IsAborted() {
			hourLimiter(c)
		}
		// 任一桶触发 429 时，统一返回 JSON 提示。
		if c.IsAborted() && c.Writer.Status() == http.StatusTooManyRequests {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"success": false,
				"message": i18n.T(c, i18n.MsgUploadRateLimitReached),
			})
		}
	}
}

// QuestionnaireSubmitRateLimit 问卷提交专用限流（仅用于 POST /api/user/questionnaire）。
// 分钟桶通过后才消耗小时桶配额，避免被分钟桶拦下的请求提前耗尽小时额度。
func QuestionnaireSubmitRateLimit() func(c *gin.Context) {
	// 分钟桶使用 QS 标记，小时桶使用 QSH 标记，两者互不干扰。
	minuteLimiter := rateLimitFactory(questionnaireSubmitRateLimitNum, questionnaireSubmitRateLimitDuration, "QS")
	hourLimiter := rateLimitFactory(questionnaireSubmitHourlyRateLimitNum, questionnaireSubmitHourlyRateLimitDuration, "QSH")
	return func(c *gin.Context) {
		// 先检查分钟桶。
		minuteLimiter(c)
		// 分钟桶未拦截时才消耗小时桶配额。
		if !c.IsAborted() {
			hourLimiter(c)
		}
		// 任一桶触发 429 时，统一返回 JSON 提示。
		if c.IsAborted() && c.Writer.Status() == http.StatusTooManyRequests {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"success": false,
				"message": i18n.T(c, i18n.MsgQuestionnaireSubmitRateLimitReached),
			})
		}
	}
}
