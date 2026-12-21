package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBuildClaudeUsageFromOpenAIUsage(t *testing.T) {
	tests := []struct {
		name                            string
		semantic                        string
		prompt, read, write, five, hour int
		wantInput, wantFive, wantHour   int
	}{
		{name: "cold", prompt: 6146, wantInput: 6146},
		{name: "cache read", prompt: 6146, read: 5888, wantInput: 258},
		{name: "cache write", prompt: 6146, write: 6000, wantInput: 146, wantFive: 6000},
		{name: "read and write", prompt: 6146, read: 5888, write: 200, five: 80, hour: 100, wantInput: 58, wantFive: 100, wantHour: 100},
		{name: "split only", prompt: 6146, five: 80, hour: 100, wantInput: 5966, wantFive: 80, wantHour: 100},
		{name: "split exceeds aggregate", prompt: 6146, write: 120, five: 80, hour: 100, wantInput: 5966, wantFive: 80, wantHour: 100},
		{name: "full hit", prompt: 6146, read: 6146},
		{name: "already split", semantic: "anthropic", prompt: 258, read: 5888, five: 20, wantInput: 258, wantFive: 20},
		{name: "inconsistent upstream total", prompt: 6146, read: 6200},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			upstream := dto.Usage{
				PromptTokens:                test.prompt,
				CompletionTokens:            2,
				UsageSemantic:               test.semantic,
				PromptTokensDetails:         dto.InputTokenDetails{CachedTokens: test.read, CachedCreationTokens: test.write},
				ClaudeCacheCreation5mTokens: test.five,
				ClaudeCacheCreation1hTokens: test.hour,
			}
			original := upstream
			usage := buildClaudeUsageFromOpenAIUsage(&upstream)
			require.Equal(t, test.wantInput, usage.InputTokens)
			require.Equal(t, 2, usage.OutputTokens)
			require.Equal(t, test.read, usage.CacheReadInputTokens)
			require.Equal(t, test.wantFive+test.wantHour, usage.CacheCreationInputTokens)
			require.Equal(t, test.wantFive, usage.GetCacheCreation5mTokens())
			require.Equal(t, test.wantHour, usage.GetCacheCreation1hTokens())
			require.Equal(t, original, upstream)
		})
	}
}

func TestResponseOpenAI2ClaudePreservesSettlementUsage(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		RelayFormat:             types.RelayFormatClaude,
		FinalRequestRelayFormat: types.RelayFormatOpenAI,
		PriceData: types.PriceData{
			ModelRatio:      0.5,
			CompletionRatio: 1,
			CacheRatio:      1,
			GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
		},
	}
	for _, cached := range []int{0, 5888} {
		upstream := dto.OpenAITextResponse{Usage: dto.Usage{
			PromptTokens:        6146,
			CompletionTokens:    2,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: cached},
		}}
		before := calculateTextQuotaSummary(ctx, info, &upstream.Usage)
		converted := ResponseOpenAI2Claude(&upstream, info)
		require.Equal(t, 6146-cached, converted.Usage.InputTokens)
		require.Equal(t, 3074, before.Quota)
		require.Equal(t, before, calculateTextQuotaSummary(ctx, info, &upstream.Usage))
	}
}

func TestClaudeToOpenAIRequestToolResultImages(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "deepseek-v4.1-flash"},
	}

	t.Run("extracts base64 image out of tool_result into trailing user image_url", func(t *testing.T) {
		rawReq := `{
			"model": "deepseek-v4.1-flash",
			"messages": [
				{
					"role": "assistant",
					"content": [{"type": "tool_use", "id": "toolu_1", "name": "Read", "input": {"file_path": "/tmp/a.png"}}]
				},
				{
					"role": "user",
					"content": [
						{
							"type": "tool_result",
							"tool_use_id": "toolu_1",
							"content": [
								{"type": "text", "text": "read image ok"},
								{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "iVBORw0KGgoAAAANSUhEUg=="}}
							]
						}
					]
				}
			]
		}`
		var claudeReq dto.ClaudeRequest
		require.NoError(t, common.UnmarshalJsonStr(rawReq, &claudeReq))

		oaiReq, err := ClaudeToOpenAIRequest(claudeReq, info)
		require.NoError(t, err)
		require.Len(t, oaiReq.Messages, 3)

		toolMsg := oaiReq.Messages[1]
		require.Equal(t, "tool", toolMsg.Role)
		require.Equal(t, "toolu_1", toolMsg.ToolCallId)
		require.Equal(t, "read image ok", toolMsg.StringContent())
		require.NotContains(t, toolMsg.StringContent(), "iVBORw0KGgo")

		userMsg := oaiReq.Messages[2]
		require.Equal(t, "user", userMsg.Role)
		parts := userMsg.ParseContent()
		require.Len(t, parts, 1)
		require.Equal(t, "image_url", parts[0].Type)
		require.Equal(t, "data:image/png;base64,iVBORw0KGgoAAAANSUhEUg==", parts[0].GetImageMedia().Url)
	})

	t.Run("image-only tool_result uses non-empty placeholder", func(t *testing.T) {
		rawReq := `{
			"model": "deepseek-v4.1-flash",
			"messages": [
				{
					"role": "user",
					"content": [
						{
							"type": "tool_result",
							"tool_use_id": "toolu_2",
							"content": [
								{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "AAAA"}}
							]
						}
					]
				}
			]
		}`
		var claudeReq dto.ClaudeRequest
		require.NoError(t, common.UnmarshalJsonStr(rawReq, &claudeReq))

		oaiReq, err := ClaudeToOpenAIRequest(claudeReq, info)
		require.NoError(t, err)
		require.Len(t, oaiReq.Messages, 2)
		require.Equal(t, "tool", oaiReq.Messages[0].Role)
		require.Equal(t, "[image attached in following user message]", oaiReq.Messages[0].StringContent())
		require.Equal(t, "user", oaiReq.Messages[1].Role)
	})
}
