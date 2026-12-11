package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel/tencent"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestTencentDispatchThroughNormalAdaptorEntry(t *testing.T) {
	for _, test := range []struct {
		name, key, baseURL, wantURL string
		tokenHub                    bool
	}{
		{"TC3 default", "1300000000|AKIDexample|secret", constant.ChannelBaseURLs[constant.ChannelTypeTencent], "https://hunyuan.tencentcloudapi.com/", false},
		{"TC3 custom", "1300000000|AKIDexample|secret", "https://proxy.example", "https://proxy.example/", false},
		{"TC3 malformed", "invalid|key", "https://proxy.example", "https://proxy.example/", false},
		{"TC3 empty", "", "https://proxy.example", "https://proxy.example/", false},
		{"TokenHub default", "sk-example", constant.ChannelBaseURLs[constant.ChannelTypeTencent], "https://tokenhub.tencentmaas.com/v1/chat/completions", true},
		{"TokenHub empty base", "sk-example", "", "https://tokenhub.tencentmaas.com/v1/chat/completions", true},
		{"TokenHub custom", "sk-example", "https://proxy.example", "https://proxy.example/v1/chat/completions", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeTencent)
			common.SetContextKey(c, constant.ContextKeyChannelKey, test.key)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, test.baseURL)
			info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeChatCompletions,
				RequestURLPath: "/v1/chat/completions", OriginModelName: "hunyuan-lite"}
			info.InitChannelMeta(c)
			require.Equal(t, test.tokenHub, info.SupportStreamOptions)
			adaptor := GetAdaptor(info.ApiType)
			adaptor.Init(info)
			url, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			require.Equal(t, test.wantURL, url)
			zero, stream := 0.0, true
			req := &dto.GeneralOpenAIRequest{Model: "hunyuan-lite", Temperature: &zero, Stream: &stream,
				StreamOptions: &dto.StreamOptions{IncludeUsage: true}, Messages: []dto.Message{{Role: "user", Content: "hello"}}}
			converted, err := adaptor.ConvertOpenAIRequest(c, info, req)
			if test.key == "invalid|key" || test.key == "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			headers := http.Header{}
			require.NoError(t, adaptor.SetupRequestHeader(c, &headers, info))
			if test.tokenHub {
				require.IsType(t, &dto.GeneralOpenAIRequest{}, converted)
				require.Equal(t, req.StreamOptions, converted.(*dto.GeneralOpenAIRequest).StreamOptions)
				require.Equal(t, &zero, converted.(*dto.GeneralOpenAIRequest).Temperature)
				require.Equal(t, "Bearer "+test.key, headers.Get("Authorization"))
				require.Empty(t, headers.Get("X-TC-Action"))
			} else {
				require.IsType(t, &tencent.TencentChatRequest{}, converted)
				require.Equal(t, "ChatCompletions", headers.Get("X-TC-Action"))
				require.Contains(t, headers.Get("Authorization"), "TC3-HMAC-SHA256")
			}
		})
	}
}
