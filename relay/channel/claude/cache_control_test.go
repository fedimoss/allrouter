package claude

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

const defaultCacheControlExpected = `{"type":"ephemeral","ttl":"5m"}`

func decodeClaudeRequestForCacheTest(t *testing.T, body string) *dto.ClaudeRequest {
	t.Helper()
	var req dto.ClaudeRequest
	require.NoError(t, common.UnmarshalJsonStr(body, &req))
	return &req
}

func marshalClaudeRequestForCacheTest(t *testing.T, req *dto.ClaudeRequest) map[string]any {
	t.Helper()
	data, err := common.Marshal(req)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, common.Unmarshal(data, &payload))
	return payload
}

func TestEnsureDefaultPromptCacheControl_ClientDeclaredUnchanged(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "top level cache_control",
			body: `{"model":"m","cache_control":{"type":"ephemeral"},"messages":[{"role":"user","content":"hello"}]}`,
		},
		{
			name: "system block cache_control",
			body: `{"model":"m","system":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[{"role":"user","content":"hello"}]}`,
		},
		{
			name: "message block cache_control",
			body: `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"hi","cache_control":{"type":"ephemeral","ttl":"1h"}}]}]}`,
		},
		{
			name: "tool cache_control",
			body: `{"model":"m","messages":[{"role":"user","content":"hello"}],"tools":[{"name":"lookup","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"1h"}}]}`,
		},
		{
			name: "web search tool cache_control",
			body: `{"model":"m","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral"}}]}`,
		},
		{
			name: "nested tool_result content cache_control",
			body: `{"model":"m","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"result","cache_control":{"type":"ephemeral"}}]}]}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := decodeClaudeRequestForCacheTest(t, tt.body)
			before, err := common.Marshal(req)
			require.NoError(t, err)

			ensureDefaultPromptCacheControl(req)

			after, err := common.Marshal(req)
			require.NoError(t, err)
			require.JSONEq(t, string(before), string(after))
		})
	}
}

func TestEnsureDefaultPromptCacheControl_InjectsOnLastCacheableBlock(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		expected string
	}{
		{
			name:     "last message plain string wrapped into text block",
			body:     `{"model":"claude-sonnet-5","messages":[{"role":"user","content":"hello"}]}`,
			expected: `{"model":"claude-sonnet-5","messages":[{"role":"user","content":[{"type":"text","text":"hello","cache_control":{"type":"ephemeral","ttl":"5m"}}]}]}`,
		},
		{
			name:     "last block is tool_result",
			body:     `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}]}`,
			expected: `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"tool_result","tool_use_id":"t1","content":"ok","cache_control":{"type":"ephemeral","ttl":"5m"}}]}]}`,
		},
		{
			name:     "last block is image",
			body:     `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="}}]}]}`,
			expected: `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="},"cache_control":{"type":"ephemeral","ttl":"5m"}}]}]}`,
		},
		{
			name:     "trailing thinking block skipped",
			body:     `{"model":"m","messages":[{"role":"user","content":"question"},{"role":"assistant","content":[{"type":"thinking","thinking":"hmm","signature":"sig"},{"type":"text","text":"answer"},{"type":"thinking","thinking":"more"}]}]}`,
			expected: `{"model":"m","messages":[{"role":"user","content":"question"},{"role":"assistant","content":[{"type":"thinking","thinking":"hmm","signature":"sig"},{"type":"text","text":"answer","cache_control":{"type":"ephemeral","ttl":"5m"}},{"type":"thinking","thinking":"more"}]}]}`,
		},
		{
			name:     "blank last message falls back to system string",
			body:     `{"model":"m","system":"stable system","messages":[{"role":"user","content":"   "}]}`,
			expected: `{"model":"m","system":[{"type":"text","text":"stable system","cache_control":{"type":"ephemeral","ttl":"5m"}}],"messages":[{"role":"user","content":"   "}]}`,
		},
		{
			name:     "no cacheable message block falls back to system block",
			body:     `{"model":"m","system":[{"type":"text","text":"sys"}],"messages":[{"role":"user","content":[{"type":"thinking","thinking":"x"}]}]}`,
			expected: `{"model":"m","system":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral","ttl":"5m"}}],"messages":[{"role":"user","content":[{"type":"thinking","thinking":"x"}]}]}`,
		},
		{
			name:     "schema property named cache_control is not a declaration and falls back to tool",
			body:     `{"model":"m","messages":[{"role":"user","content":[{"type":"thinking","thinking":"x"}]}],"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{"cache_control":{"type":"string"}}}},{"name":"other","input_schema":{"type":"object","properties":{}}}]}`,
			expected: `{"model":"m","messages":[{"role":"user","content":[{"type":"thinking","thinking":"x"}]}],"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{"cache_control":{"type":"string"}}}},{"name":"other","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"5m"}}]}`,
		},
		{
			name:     "server tool is skipped when falling back to tools",
			body:     `{"model":"m","messages":[{"role":"user","content":[{"type":"thinking","thinking":"x"}]}],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`,
			expected: `{"model":"m","messages":[{"role":"user","content":[{"type":"thinking","thinking":"x"}]}],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := decodeClaudeRequestForCacheTest(t, tt.body)
			ensureDefaultPromptCacheControl(req)
			data, err := common.Marshal(req)
			require.NoError(t, err)
			require.JSONEq(t, tt.expected, string(data))
		})
	}
}

func TestEnsureDefaultPromptCacheControl_TopLevelNullTreatedAsAbsent(t *testing.T) {
	req := decodeClaudeRequestForCacheTest(t, `{"model":"m","cache_control":null,"messages":[{"role":"user","content":"hello"}]}`)

	ensureDefaultPromptCacheControl(req)

	require.Nil(t, req.CacheControl)
	payload := marshalClaudeRequestForCacheTest(t, req)
	require.NotContains(t, payload, "cache_control")
	content := payload["messages"].([]any)[0].(map[string]any)["content"].([]any)
	require.Len(t, content, 1)
	requireCacheControlJSON(t, content[0].(map[string]any), defaultCacheControlExpected)
}

func TestEnsureDefaultPromptCacheControl_AfterDeepCopy(t *testing.T) {
	// ClaudeHelper 会先 DeepCopy 原生请求再交给 ConvertClaudeRequest，确认拷贝后泛型 map 仍能注入。
	req := decodeClaudeRequestForCacheTest(t, `{"model":"m","system":[{"type":"text","text":"sys"}],"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`)
	copied, err := common.DeepCopy(req)
	require.NoError(t, err)

	ensureDefaultPromptCacheControl(copied)

	payload := marshalClaudeRequestForCacheTest(t, copied)
	content := payload["messages"].([]any)[0].(map[string]any)["content"].([]any)
	require.Len(t, content, 1)
	requireCacheControlJSON(t, content[0].(map[string]any), defaultCacheControlExpected)
	system := payload["system"].([]any)[0].(map[string]any)
	_, hasSystemCacheControl := system["cache_control"]
	require.False(t, hasSystemCacheControl)
}

func TestClaudeAdaptorConvertOpenAIRequest_DefaultCacheControl(t *testing.T) {
	adaptor := &Adaptor{}
	newRequest := func() *dto.GeneralOpenAIRequest {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, common.UnmarshalJsonStr(`{"model":"claude-sonnet-5","messages":[{"role":"user","content":"hello"}]}`, &req))
		return &req
	}

	t.Run("anthropic channel injects default breakpoint", func(t *testing.T) {
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic}}
		converted, err := adaptor.ConvertOpenAIRequest(nil, info, newRequest())
		require.NoError(t, err)
		claudeReq, ok := converted.(*dto.ClaudeRequest)
		require.True(t, ok)

		payload := marshalClaudeRequestForCacheTest(t, claudeReq)
		content := payload["messages"].([]any)[0].(map[string]any)["content"].([]any)
		require.Len(t, content, 1)
		block := content[0].(map[string]any)
		require.Equal(t, "text", block["type"])
		require.Equal(t, "hello", block["text"])
		requireCacheControlJSON(t, block, defaultCacheControlExpected)
	})

	t.Run("client cache_control is not overridden", func(t *testing.T) {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, common.UnmarshalJsonStr(`{"model":"claude-sonnet-5","messages":[{"role":"system","content":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral","ttl":"1h"}}]},{"role":"user","content":"hello"}]}`, &req))
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic}}
		converted, err := adaptor.ConvertOpenAIRequest(nil, info, &req)
		require.NoError(t, err)
		out, err := common.Marshal(converted)
		require.NoError(t, err)
		require.Contains(t, string(out), `"ttl":"1h"`)
		require.NotContains(t, string(out), `"ttl":"5m"`)
	})

	t.Run("client tool cache_control is not overridden", func(t *testing.T) {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, common.UnmarshalJsonStr(`{"model":"claude-sonnet-5","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{}}},"cache_control":{"type":"ephemeral"}}]}`, &req))
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic}}
		converted, err := adaptor.ConvertOpenAIRequest(nil, info, &req)
		require.NoError(t, err)
		out, err := common.Marshal(converted)
		require.NoError(t, err)
		require.Contains(t, string(out), `"cache_control":{"type":"ephemeral"}`)
		require.NotContains(t, string(out), `"ttl":"5m"`)
		require.Contains(t, string(out), `"content":"hello"`)
	})

	t.Run("non anthropic channels untouched", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			info *relaycommon.RelayInfo
		}{
			{name: "nil info", info: nil},
			{name: "aws", info: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAws}}},
			{name: "vertex", info: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeVertexAi}}},
			{name: "moonshot", info: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeMoonshot}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				converted, err := adaptor.ConvertOpenAIRequest(nil, tc.info, newRequest())
				require.NoError(t, err)
				out, err := common.Marshal(converted)
				require.NoError(t, err)
				require.NotContains(t, string(out), "cache_control")
			})
		}
	})
}

func TestClaudeAdaptorConvertClaudeRequest_DefaultCacheControl(t *testing.T) {
	const body = `{"model":"claude-sonnet-5","messages":[{"role":"user","content":"hello"}]}`
	adaptor := &Adaptor{}
	anthropicInfo := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic}}

	t.Run("anthropic channel injects once and is idempotent", func(t *testing.T) {
		req := decodeClaudeRequestForCacheTest(t, body)
		converted, err := adaptor.ConvertClaudeRequest(nil, anthropicInfo, req)
		require.NoError(t, err)
		claudeReq, ok := converted.(*dto.ClaudeRequest)
		require.True(t, ok)

		first, err := common.Marshal(claudeReq)
		require.NoError(t, err)
		require.Equal(t, 1, strings.Count(string(first), `"cache_control"`))
		require.Contains(t, string(first), `"cache_control":{"type":"ephemeral","ttl":"5m"}`)

		_, err = adaptor.ConvertClaudeRequest(nil, anthropicInfo, claudeReq)
		require.NoError(t, err)
		second, err := common.Marshal(claudeReq)
		require.NoError(t, err)
		require.JSONEq(t, string(first), string(second))
	})

	t.Run("non anthropic channels untouched", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			info *relaycommon.RelayInfo
		}{
			{name: "nil info", info: nil},
			{name: "aws", info: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAws}}},
			{name: "vertex", info: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeVertexAi}}},
			{name: "moonshot", info: &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeMoonshot}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := decodeClaudeRequestForCacheTest(t, body)
				converted, err := adaptor.ConvertClaudeRequest(nil, tc.info, req)
				require.NoError(t, err)
				out, err := common.Marshal(converted)
				require.NoError(t, err)
				require.JSONEq(t, body, string(out))
			})
		}
	})
}
