package keep

// Keep 是协议透传渠道适配器：客户端用什么协议进来，就原样转发到上游的同名端点，不做协议转换。
//
// 结构照搬上游 new-api 的 relay/channel/newapi 适配器：
//   - GetRequestURL 把客户端的完整路径（含 query）拼到 base URL 后面，三种协议自动各回各家；
//   - 各 ConvertXxxRequest 原样返回，不经过任何跨协议转换；
//   - DoResponse 按 RelayFormat 委托给对应协议的原生适配器解析响应，usage 与计费自动正确。
//
// 与上游的有意差异：Gemini 路径里的模型段按渠道"模型映射"替换（上游透传不改任何字节，
// 因此不支持别名映射；本仓库的别名映射是日常用法，透传下必须生效）。

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
	openaiAdaptor openai.Adaptor
	claudeAdaptor claude.Adaptor
	geminiAdaptor gemini.Adaptor
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	a.openaiAdaptor.Init(info)
	a.claudeAdaptor.Init(info)
	a.geminiAdaptor.Init(info)
}

// GetRequestURL 原样沿用客户端的请求路径（含 query），拼到渠道 base URL 后面。
// base URL 的约定与 OpenAI 类型一致：不带 /v1，客户端路径自带 /v1/。
// Gemini 原生路径 /<version>/models/<model>:<action> 的模型名在 URL 里，
// 只替换模型段为映射后的上游模型名，version、action 和 query 沿用客户端的。
func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	path := info.RequestURLPath
	if info.RelayFormat == types.RelayFormatGemini {
		path = replaceGeminiModelSegment(path, info.UpstreamModelName)
	}
	return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, path, info.ChannelType), nil
}

// replaceGeminiModelSegment 把 /models/<model> 中的 <model> 替换为 upstreamModel，
// 模型段到 ':'、'?' 或 '/' 为止；不是这个形态或 upstreamModel 为空时原样返回。
// 渠道测试传入的是字面占位符 /v1beta/models/{model}:generateContent，同样被正确替换。
func replaceGeminiModelSegment(path, upstreamModel string) string {
	const marker = "/models/"
	idx := strings.Index(path, marker)
	if idx < 0 || upstreamModel == "" {
		return path
	}
	start := idx + len(marker)
	end := start
	for end < len(path) && path[end] != ':' && path[end] != '?' && path[end] != '/' {
		end++
	}
	if end == start {
		return path
	}
	return path[:start] + upstreamModel + path[end:]
}

// SetupRequestHeader 对所有协议都发 Bearer，再按协议补齐各自的鉴权头：
// Anthropic 风格的上游认 x-api-key 且要求 anthropic-version，Gemini 认 x-goog-api-key。
// 客户端的 User-Agent 与 anthropic-beta 原样带给上游（透传渠道不吞客户端的协议头）。
func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	if userAgent := c.Request.Header.Get("User-Agent"); userAgent != "" {
		req.Set("User-Agent", userAgent)
	}
	req.Set("Authorization", "Bearer "+info.ApiKey)
	switch info.RelayFormat {
	case types.RelayFormatClaude:
		req.Set("x-api-key", info.ApiKey)
		if req.Get("anthropic-version") == "" {
			anthropicVersion := c.Request.Header.Get("anthropic-version")
			if anthropicVersion == "" {
				anthropicVersion = "2023-06-01"
			}
			req.Set("anthropic-version", anthropicVersion)
		}
		if anthropicBeta := strings.Join(c.Request.Header.Values("anthropic-beta"), ","); anthropicBeta != "" {
			req.Set("anthropic-beta", anthropicBeta)
		}
	case types.RelayFormatGemini:
		req.Set("x-goog-api-key", info.ApiKey)
	}
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return request, nil
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return a.claudeAdaptor.ConvertClaudeRequest(c, info, request)
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return a.geminiAdaptor.ConvertGeminiRequest(c, info, request)
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return a.openaiAdaptor.ConvertImageRequest(c, info, request)
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("keep channel: rerank endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("keep channel: audio endpoint not supported")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

// DoResponse 按入站协议委托给对应原生适配器；OpenAI 适配器内部再按 RelayMode 分发 Responses / Chat。
func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	switch info.RelayFormat {
	case types.RelayFormatClaude:
		return a.claudeAdaptor.DoResponse(c, resp, info)
	case types.RelayFormatGemini:
		return a.geminiAdaptor.DoResponse(c, resp, info)
	default:
		return a.openaiAdaptor.DoResponse(c, resp, info)
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
