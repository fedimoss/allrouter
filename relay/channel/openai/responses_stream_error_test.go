package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newResponsesChatTestContext(t *testing.T, body string, isStream bool) (*gin.Context, *httptest.ResponseRecorder, *http.Response, *relaycommon.RelayInfo) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "responses-test")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta:        &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"},
		IsStream:           isStream,
		RelayFormat:        types.RelayFormatOpenAI,
		ShouldIncludeUsage: true,
		DisablePing:        true,
	}
	return c, recorder, resp, info
}

func setupResponsesChatTest(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
}

func TestValidationErrorFrames(test *testing.T) {
	setupResponsesChatTest(test)
	const raw = `{"message":"messages.0.role: Value error, private","metadata":{"raw":"private"},"type":"invalid_request_error"}`
	const expected = "Invalid value for 'messages[0].role'."
	for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatGemini, types.RelayFormatClaude} {
		ctx, recorder, _, _ := newResponsesChatTestContext(test, "", true)
		upstream := types.WithClaudeError(types.ClaudeError{Message: "messages.0.role: Value error, private"}, 500)
		helper.StreamErrorEvent(ctx, format, upstream)
		require.Contains(test, recorder.Body.String(), expected)
		require.NotContains(test, recorder.Body.String(), "private")
	}
	ctx, recorder, _, info := newResponsesChatTestContext(test, "", true)
	require.NoError(test, sendStreamData(ctx, info, `{"error":`+raw+`}`, false, false))
	require.Contains(test, recorder.Body.String(), expected)
	require.NotContains(test, recorder.Body.String(), "private")
	for _, event := range []string{
		`{"type":"error","message":"messages.0.role: Value error, private","sequence_number":3}`,
		`{"type":"response.failed","response":{"status":"failed","error":` + raw + `},"sequence_number":3}`,
	} {
		recorder.Body.Reset()
		var frame dto.ResponsesStreamResponse
		require.NoError(test, common.UnmarshalJsonStr(event, &frame))
		sendResponsesStreamData(ctx, frame, event)
		require.Contains(test, recorder.Body.String(), "event: "+frame.Type)
		require.Contains(test, recorder.Body.String(), `"sequence_number":3`)
		require.Contains(test, recorder.Body.String(), expected)
		require.NotContains(test, recorder.Body.String(), "private")
	}
	const normal = `{"error":{"message":"Rate limit exceeded","code":"rate_limit_exceeded"}}`
	got, changed := publicValidationFrame(normal)
	require.False(test, changed)
	require.Equal(test, normal, got)
}

func TestOaiResponsesToChatStreamHandlerConvertsSSEOrderAndUsage(t *testing.T) {
	setupResponsesChatTest(t)
	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")
	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 2, usage.PromptTokens)
	assert.Equal(t, 3, usage.CompletionTokens)
	assert.Equal(t, 5, usage.TotalTokens)
	got := recorder.Body.String()
	assert.Contains(t, got, `"content":"hello"`)
	assert.Contains(t, got, `"finish_reason":"stop"`)
	assert.Contains(t, got, `data: [DONE]`)
	assert.False(t, info.StreamStatus.ResponseFailed())
}

func TestOaiResponsesToChatHandlersRejectErrorEvents(t *testing.T) {
	setupResponsesChatTest(t)
	cases := []struct {
		name    string
		event   string
		code    string
		message string
		param   string
	}{
		{"standard", `{"type":"error","code":"server_error","message":"upstream overloaded","param":"model","sequence_number":1}`, "server_error", "upstream overloaded", "model"},
		{"nullable code", `{"type":"error","code":null,"message":"upstream overloaded","sequence_number":1}`, string(types.ErrorCodeBadResponse), "upstream overloaded", ""},
		{"legacy error", `{"type":"response.error"}`, string(types.ErrorCodeBadResponse), "responses stream error: response.error", ""},
		{"failed status", `{"type":"response.done","response":{"status":"failed","error":{"code":"failed","message":"not completed"}}}`, "failed", "not completed", ""},
		{"legacy failed", `{"type":"response.failed"}`, string(types.ErrorCodeBadResponse), "responses stream error: response.failed", ""},
		{"empty standard", `{"type":"error"}`, string(types.ErrorCodeBadResponse), "responses stream error: error", ""},
		{"nested error takes precedence", `{"type":"error","code":"server_error","message":"outer message","response":{"error":{"type":"invalid_request_error","code":"nested_error","message":"nested message"}}}`, "nested_error", "nested message", ""},
		{"nested failed", `{"type":"response.failed","response":{"error":{"type":"server_error","code":"nested_error","message":"nested message"}}}`, "nested_error", "nested message", ""},
	}
	for _, tc := range cases {
		t.Run("stream/"+tc.name, func(t *testing.T) {
			body := "data: " + tc.event + "\n\n"
			c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
			usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
			require.NotNil(t, apiErr, "an upstream error must fail before any output is sent")
			assert.Nil(t, usage)
			assert.Empty(t, recorder.Body.String(), "do not synthesize a successful response after an error")
			clientErr := apiErr.ForClient()
			assert.Equal(t, tc.code, string(clientErr.GetErrorCode()))
			assert.Equal(t, tc.message, clientErr.Error())
			assert.Equal(t, tc.param, clientErr.ToOpenAIError().Param)
			assert.False(t, types.IsSkipRetryError(apiErr), "errors before output may retry")
		})
	}
}

func TestOaiResponsesToChatHandlerRejectsFailedStatus(t *testing.T) {
	setupResponsesChatTest(t)
	body := `{"id":"resp_1","status":"failed","output":[]}`
	c, recorder, resp, info := newResponsesChatTestContext(t, body, false)
	resp.Header.Set("Content-Type", "application/json")
	usage, apiErr := OaiResponsesToChatHandler(c, info, resp)
	require.NotNil(t, apiErr)
	assert.Nil(t, usage)
	assert.Empty(t, recorder.Body.String())
}

func TestOaiResponsesToChatStreamHandlerStopsOnErrorAfterOutput(t *testing.T) {
	setupResponsesChatTest(t)
	const start = "data: " + `{"type":"response.created","response":{"id":"resp_1","model":"gpt-test"}}` + "\n\ndata: " + `{"type":"response.output_text.delta","delta":"hello"}` + "\n\n"
	for _, tc := range []struct {
		name, event string
		format      types.RelayFormat
	}{
		{"standard", `{"type":"error","code":"server_error","message":"upstream overloaded at https://private-upstream.example/v1/responses","sequence_number":3}`, types.RelayFormatOpenAI},
		{"failed with usage", `{"type":"response.failed","response":{"status":"failed","error":{"type":"server_error","code":"server_error","message":"upstream overloaded"},"usage":{"input_tokens":2,"output_tokens":8,"total_tokens":10}}}`, types.RelayFormatOpenAI},
		{"Claude", `{"type":"error","code":"server_error","message":"upstream overloaded"}`, types.RelayFormatClaude},
		{"Gemini", `{"type":"error","code":"server_error","message":"upstream overloaded"}`, types.RelayFormatGemini},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := tc.format
			c, recorder, resp, info := newResponsesChatTestContext(t, start+"data: "+tc.event+"\n\n", true)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://private-upstream.example")
			info.RelayFormat = format
			info.SetEstimatePromptTokens(2)
			usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, 2, usage.PromptTokens)
			assert.Positive(t, usage.CompletionTokens)
			if tc.name == "failed with usage" {
				assert.Equal(t, 8, usage.CompletionTokens)
			}
			got := recorder.Body.String()
			assert.Contains(t, got, "hello")
			assert.NotContains(t, got, "private-upstream.example")
			assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
			assert.True(t, strings.HasSuffix(got, "\n\n"), "the final SSE event must end with a blank line")
			errorEvents := 0
			for frame := range strings.SplitSeq(got, "\n\n") {
				if frame == "" {
					continue
				}
				eventName, data := "", ""
				for line := range strings.SplitSeq(frame, "\n") {
					if value, ok := strings.CutPrefix(line, "event: "); ok {
						eventName = value
					} else if value, ok := strings.CutPrefix(line, "data: "); ok {
						data = value
					} else {
						assert.Failf(t, "invalid SSE line", "%q", line)
					}
				}
				require.NotEmpty(t, data, "every event must have an SSE data field")
				var event struct {
					Type  string             `json:"type"`
					Error *types.OpenAIError `json:"error"`
				}
				require.NoError(t, common.UnmarshalJsonStr(data, &event))
				if event.Error != nil {
					if format == types.RelayFormatClaude {
						assert.Equal(t, "error", eventName)
						assert.Equal(t, "error", event.Type)
					} else if format == types.RelayFormatGemini {
						assert.Equal(t, float64(http.StatusInternalServerError), event.Error.Code)
					} else {
						assert.Equal(t, "server_error", event.Error.Code)
					}
					assert.Contains(t, event.Error.Message, "upstream overloaded")
					errorEvents++
				}
			}
			assert.Equal(t, 1, errorEvents)
			assert.Equal(t, "failed", info.StreamStatus.ResponseOutcome())
			for _, marker := range []string{`"finish_reason":"stop"`, `"stop_reason":"end_turn"`, `"finishReason":"STOP"`, `message_stop`, `data: [DONE]`} {
				assert.NotContains(t, got, marker)
			}
		})
	}
}

func TestOaiResponsesToChatStreamHandlerRejectsRetryAfterStart(t *testing.T) {
	setupResponsesChatTest(t)
	for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude} {
		for _, started := range []bool{false, true} {
			for _, code := range []string{"server_error", "channel:no_available_key"} {
				name := string(format) + "/heartbeat"
				body := ""
				if started {
					name = string(format) + "/role only"
					body = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-test\"}}\n\n"
				}
				t.Run(name+"/"+code, func(t *testing.T) {
					body += "data: {\"type\":\"error\",\"code\":\"" + code + "\",\"message\":\"upstream overloaded\"}\n\n"
					c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
					info.RelayFormat = format
					info.SetEstimatePromptTokens(100)
					if !started {
						helper.SetEventStreamHeaders(c)
						require.NoError(t, helper.PingData(c))
					}
					usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
					require.NotNil(t, apiErr, "no generated content must remain a failed request so billing can refund")
					assert.Nil(t, usage, "a role-only event must not produce billable usage")
					assert.NotEmpty(t, recorder.Body.String())
					assert.Equal(t, started, types.IsSkipRetryError(apiErr), "only business output prevents retry")
				})
			}
		}
	}
}
