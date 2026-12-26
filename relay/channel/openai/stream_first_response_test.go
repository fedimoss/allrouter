package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newChatToClaudeTestContext(t *testing.T, body string) (*gin.Context, *httptest.ResponseRecorder, *http.Response, *relaycommon.RelayInfo) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	stream := true
	info := relaycommon.GenRelayInfoClaude(c, &dto.ClaudeRequest{Model: "gpt-test", Stream: &stream})
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelType:       constant.ChannelTypeOpenAI,
		ApiType:           constant.APITypeOpenAI,
		UpstreamModelName: "gpt-test",
	}
	info.DisablePing = true
	info.SetEstimatePromptTokens(11)
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
	return c, recorder, resp, info
}

func requireOrderedSubstrings(t *testing.T, value string, substrings ...string) {
	t.Helper()
	remaining := value
	for _, substring := range substrings {
		index := strings.Index(remaining, substring)
		require.GreaterOrEqualf(t, index, 0, "expected %q in remaining output: %s", substring, remaining)
		remaining = remaining[index+len(substring):]
	}
}

func TestOaiStreamHandlerClaudeFinalizesOnlyCleanOutput(t *testing.T) {
	const (
		role  = `data: {"id":"c","choices":[{"delta":{"role":"assistant"}}]}` + "\n\n"
		text  = `data: {"id":"c","choices":[{"delta":{"content":"hello"}}]}` + "\n\n"
		tool  = `data: {"id":"c","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"read","arguments":"{}"}}]}}]}` + "\n\n"
		usage = `data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":2}}` + "\n\n"
		done  = "data: [DONE]\n\n"
	)
	for _, tc := range []struct {
		name, body, stopReason string
		wantError              bool
	}{
		{"single text chunk", text + done, "end_turn", false},
		{"text after role", role + text + done, "end_turn", false},
		{"tool without finish reason", tool + done, "tool_use", false},
		{"empty", done, "", false},
		{"role only", role + done, "", false},
		{"role followed by usage", role + usage + done, "", false},
		{"empty object", "data: {}\n\n" + done, "", false},
		{"bare EOF", text, "", false},
		{"usage before EOF", text + usage, "", false},
		{"usage before done", text + usage + done, "end_turn", false},
		{"explicit stop before EOF", text + `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n", "end_turn", false},
		{"empty trailer before EOF", text + "data: {}\n\n", "", false},
		{"empty trailer before done", text + "data: {}\n\n" + done, "end_turn", false},
		{"bad frame", text + "data: not-json\n\n" + done, "", false},
		{"usage after bad frame", text + "data: not-json\n\n" + usage + done, "", false},
		{"incomplete tool", strings.Replace(tool, `"arguments":"{}"`, `"arguments":"{"`, 1) + done, "", true},
		{"upstream error", text + `data: {"error":{"message":"upstream failed","type":"server_error"}}` + "\n\n" + done, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, recorder, resp, info := newChatToClaudeTestContext(t, tc.body)
			_, apiErr := OaiStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			got := recorder.Body.String()
			assert.Equal(t, tc.wantError, strings.Contains(got, "event: error\n"))
			if tc.stopReason == "" {
				if strings.HasPrefix(tc.body, role) {
					assert.NotContains(t, got, "event: message_start\n")
				}
				assert.NotContains(t, got, "event: message_stop\n")
				assert.NotContains(t, got, "event: message_delta\n")
				if tc.wantError {
					assert.True(t, info.StreamStatus.ResponseFailed())
				}
				return
			}
			assert.Equal(t, 1, strings.Count(got, "event: message_start\n"))
			assert.Equal(t, 1, strings.Count(got, "event: content_block_stop\n"))
			assert.Equal(t, 1, strings.Count(got, "event: message_delta\n"))
			assert.Equal(t, 1, strings.Count(got, "event: message_stop\n"))
			requireOrderedSubstrings(t, got, "event: content_block_start\n", "event: content_block_delta\n", "event: content_block_stop\n", "event: message_delta\n", `"stop_reason":"`+tc.stopReason+`"`, "event: message_stop\n")
		})
	}
}

func TestOaiStreamHandlerClaudeUsageBetweenDeltas(t *testing.T) {
	body := strings.Join([]string{
		`data: {"id":"chat-1","model":"deepseek","choices":[{"delta":{"role":"assistant"}}],"usage":{"prompt_tokens":10}}`,
		`data: {"choices":[{"delta":{"content":"first"}}]}`,
		`data: {"choices":[],"usage":{"completion_tokens":2}}`,
		`data: {"choices":[{"delta":{"content":"second"},"finish_reason":"stop"}]}`,
		`data: {"choices":[],"usage":{"prompt_tokens":12,"prompt_cache_hit_tokens":5,"completion_tokens":4}}`,
		"data: [DONE]", "",
	}, "\n\n")
	c, recorder, resp, info := newChatToClaudeTestContext(t, body)
	info.ChannelType = constant.ChannelTypeDeepSeek
	usage, apiErr := OaiStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 12, usage.PromptTokens)
	assert.Equal(t, 4, usage.CompletionTokens)
	got := recorder.Body.String()
	assert.Equal(t, 1, strings.Count(got, "event: message_start\n"))
	assert.Equal(t, 1, strings.Count(got, "event: message_stop\n"))
	requireOrderedSubstrings(t, got, "event: message_start\n", `"text":"first"`, `"text":"second"`, "event: message_delta\n", "event: message_stop\n")
	start, tail, found := strings.Cut(got, "event: message_delta\n")
	require.True(t, found)
	assert.Contains(t, start, `"id":"chat-1"`)
	assert.Contains(t, start, `"model":"deepseek"`)
	assert.Contains(t, start, `"input_tokens":10`)
	assert.Contains(t, tail, `"input_tokens":7`)
	assert.Contains(t, tail, `"cache_read_input_tokens":5`)
	assert.Contains(t, tail, `"output_tokens":4`)
}
