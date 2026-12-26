package claude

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
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newClaudeResponsesTestInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    true,
		DisablePing: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeAnthropic,
			ApiType:           constant.APITypeAnthropic,
			UpstreamModelName: "claude-sonnet-4-5",
		},
	}
}

func TestClaudeAdaptorConvertOpenAIResponsesRequest(t *testing.T) {
	raw := `{
		"model": "claude-sonnet-4-5",
		"instructions": "You are Codex",
		"input": [
			{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "Hi"}]}
		],
		"tools": [
			{"type": "function", "name": "shell", "description": "run", "parameters": {"type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}},
			{"type": "custom", "name": "apply_patch", "description": "patch", "format": {"type": "grammar", "syntax": "lark", "definition": "start: /.*/"}}
		],
		"reasoning": {"effort": "medium"},
		"stream": true,
		"store": false
	}`
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(raw, &request))

	info := newClaudeResponsesTestInfo()
	info.OriginModelName = "claude-sonnet-4-5"
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(ctx, info, request)
	require.NoError(t, err)
	body, err := common.Marshal(converted)
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, common.Unmarshal(body, &payload))
	require.Equal(t, "claude-sonnet-4-5", payload["model"])
	require.NotNil(t, payload["max_tokens"])
	require.Equal(t, true, payload["stream"])
	require.NotEmpty(t, payload["system"])
	messages, ok := payload["messages"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, messages)
	first, ok := messages[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "user", first["role"])
	tools, ok := payload["tools"].([]any)
	require.True(t, ok)
	require.Len(t, tools, 2)
}

func TestClaudeHandlerResponsesNonStream(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	info := newClaudeResponsesTestInfo()
	info.IsStream = false
	info.OriginModelName = "claude-sonnet-4-5"

	body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`
	upstream := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
	usage, relayErr := ClaudeHandler(ctx, upstream, info)
	require.Nil(t, relayErr)
	require.NotNil(t, usage)
	require.Equal(t, 10, usage.PromptTokens)
	require.Equal(t, 5, usage.CompletionTokens)

	var response struct {
		Object string `json:"object"`
		Status string `json:"status"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "response", response.Object)
	require.Equal(t, "completed", response.Status)
	require.NotEmpty(t, response.Output)
}

func TestClaudeResponsesStreamHandler(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	info := newClaudeResponsesTestInfo()
	info.OriginModelName = "claude-sonnet-4-5"

	events := []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":10,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	}
	var body strings.Builder
	for _, event := range events {
		body.WriteString("event: ")
		var parsed struct {
			Type string `json:"type"`
		}
		require.NoError(t, common.UnmarshalJsonStr(event, &parsed))
		body.WriteString(parsed.Type)
		body.WriteString("\ndata: ")
		body.WriteString(event)
		body.WriteString("\n\n")
	}

	upstream := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body.String()))}
	usage, relayErr := ClaudeResponsesStreamHandler(ctx, upstream, info)
	require.Nil(t, relayErr)
	require.NotNil(t, usage)
	require.Equal(t, 10, usage.PromptTokens)
	require.Equal(t, 5, usage.CompletionTokens)

	output := recorder.Body.String()
	require.Contains(t, output, "event: response.created")
	require.Contains(t, output, "event: response.output_text.delta")
	require.Contains(t, output, `"delta":"Hello"`)
	require.Contains(t, output, "event: response.completed")
	var completed struct {
		Response struct {
			Status string     `json:"status"`
			Usage  *dto.Usage `json:"usage"`
		} `json:"response"`
	}
	for _, line := range strings.Split(output, "\n") {
		payload, ok := strings.CutPrefix(line, "data: ")
		if !ok || !strings.Contains(payload, `"response.completed"`) {
			continue
		}
		require.NoError(t, common.UnmarshalJsonStr(payload, &completed))
	}
	require.Equal(t, "completed", completed.Response.Status)
	require.NotNil(t, completed.Response.Usage)
	require.Equal(t, 15, completed.Response.Usage.TotalTokens)
}
