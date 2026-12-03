package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖问卷字段校验：合法载荷、必填/空值/类型/枚举/长度/附件 URL、
// 条件勾选，以及提交 handler 在落库前的拒绝路径。

// feedbackSurveyData 构造一份最小可用的用户反馈问卷数据。
func feedbackSurveyData() map[string]interface{} {
	return map[string]interface{}{
		"name":        "张三",
		"contact":     "13800138000",
		"issueType":   "1",
		"urgency":     "normal",
		"description": "无法正常调用模型",
		"consent":     true,
	}
}

func cooperationSurveyData() map[string]interface{} {
	return map[string]interface{}{
		"company":         "示例科技",
		"contact":         "李四",
		"email":           "li@example.com",
		"cooperationType": "企业 API",
		"requirement":     "需要接入企业 API",
		"consent":         true,
	}
}

func setSurveyField(data map[string]interface{}, field string, value interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(data)+1)
	for key, item := range data {
		out[key] = item
	}
	out[field] = value
	return out
}

func withoutSurveyField(data map[string]interface{}, field string) map[string]interface{} {
	out := make(map[string]interface{}, len(data))
	for key, item := range data {
		if key != field {
			out[key] = item
		}
	}
	return out
}

func validSurveyScreenshotURL() string {
	return "/static/questionnaire/0/0/" + strings.Repeat("a", 64) + ".png"
}

func validSurveyFileURL() string {
	return "/static/questionnaire/0/0/" + strings.Repeat("b", 64) + ".pdf"
}

func TestValidateAndSanitizeSurveyDataAcceptsMinimalPayloads(t *testing.T) {
	feedback, err := validateAndSanitizeSurveyData(model.SurveyTypeFeedback, feedbackSurveyData())
	require.NoError(t, err)
	require.Equal(t, "张三", feedback["name"])

	cooperation, err := validateAndSanitizeSurveyData(model.SurveyTypeCooperation, cooperationSurveyData())
	require.NoError(t, err)
	require.Equal(t, "示例科技", cooperation["company"])
}

func TestValidateAndSanitizeSurveyDataRejectsDirtyPayload(t *testing.T) {
	_, err := validateAndSanitizeSurveyData(model.SurveyTypeFeedback, map[string]interface{}{"msg": "a"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "请填写姓名")
}

func TestValidateAndSanitizeSurveyDataStripsUnknownFields(t *testing.T) {
	data := setSurveyField(feedbackSurveyData(), "msg", "a")
	sanitized, err := validateAndSanitizeSurveyData(model.SurveyTypeFeedback, data)
	require.NoError(t, err)
	_, exists := sanitized["msg"]
	require.False(t, exists, "未知字段不应入库")
}

func TestValidateFeedbackSurveyData(t *testing.T) {
	validScreenshot := validSurveyScreenshotURL()
	tests := []struct {
		name    string
		data    map[string]interface{}
		wantErr string
	}{
		{"minimal", feedbackSurveyData(), ""},
		{"missing name", withoutSurveyField(feedbackSurveyData(), "name"), "请填写姓名"},
		{"blank name", setSurveyField(feedbackSurveyData(), "name", "   "), "请填写姓名"},
		{"name at limit", setSurveyField(feedbackSurveyData(), "name", strings.Repeat("名", maxFeedbackNameRunes)), ""},
		{"name over limit", setSurveyField(feedbackSurveyData(), "name", strings.Repeat("名", maxFeedbackNameRunes+1)), "姓名不能超过 50 个字符"},
		{"missing contact", withoutSurveyField(feedbackSurveyData(), "contact"), "请填写联系方式"},
		{"invalid contact", setSurveyField(feedbackSurveyData(), "contact", "not-a-contact"), "联系方式格式不正确"},
		{"email contact", setSurveyField(feedbackSurveyData(), "contact", "user@example.com"), ""},
		{"phone contact", setSurveyField(feedbackSurveyData(), "contact", "+86 13800138000"), ""},
		{"missing issueType", withoutSurveyField(feedbackSurveyData(), "issueType"), "请选择问题类型"},
		{"invalid issueType", setSurveyField(feedbackSurveyData(), "issueType", "0"), "问题类型无效"},
		{"numeric issueType", setSurveyField(feedbackSurveyData(), "issueType", 1), "问题类型无效"},
		{"invalid urgency", setSurveyField(feedbackSurveyData(), "urgency", "Normal"), "紧急程度无效"},
		{"missing description", withoutSurveyField(feedbackSurveyData(), "description"), "请填写问题描述"},
		{"description at limit", setSurveyField(feedbackSurveyData(), "description", strings.Repeat("字", maxFeedbackDescriptionRunes)), ""},
		{"description over limit", setSurveyField(feedbackSurveyData(), "description", strings.Repeat("字", maxFeedbackDescriptionRunes+1)), "问题描述不能超过 500 个字符"},
		{"screenshots ok", setSurveyField(feedbackSurveyData(), "screenshots", []interface{}{validScreenshot}), ""},
		{"too many screenshots", setSurveyField(feedbackSurveyData(), "screenshots", []interface{}{validScreenshot, validScreenshot, validScreenshot, validScreenshot}), "附件数量不能超过 3 个"},
		{"external screenshot", setSurveyField(feedbackSurveyData(), "screenshots", []interface{}{"https://evil.example/x.png"}), "问题截图第 1 项格式不正确"},
		{"document as screenshot", setSurveyField(feedbackSurveyData(), "screenshots", []interface{}{strings.Replace(validScreenshot, ".png", ".pdf", 1)}), "问题截图第 1 项格式不正确"},
		{"other over limit", setSurveyField(feedbackSurveyData(), "other", strings.Repeat("字", maxFeedbackOtherRunes+1)), "其他不能超过 200 个字符"},
		{"consent bool", setSurveyField(feedbackSurveyData(), "consent", true), ""},
		{"missing consent", withoutSurveyField(feedbackSurveyData(), "consent"), "请确认同意后继续"},
		{"false consent", setSurveyField(feedbackSurveyData(), "consent", false), "请确认同意后继续"},
		{"consent string rejected", setSurveyField(feedbackSurveyData(), "consent", "consent"), "同意格式不正确"},
		{"consent false string rejected", setSurveyField(feedbackSurveyData(), "consent", "false"), "同意格式不正确"},
		{"consent wrong type", setSurveyField(feedbackSurveyData(), "consent", 123), "同意格式不正确"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateAndSanitizeSurveyData(model.SurveyTypeFeedback, tt.data)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestValidateCooperationSurveyData(t *testing.T) {
	validFile := map[string]interface{}{
		"url":  validSurveyFileURL(),
		"name": "方案.pdf",
		"size": float64(1024),
	}
	tests := []struct {
		name    string
		data    map[string]interface{}
		wantErr string
	}{
		{"minimal", cooperationSurveyData(), ""},
		{"missing company", withoutSurveyField(cooperationSurveyData(), "company"), "请填写公司或机构名称"},
		{"missing contact", withoutSurveyField(cooperationSurveyData(), "contact"), "请填写联系人"},
		{"missing email", withoutSurveyField(cooperationSurveyData(), "email"), "请填写邮箱"},
		{"invalid email", setSurveyField(cooperationSurveyData(), "email", "not-an-email"), "邮箱格式不正确"},
		{"valid phone", setSurveyField(cooperationSurveyData(), "phone", "13800138000"), ""},
		{"invalid phone", setSurveyField(cooperationSurveyData(), "phone", "abc"), "电话格式不正确"},
		{"missing cooperationType", withoutSurveyField(cooperationSurveyData(), "cooperationType"), "请选择合作方向"},
		{"invalid cooperationType", setSurveyField(cooperationSurveyData(), "cooperationType", "其他"), "合作方向无效"},
		{"invalid timeline", setSurveyField(cooperationSurveyData(), "timeline", "later"), "期望时间无效"},
		{"invalid testPackage", setSurveyField(cooperationSurveyData(), "testPackage", "pureCard"), "测试包无效"},
		{"standard without ack", setSurveyField(cooperationSurveyData(), "testPackage", "standard"), "请确认测试安排后继续"},
		{"standard with ack", setSurveyField(setSurveyField(cooperationSurveyData(), "testPackage", "standard"), "testAck", true), ""},
		{"gray with false ack", setSurveyField(setSurveyField(cooperationSurveyData(), "testPackage", "gray"), "testAck", false), "请确认测试安排后继续"},
		{"consult without ack", setSurveyField(cooperationSurveyData(), "testPackage", "consult"), ""},
		{"invalid windowPreference", setSurveyField(cooperationSurveyData(), "windowPreference", "any"), "期望窗口无效"},
		{"invalid windowDate", setSurveyField(cooperationSurveyData(), "windowDate", "2026-02-30"), "期望日期格式不正确"},
		{"valid windowDate", setSurveyField(cooperationSurveyData(), "windowDate", "2026-12-02"), ""},
		{"missing requirement", withoutSurveyField(cooperationSurveyData(), "requirement"), "请填写业务场景与需求"},
		{"requirement at limit", setSurveyField(cooperationSurveyData(), "requirement", strings.Repeat("字", maxCoopRequirementRunes)), ""},
		{"requirement over limit", setSurveyField(cooperationSurveyData(), "requirement", strings.Repeat("字", maxCoopRequirementRunes+1)), "业务场景与需求不能超过 500 个字符"},
		{"remark at limit", setSurveyField(cooperationSurveyData(), "remark", strings.Repeat("字", maxCoopRemarkRunes)), ""},
		{"remark over limit", setSurveyField(cooperationSurveyData(), "remark", strings.Repeat("字", maxCoopRemarkRunes+1)), "其他补充不能超过 200 个字符"},
		{"files ok", setSurveyField(cooperationSurveyData(), "files", []interface{}{validFile}), ""},
		{"too many files", setSurveyField(cooperationSurveyData(), "files", []interface{}{validFile, validFile, validFile, validFile}), "附件数量不能超过 3 个"},
		{"external file url", setSurveyField(cooperationSurveyData(), "files", []interface{}{map[string]interface{}{"url": "https://evil.example/a.pdf", "name": "a.pdf", "size": float64(1)}}), "上传资料第 1 项地址无效"},
		{"file without name", setSurveyField(cooperationSurveyData(), "files", []interface{}{map[string]interface{}{"url": validSurveyFileURL(), "size": float64(1)}}), "上传资料第 1 项名称不能为空"},
		{"file zero size", setSurveyField(cooperationSurveyData(), "files", []interface{}{map[string]interface{}{"url": validSurveyFileURL(), "name": "a.pdf", "size": float64(0)}}), "上传资料第 1 项大小不正确"},
		{"file oversize", setSurveyField(cooperationSurveyData(), "files", []interface{}{map[string]interface{}{"url": validSurveyFileURL(), "name": "a.pdf", "size": float64(maxAttachmentSizeBytes + 1)}}), "上传资料第 1 项大小不正确"},
		{"missing consent", withoutSurveyField(cooperationSurveyData(), "consent"), "请确认同意后继续"},
		{"false consent", setSurveyField(cooperationSurveyData(), "consent", false), "请确认同意后继续"},
		{"consent string rejected", setSurveyField(cooperationSurveyData(), "consent", "consent"), "同意格式不正确"},
		{"consent false string rejected", setSurveyField(cooperationSurveyData(), "consent", "false"), "同意格式不正确"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateAndSanitizeSurveyData(model.SurveyTypeCooperation, tt.data)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// TestValidateSurveyDataCountsUnicodeCodePoints 验证中文/emoji 都按 1 个字符计数，
// 与前端 Array.from(value).length 口径一致。
func TestValidateSurveyDataCountsUnicodeCodePoints(t *testing.T) {
	atLimit := setSurveyField(feedbackSurveyData(), "description", strings.Repeat("😀", maxFeedbackDescriptionRunes))
	_, err := validateAndSanitizeSurveyData(model.SurveyTypeFeedback, atLimit)
	require.NoError(t, err)

	overLimit := setSurveyField(feedbackSurveyData(), "description", strings.Repeat("😀", maxFeedbackDescriptionRunes+1))
	_, err = validateAndSanitizeSurveyData(model.SurveyTypeFeedback, overLimit)
	require.Error(t, err)
	require.Contains(t, err.Error(), "问题描述不能超过 500 个字符")
}

func questionnaireSubmitCtx(t *testing.T, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/questionnaire", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	return ctx, recorder
}

func decodeQuestionnaireSubmitError(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.False(t, response.Success)
	require.NotEmpty(t, response.Message)
	return response.Message
}

// TestSubmitUserQuestionnaireRejectsInvalidSurveyData 确认字段校验在 provider 解析/落库之前生效，
// 因此无需初始化 DB。
func TestSubmitUserQuestionnaireRejectsInvalidSurveyData(t *testing.T) {
	gin.SetMode(gin.TestMode)

	feedbackBody := func(data map[string]interface{}) string {
		bytes, err := json.Marshal(map[string]interface{}{"survey_data": data})
		require.NoError(t, err)
		return string(bytes)
	}
	cooperationBody := func(data map[string]interface{}) string {
		bytes, err := json.Marshal(map[string]interface{}{
			"survey_type": model.SurveyTypeCooperation,
			"survey_data": data,
		})
		require.NoError(t, err)
		return string(bytes)
	}

	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name:    "dirty payload",
			body:    `{"survey_data":{"msg":"a"}}`,
			wantErr: "请填写姓名",
		},
		{
			name:    "feedback description over limit",
			body:    feedbackBody(setSurveyField(feedbackSurveyData(), "description", strings.Repeat("字", maxFeedbackDescriptionRunes+1))),
			wantErr: "问题描述不能超过 500 个字符",
		},
		{
			name:    "cooperation requirement over limit",
			body:    cooperationBody(setSurveyField(cooperationSurveyData(), "requirement", strings.Repeat("字", maxCoopRequirementRunes+1))),
			wantErr: "业务场景与需求不能超过 500 个字符",
		},
		{
			name:    "cooperation remark over limit",
			body:    cooperationBody(setSurveyField(cooperationSurveyData(), "remark", strings.Repeat("字", maxCoopRemarkRunes+1))),
			wantErr: "其他补充不能超过 200 个字符",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, recorder := questionnaireSubmitCtx(t, tt.body)
			SubmitUserQuestionnaire(ctx)
			require.Contains(t, decodeQuestionnaireSubmitError(t, recorder), tt.wantErr)
		})
	}
}
