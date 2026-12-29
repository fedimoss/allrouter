package keep

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newInfo(relayFormat types.RelayFormat, path, originModel, upstreamModel string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: originModel,
		RelayFormat:     relayFormat,
		RequestURLPath:  path,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeKeep,
			ApiType:           constant.APITypeKeep,
			ChannelBaseUrl:    "https://upstream.example",
			ApiKey:            "sk-test",
			UpstreamModelName: upstreamModel,
		},
	}
}

// TestGetRequestURL 核对三种协议的路径和 query 原样拼到 base URL，Gemini 只替换路径里的模型段。
func TestGetRequestURL(t *testing.T) {
	apiType, ok := common.ChannelType2APIType(constant.ChannelTypeKeep)
	require.True(t, ok)
	require.Equal(t, constant.APITypeKeep, apiType)

	tests := []struct {
		name       string
		format     types.RelayFormat
		path       string
		upstream   string
		wantSuffix string
	}{
		{"chat keeps path", types.RelayFormatOpenAI, "/v1/chat/completions", "real-model", "/v1/chat/completions"},
		{"messages keeps path and query", types.RelayFormatClaude, "/v1/messages?beta=true", "real-model", "/v1/messages?beta=true"},
		{"responses keeps path", types.RelayFormatOpenAIResponses, "/v1/responses", "real-model", "/v1/responses"},
		{"responses compact keeps path", types.RelayFormatOpenAIResponsesCompaction, "/v1/responses/compact", "real-model", "/v1/responses/compact"},
		{"gemini replaces model segment and keeps action/query", types.RelayFormatGemini, "/v1beta/models/alias:streamGenerateContent?alt=sse", "real-model", "/v1beta/models/real-model:streamGenerateContent?alt=sse"},
		{"gemini replaces literal placeholder used by channel test", types.RelayFormatGemini, "/v1beta/models/{model}:generateContent", "real-model", "/v1beta/models/real-model:generateContent"},
		{"gemini path without models marker is untouched", types.RelayFormatGemini, "/v1beta/other", "real-model", "/v1beta/other"},
		{"gemini empty upstream model is untouched", types.RelayFormatGemini, "/v1beta/models/alias:generateContent", "", "/v1beta/models/alias:generateContent"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			info := newInfo(test.format, test.path, "alias", test.upstream)
			url, err := (&Adaptor{}).GetRequestURL(info)
			require.NoError(t, err)
			require.Equal(t, "https://upstream.example"+test.wantSuffix, url)
		})
	}
}

// TestSetupRequestHeader 核对所有协议都带 Bearer，并按协议补齐各自的鉴权头与客户端 beta 头。
func TestSetupRequestHeader(t *testing.T) {
	newCtx := func(headers map[string]string) (*gin.Context, *http.Header) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		for k, v := range headers {
			c.Request.Header.Set(k, v)
		}
		return c, &http.Header{}
	}

	t.Run("bearer for every protocol", func(t *testing.T) {
		for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatGemini} {
			c, header := newCtx(nil)
			require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, header, newInfo(format, "/v1/x", "m", "m")))
			require.Equal(t, "Bearer sk-test", header.Get("Authorization"), format)
		}
	})

	t.Run("claude adds x-api-key and version", func(t *testing.T) {
		c, header := newCtx(map[string]string{"anthropic-version": "2023-06-01", "anthropic-beta": "b1"})
		require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, header, newInfo(types.RelayFormatClaude, "/v1/messages", "m", "m")))
		require.Equal(t, "sk-test", header.Get("x-api-key"))
		require.Equal(t, "2023-06-01", header.Get("anthropic-version"))
		require.Equal(t, "b1", header.Get("anthropic-beta"))
	})

	t.Run("claude defaults version", func(t *testing.T) {
		c, header := newCtx(nil)
		require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, header, newInfo(types.RelayFormatClaude, "/v1/messages", "m", "m")))
		require.Equal(t, "2023-06-01", header.Get("anthropic-version"))
		require.Empty(t, header.Get("anthropic-beta"))
	})

	t.Run("gemini adds x-goog-api-key", func(t *testing.T) {
		c, header := newCtx(nil)
		require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, header, newInfo(types.RelayFormatGemini, "/v1beta/x", "m", "m")))
		require.Equal(t, "sk-test", header.Get("x-goog-api-key"))
		require.Empty(t, header.Get("x-api-key"))
	})

	t.Run("client user agent is forwarded", func(t *testing.T) {
		c, header := newCtx(map[string]string{"User-Agent": "claude-cli/2.1.0"})
		require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, header, newInfo(types.RelayFormatClaude, "/v1/messages", "m", "m")))
		require.Equal(t, "claude-cli/2.1.0", header.Get("User-Agent"))
	})
}

// TestConvertRequestsAreIdentity 核对各协议的转换函数原样返回入参，不做任何协议转换。
func TestConvertRequestsAreIdentity(t *testing.T) {
	a := &Adaptor{}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := newInfo(types.RelayFormatOpenAI, "/v1/chat/completions", "m", "m")

	chat := &dto.GeneralOpenAIRequest{Model: "m"}
	out, err := a.ConvertOpenAIRequest(c, info, chat)
	require.NoError(t, err)
	require.Same(t, chat, out)

	responses := dto.OpenAIResponsesRequest{Model: "m"}
	out, err = a.ConvertOpenAIResponsesRequest(c, info, responses)
	require.NoError(t, err)
	require.Equal(t, responses, out)

	claude := &dto.ClaudeRequest{Model: "m"}
	out, err = a.ConvertClaudeRequest(c, info, claude)
	require.NoError(t, err)
	require.Same(t, claude, out)

	_, err = a.ConvertRerankRequest(c, 0, dto.RerankRequest{})
	require.Error(t, err)
	_, err = a.ConvertAudioRequest(c, info, dto.AudioRequest{})
	require.Error(t, err)
}

func TestRegistry(t *testing.T) {
	require.Equal(t, "keep", (&Adaptor{}).GetChannelName())
	require.Empty(t, (&Adaptor{}).GetModelList())
	require.Equal(t, "Keep", constant.GetChannelTypeName(constant.ChannelTypeKeep))
	require.Greater(t, len(constant.ChannelBaseURLs), constant.ChannelTypeKeep, "ChannelBaseURLs 必须覆盖编号 100，否则按类型下标取值会越界")
	require.Empty(t, constant.ChannelBaseURLs[constant.ChannelTypeKeep])
	// 渠道测试按钮按这个集合决定可选端点；Keep 原生支持三种协议（含 compact）和 Gemini。
	require.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
		constant.EndpointTypeOpenAIResponseCompact,
		constant.EndpointTypeAnthropic,
		constant.EndpointTypeGemini,
	}, common.GetEndpointTypesByChannelType(constant.ChannelTypeKeep, "any-model"))
}
