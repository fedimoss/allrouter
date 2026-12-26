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

func TestOaiStreamHandlerClaudeMessageFraming(t *testing.T) {
	const (
		role      = `data: {"id":"chat-1","choices":[{"delta":{"role":"assistant"}}]}`
		text      = `data: {"id":"chat-1","choices":[{"delta":{"content":"ok"}}]}`
		usage     = `"usage":{"prompt_tokens":11,"completion_tokens":2,"total_tokens":13}`
		stop      = `data: {"id":"chat-1","choices":[{"delta":{},"finish_reason":"stop"}],` + usage + `}`
		single    = `data: {"id":"chat-1","choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}],` + usage + `}`
		tool      = `data: {"id":"chat-1","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`
		usageOnly = `data: {"id":"chat-1","choices":[],` + usage + `}`
	)
	for _, tc := range []struct {
		name       string
		frames     []string
		stopReason string
	}{
		{"single frame", []string{single}, "end_turn"},
		{"separate stop", []string{text, stop}, "end_turn"},
		{"tool with trailing usage", []string{tool, usageOnly}, "tool_use"},
		{"trailing usage after message stop", []string{single, usageOnly}, "end_turn"},
		{"role before text", []string{role, text, stop}, "end_turn"},
		{"malformed frame before text", []string{"data: not-json", text, stop}, "end_turn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			stream := true
			info := relaycommon.GenRelayInfoClaude(c, &dto.ClaudeRequest{Model: "gpt-test", Stream: &stream})
			info.ChannelMeta = &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ApiType: constant.APITypeOpenAI, UpstreamModelName: "gpt-test"}
			info.DisablePing = true

			body := strings.Join(tc.frames, "\n\n") + "\n\ndata: [DONE]\n\n"
			_, apiErr := OaiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(body))})
			require.Nil(t, apiErr)

			got := recorder.Body.String()
			var events []string
			for _, line := range strings.Split(got, "\n") {
				if event, ok := strings.CutPrefix(line, "event: "); ok {
					events = append(events, event)
				}
			}
			assert.Equal(t, []string{
				"message_start", "content_block_start", "content_block_delta",
				"content_block_stop", "message_delta", "message_stop",
			}, events)
			_, delta, ok := strings.Cut(got, "event: message_delta\n")
			require.True(t, ok)
			assert.Contains(t, delta, `"stop_reason":"`+tc.stopReason+`"`)
			assert.Contains(t, delta, `"input_tokens":11`)
			assert.Contains(t, delta, `"output_tokens":2`)
		})
	}
}
