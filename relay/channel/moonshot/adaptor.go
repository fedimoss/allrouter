package moonshot

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	channelconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
}

func (a *Adaptor) ConvertGeminiRequest(*gin.Context, *relaycommon.RelayInfo, *dto.GeminiChatRequest) (any, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, req *dto.ClaudeRequest) (any, error) {
	adaptor := claude.Adaptor{}
	return adaptor.ConvertClaudeRequest(c, info, req)
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	//TODO implement me
	return nil, errors.New("not supported")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	adaptor := openai.Adaptor{}
	return adaptor.ConvertImageRequest(c, info, request)
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	baseURL := info.ChannelBaseUrl
	if specialPlan, ok := channelconstant.ChannelSpecialBases[baseURL]; ok {
		if info.RelayMode == constant.RelayModeResponses {
			return "", errors.New("native Responses is not configured for the Moonshot coding-plan base")
		}
		if info.RelayFormat == types.RelayFormatClaude {
			return fmt.Sprintf("%s/v1/messages", specialPlan.ClaudeBaseURL), nil
		}
		if info.RelayFormat == types.RelayFormatOpenAI {
			return fmt.Sprintf("%s/chat/completions", specialPlan.OpenAIBaseURL), nil
		}
	}

	switch info.RelayFormat {
	case types.RelayFormatClaude:
		if info.ChannelOtherSettings.MoonshotMessagesCompat {
			return fmt.Sprintf("%s/v1/messages", strings.TrimRight(baseURL, "/")), nil
		}
		return fmt.Sprintf("%s/anthropic/v1/messages", info.ChannelBaseUrl), nil
	default:
		if info.RelayMode == constant.RelayModeRerank {
			return fmt.Sprintf("%s/v1/rerank", info.ChannelBaseUrl), nil
		} else if info.RelayMode == constant.RelayModeEmbeddings {
			return fmt.Sprintf("%s/v1/embeddings", info.ChannelBaseUrl), nil
		} else if info.RelayMode == constant.RelayModeChatCompletions {
			return fmt.Sprintf("%s/v1/chat/completions", info.ChannelBaseUrl), nil
		} else if info.RelayMode == constant.RelayModeCompletions {
			return fmt.Sprintf("%s/v1/completions", info.ChannelBaseUrl), nil
		} else if info.RelayMode == constant.RelayModeResponses {
			return fmt.Sprintf("%s/v1/responses", info.ChannelBaseUrl), nil
		}
		return fmt.Sprintf("%s/v1/chat/completions", info.ChannelBaseUrl), nil
	}
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("Authorization", fmt.Sprintf("Bearer %s", info.ApiKey))
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request.Temperature != nil && isTemperatureOneOnlyModel(getUpstreamModelName(info, request.Model)) && *request.Temperature != 1.0 {
		request.Temperature = common.GetPointer[float64](1.0)
	}

	//检测非openai模型的temperature、top_p、presence_penalty、frequency_penalty 和 n。参数
	if request.Temperature != nil && (*request.Temperature < 0.0 || *request.Temperature > 1.0) {
		return nil, types.NewInvalidRequestParamError(fmt.Errorf("invalid temperature: only 1 is allowed for this model"), "temperature")
	}
	if request.TopP != nil && (*request.TopP < 0.0 || *request.TopP > 1.0) {
		return nil, types.NewInvalidRequestParamError(fmt.Errorf("top_p must be between 0.0 and 1.0"), "top_p")
	} else if strings.HasPrefix(strings.ToLower(info.UpstreamModelName), "kimi") && request.TopP != nil && (*request.TopP != 0.95) {
		return nil, fmt.Errorf("top_p must be0.95 for kimi model")
	}

	if request.PresencePenalty != nil && (*request.PresencePenalty < -2.0 || *request.PresencePenalty > 2.0) {

		return nil, fmt.Errorf("presence_penalty must be between -2.0 and 2.0")
	} else if strings.HasPrefix(strings.ToLower(info.UpstreamModelName), "kimi") && request.PresencePenalty != nil && (*request.PresencePenalty != 0.0) {
		return nil, fmt.Errorf("presence_penalty must be0.0 for kimi model")
	}
	if request.FrequencyPenalty != nil && (*request.FrequencyPenalty < -2.0 || *request.FrequencyPenalty > 2.0) {

		return nil, fmt.Errorf("frequency_penalty must be between -2.0 and 2.0")
	} else if strings.HasPrefix(strings.ToLower(info.UpstreamModelName), "kimi") && request.FrequencyPenalty != nil && (*request.FrequencyPenalty != 0.0) {
		return nil, fmt.Errorf("frequency_penalty must be0.0 for kimi model")
	}
	if request.N != nil && *request.N < 1 {
		return nil, fmt.Errorf("n must be greater than 0")
	} else if strings.HasPrefix(strings.ToLower(info.UpstreamModelName), "kimi") && request.N != nil && (*request.N >= 2) {
		return nil, fmt.Errorf("n must be between 1 and 10 for kimi model")
	}
	return request, nil
}

func getUpstreamModelName(info *relaycommon.RelayInfo, fallback string) string {
	if info != nil && info.ChannelMeta != nil && info.UpstreamModelName != "" {
		return info.UpstreamModelName
	}
	return fallback
}

func isTemperatureOneOnlyModel(model string) bool {
	return strings.EqualFold(model, "kimi-k2.6")
}

// ConvertOpenAIResponsesRequest preserves Moonshot's native Responses protocol.
// Its provider-specific validation runs on the final body in DoRequest.
func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	validateResponses := info != nil && info.RelayMode == constant.RelayModeResponses
	validateCache := info != nil && info.RelayFormat != types.RelayFormatClaude &&
		(info.RelayMode == constant.RelayModeChatCompletions || validateResponses)
	if validateResponses || validateCache {
		// Check the original request as well as the final overridden payload.
		// Overrides must not hide invalid client values, and conversion can omit
		// explicit empty fields. A Chat request has its own reasoning contract.
		if c != nil && c.Request != nil {
			originalMode := constant.Path2RelayMode(c.Request.URL.Path)
			checkOriginalResponses := validateResponses && originalMode == constant.RelayModeResponses
			checkOriginalCache := validateCache &&
				(originalMode == constant.RelayModeChatCompletions || originalMode == constant.RelayModeResponses)
			if checkOriginalResponses || checkOriginalCache {
				storage, err := common.GetBodyStorage(c)
				if err != nil {
					return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest,
						types.ErrOptionWithSkipRetry(), types.ErrOptionWithSkipChannelErrorHandling())
				}
				original, err := storage.Bytes()
				if err != nil {
					return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest,
						types.ErrOptionWithSkipRetry(), types.ErrOptionWithSkipChannelErrorHandling())
				}
				if checkOriginalResponses {
					if err := validateResponsesBody(original); err != nil {
						return nil, err
					}
				}
				if checkOriginalCache {
					if err := validatePromptCacheOptionsBody(original); err != nil {
						return nil, err
					}
				}
			}
		}
		body, err := io.ReadAll(requestBody)
		if err != nil {
			return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithSkipChannelErrorHandling())
		}
		if validateResponses {
			if err := validateResponsesBody(body); err != nil {
				return nil, err
			}
		}
		if validateCache {
			if err := validatePromptCacheOptionsBody(body); err != nil {
				return nil, err
			}
		}
		requestBody = bytes.NewReader(body)
	}
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	copyCacheWriteHeaders(c, resp)
	switch info.RelayFormat {
	case types.RelayFormatClaude:
		adaptor := claude.Adaptor{}
		return adaptor.DoResponse(c, resp, info)
	default:
		adaptor := openai.Adaptor{}
		usage, err = adaptor.DoResponse(c, resp, info)
		if err == nil && resp != nil {
			if counters, ok := usage.(*dto.Usage); ok {
				normalizeCacheWriteUsage(info, counters, resp.Header)
			}
		}
		return usage, err
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
