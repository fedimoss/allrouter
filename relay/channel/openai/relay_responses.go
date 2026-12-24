package openai

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	var responsesResponse dto.OpenAIResponsesResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	err = common.Unmarshal(responseBody, &responsesResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if oaiError := responsesResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, service.NormalizeUpstreamStatusCode(resp.StatusCode))
	}

	// 写入新的 response body
	var responseTextBuilder strings.Builder
	var reasoningTextBuilder strings.Builder
	for _, output := range responsesResponse.Output {
		if strings.Contains(output.Type, "reasoning") {
			for _, content := range output.Content {
				reasoningTextBuilder.WriteString(content.Text)
			}
			continue
		}
		for _, content := range output.Content {
			if content.Text != "" {
				if strings.Contains(content.Type, "reasoning") {
					reasoningTextBuilder.WriteString(content.Text)
				} else {
					responseTextBuilder.WriteString(content.Text)
				}
			}
		}
	}
	service.SetModelContentAuditResponseText(c, responseTextBuilder.String())
	service.SetModelContentAuditReasoningText(c, reasoningTextBuilder.String())

	service.IOCopyBytesGracefully(c, resp, responseBody)

	// compute usage
	usage := dto.Usage{}
	if responsesResponse.Usage != nil {
		usage.PromptTokens = responsesResponse.Usage.InputTokens
		usage.CompletionTokens = responsesResponse.Usage.OutputTokens
		usage.TotalTokens = responsesResponse.Usage.TotalTokens
		if responsesResponse.Usage.InputTokensDetails != nil {
			usage.PromptTokensDetails.CachedTokens = responsesResponse.Usage.InputTokensDetails.CachedTokens
		}
	}
	copyMoonshotResponsesUsage(info, &usage, responsesResponse.Usage)
	counter := &responsesToolCounter{}
	counter.observeResponse(info, &responsesResponse)
	counter.images.Commit(info)
	info.ApplyVendorToolUsage(responseBody)
	return &usage, nil
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	var usage = &dto.Usage{}
	var responseTextBuilder strings.Builder
	var reasoningTextBuilder strings.Builder
	counter := &responsesToolCounter{}
	defer counter.images.Commit(info)

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {

		// 检查当前数据是否包含 completed 状态和 usage 信息
		var streamResponse dto.ResponsesStreamResponse
		if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
			logger.LogError(c, "failed to unmarshal stream response: "+err.Error())
			sr.Error(err)
			return
		}
		counter.observeFrame(info, &streamResponse)
		info.ApplyVendorToolUsage([]byte(data))
		sendResponsesStreamData(c, streamResponse, data)
		switch streamResponse.Type {
		case "response.completed", "response.done", "response.incomplete":
			if streamResponse.Type == "response.incomplete" && (info == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeMoonshot) {
				break // Preserve the existing behavior of other providers.
			}
			if streamResponse.Response != nil {
				copyMoonshotResponsesUsage(info, usage, streamResponse.Response.Usage)
				if streamResponse.Response.Usage != nil {
					if streamResponse.Response.Usage.InputTokens != 0 {
						usage.PromptTokens = streamResponse.Response.Usage.InputTokens
					}
					if streamResponse.Response.Usage.OutputTokens != 0 {
						usage.CompletionTokens = streamResponse.Response.Usage.OutputTokens
					}
					if streamResponse.Response.Usage.TotalTokens != 0 {
						usage.TotalTokens = streamResponse.Response.Usage.TotalTokens
					}
					if streamResponse.Response.Usage.InputTokensDetails != nil {
						usage.PromptTokensDetails.CachedTokens = streamResponse.Response.Usage.InputTokensDetails.CachedTokens
					}
				}
			}
		case "response.output_text.delta":
			// 处理输出文本
			responseTextBuilder.WriteString(streamResponse.Delta)
		case "response.reasoning_text.delta", "response.reasoning_summary_text.delta":
			reasoningTextBuilder.WriteString(streamResponse.Delta)
		}
	})

	if usage.CompletionTokens == 0 {
		// 计算输出文本的 token 数量
		tempStr := responseTextBuilder.String()
		if reasoningText := reasoningTextBuilder.String(); reasoningText != "" {
			tempStr += reasoningText
		}
		if len(tempStr) > 0 {
			// 非正常结束，使用输出文本的 token 数量
			completionTokens := service.CountTextToken(tempStr, info.UpstreamModelName)
			usage.CompletionTokens = completionTokens
		}
	}

	if usage.PromptTokens == 0 && usage.CompletionTokens != 0 {
		usage.PromptTokens = info.GetEstimatePromptTokens()
	}

	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	service.SetModelContentAuditResponseText(c, responseTextBuilder.String())
	service.SetModelContentAuditReasoningText(c, reasoningTextBuilder.String())

	return usage, nil
}

// Keep native Moonshot counters available for provider-specific cache settlement.
// Generic OpenAI and Responses-to-Chat conversion retain their existing behavior.
func copyMoonshotResponsesUsage(info *relaycommon.RelayInfo, dst, src *dto.Usage) {
	if info == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeMoonshot || dst == nil || src == nil {
		return
	}
	if src.InputTokensDetails != nil {
		dst.InputTokensDetails = src.InputTokensDetails
		dst.PromptTokensDetails = *src.InputTokensDetails
	}
	if src.OutputTokensDetails != nil {
		dst.OutputTokensDetails = src.OutputTokensDetails
		dst.CompletionTokenDetails = *src.OutputTokensDetails
	}
}
