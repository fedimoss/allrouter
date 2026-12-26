package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSettleTestQuotaUsesTieredBilling(t *testing.T) {
	info := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:   "tiered_expr",
			ExprString:    `param("stream") == true ? tier("stream", p * 3) : tier("base", p * 2)`,
			ExprHash:      billingexpr.ExprHashString(`param("stream") == true ? tier("stream", p * 3) : tier("base", p * 2)`),
			GroupRatio:    1,
			EstimatedTier: "stream",
			QuotaPerUnit:  common.QuotaPerUnit,
			ExprVersion:   1,
		},
		BillingRequestInput: &billingexpr.RequestInput{
			Body: []byte(`{"stream":true}`),
		},
	}

	quota, result := settleTestQuota(info, types.PriceData{
		ModelRatio:      1,
		CompletionRatio: 2,
	}, &dto.Usage{
		PromptTokens: 1000,
	})

	require.Equal(t, 1500, quota)
	require.NotNil(t, result)
	require.Equal(t, "stream", result.MatchedTier)
}

func TestBuildTestLogOtherInjectsTieredInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	info := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode: "tiered_expr",
			ExprString:  `tier("base", p * 2)`,
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	priceData := types.PriceData{
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
	}
	usage := &dto.Usage{
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 12,
		},
	}

	other := buildTestLogOther(ctx, info, priceData, usage, &billingexpr.TieredResult{
		MatchedTier: "base",
	})

	require.Equal(t, "tiered_expr", other["billing_mode"])
	require.Equal(t, "base", other["matched_tier"])
	require.NotEmpty(t, other["expr_b64"])
}

// 测试 normalizeChannelTestEndpoint 函数在 Responses Chat 渠道下的行为
func TestNormalizeChannelTestEndpointUsesResponsesForResponsesChat(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeResponsesChat}

	endpoint := normalizeChannelTestEndpoint(channel, "GLM-5.1", "")

	require.Equal(t, string(constant.EndpointTypeOpenAIResponse), endpoint)
}

// 测试 Responses Chat 渠道在 Ark Coding 上的 Chat Completions 端点路径
func TestResponsesChatChannelTestUsesArkCodingChatPath(t *testing.T) {
	path := relay.ResponsesChatCompletionsPath("https://ark.cn-beijing.volces.com")

	require.Equal(t, "/api/coding/v3/chat/completions", path)
}

func TestBuildOpenAIChatTestRequestUsesThinkingBudget(t *testing.T) {
	req := buildTestRequest("glm-5.3", string(constant.EndpointTypeOpenAI), nil, false)
	chat, ok := req.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.NotNil(t, chat.MaxTokens)
	require.Equal(t, uint(1024), *chat.MaxTokens)

	gemini := buildTestRequest("gemini-test", string(constant.EndpointTypeGemini), nil, false)
	geminiReq, ok := gemini.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.NotNil(t, geminiReq.MaxTokens)
	require.Equal(t, uint(3000), *geminiReq.MaxTokens)
}
