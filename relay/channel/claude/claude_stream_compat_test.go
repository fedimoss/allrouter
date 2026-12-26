package claude

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeToChatThinkingBlocks(t *testing.T) {
	var in dto.ClaudeResponse
	require.NoError(t, common.UnmarshalJsonStr(`{"type":"message","id":"msg_1","stop_reason":"tool_use","content":[
		{"type":"thinking","thinking":"first "},{"type":"text","text":"answer"},
		{"type":"redacted_thinking","data":"hidden"},{"type":"thinking","thinking":"second"},
		{"type":"tool_use","id":"t","name":"read","input":{}}]}`, &in))
	out := ResponseClaude2OpenAI(&in)
	require.Len(t, out.Choices, 1)
	msg := out.Choices[0].Message
	assert.Equal(t, "first second", msg.GetReasoningContent())
	assert.Equal(t, "answer", msg.StringContent())
	assert.Len(t, msg.ParseToolCalls(), 1)
}

func TestClaudeToChatStreamFinishesOnlyOnConfirmedStop(t *testing.T) {
	const (
		start      = `{"type":"message_start","message":{"id":"msg_1","model":"claude","usage":{"input_tokens":11}}}`
		text       = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"answer"}}`
		think      = `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"first "}}`
		delta      = `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"second"}}`
		sig        = `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`
		call       = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}`
		closeBlock = `{"type":"content_block_stop","index":0}`
		partial    = `{"type":"message_delta","delta":{},"usage":{"output_tokens":9}}`
		limit      = `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`
		stop       = `{"type":"message_stop"}`
	)
	for _, tc := range []struct {
		name              string
		events            []string
		finish, reasoning string
	}{
		{"text", []string{text, closeBlock, stop, stop}, "stop", ""},
		{"tool", []string{call, closeBlock, stop}, "tool_calls", ""},
		{"explicit stop wins", []string{call, closeBlock, limit, stop}, "length", ""},
		{"metadata only deltas", []string{think, delta, sig, closeBlock, partial, stop}, "stop", "first second"},
		{"bare EOF", []string{text, closeBlock}, "", ""},
		{"unclosed tool", []string{call, stop}, "", ""},
		{"empty", []string{stop}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}, StreamStatus: relaycommon.NewStreamStatus()}
			state := NewStream(c, info)
			require.Nil(t, state.HandleData(c, info, start))
			for _, ev := range tc.events {
				require.Nil(t, state.HandleData(c, info, ev))
			}
			usage, apiErr := state.Finish(c, info, nil)
			require.Nil(t, apiErr)
			var finishes []string
			var reasoning strings.Builder
			for _, line := range strings.Split(w.Body.String(), "\n") {
				data, ok := strings.CutPrefix(line, "data: ")
				if !ok || data == "[DONE]" {
					continue
				}
				var chunk dto.ChatCompletionsStreamResponse
				require.NoError(t, common.UnmarshalJsonStr(data, &chunk))
				assert.Equal(t, "msg_1", chunk.Id)
				for _, choice := range chunk.Choices {
					d := choice.Delta
					reasoning.WriteString(d.GetReasoningContent())
					if choice.FinishReason != nil {
						finishes = append(finishes, *choice.FinishReason)
					} else {
						assert.True(t, d.Role != "" || d.GetContentString() != "" || d.GetReasoningContent() != "" || len(d.ToolCalls) > 0, "empty delta: %s", data)
					}
				}
			}
			assert.Equal(t, tc.reasoning, reasoning.String())
			if tc.finish == "" {
				assert.Empty(t, finishes)
			} else {
				assert.Equal(t, []string{tc.finish}, finishes)
			}
			if tc.reasoning != "" {
				require.NotNil(t, usage)
				assert.Equal(t, 9, usage.CompletionTokens)
			}
		})
	}
}

func TestClaudeChatRejectsLateBlocksBeforeAccounting(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}, StreamStatus: relaycommon.NewStreamStatus()}
	state := NewStream(c, info)
	require.Nil(t, state.HandleData(c, info, `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`))
	err := state.HandleData(c, info, `{"type":"content_block_start","content_block":{"type":"tool_use","id":"late","name":"read","input":{}}}`)
	require.NotNil(t, err)
	assert.Zero(t, state.ToolUseCount)
}

func TestClaudeToGeminiStreamViaChat(t *testing.T) {
	for _, tc := range []struct {
		name      string
		explicit  bool
		final     int
		readError bool
	}{
		{"tool completed by message_stop", false, 9, false},
		{"reader failed after message_stop", false, 9, true},
		{"unchanged usage after explicit stop", true, 9, false},
		{"updated usage after explicit stop", true, 12, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/test:streamGenerateContent", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatGemini, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}, StreamStatus: relaycommon.NewStreamStatus()}
			state := NewStream(c, info)
			for _, event := range []string{
				`{"type":"message_start","message":{"id":"msg_1","model":"claude","usage":{"input_tokens":11}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"id\":7}"}}`,
				`{"type":"content_block_stop","index":0}`,
			} {
				require.Nil(t, state.HandleData(c, info, event))
			}
			if tc.explicit {
				require.Nil(t, state.HandleData(c, info, `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":11,"output_tokens":9}}`))
			}
			require.Nil(t, state.HandleData(c, info, fmt.Sprintf(`{"type":"message_delta","delta":{},"usage":{"output_tokens":%d}}`, tc.final)))
			require.Nil(t, state.HandleData(c, info, `{"type":"message_stop"}`))
			if !tc.explicit {
				assert.NotContains(t, w.Body.String(), `"functionCall"`)
			}
			if tc.readError {
				_, err := state.Finish(c, info, types.NewError(io.ErrUnexpectedEOF, types.ErrorCodeBadResponse))
				require.NotNil(t, err)
				assert.NotContains(t, w.Body.String(), `"functionCall"`)
				assert.NotContains(t, w.Body.String(), `"finishReason":"STOP"`)
				return
			}
			_, err := state.Finish(c, info, nil)
			require.Nil(t, err)
			got := w.Body.String()
			assert.Equal(t, 1, strings.Count(got, `"functionCall":`), got)
			assert.Contains(t, got, `"name":"read"`)
			assert.Contains(t, got, `"id":7`)
			assert.Equal(t, 1, strings.Count(got, `"finishReason":"STOP"`), got)
			assert.Equal(t, 1, strings.Count(got, fmt.Sprintf(`"candidatesTokenCount":%d`, tc.final)), got)
			assert.Contains(t, got, `"promptTokenCount":11`)
		})
	}
}
