package openai

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
)

// 辅助函数
func HandleStreamFormat(c *gin.Context, info *relaycommon.RelayInfo, data string, forceFormat bool, thinkToContent bool) error {
	// 公共流式入口保持原有语义，不延迟 Claude 消息结束事件。
	return handleStreamFormat(c, info, data, forceFormat, thinkToContent, false)
}

func handleStreamFormat(c *gin.Context, info *relaycommon.RelayInfo, data string, forceFormat bool, thinkToContent bool, deferClaudeFinish bool) error {
	info.SendResponseCount++

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		return sendStreamData(c, info, data, forceFormat, thinkToContent)
	case types.RelayFormatClaude:
		return handleClaudeFormat(c, data, info, deferClaudeFinish) // 只有 Messages 转换使用延迟收尾标记。
	case types.RelayFormatGemini:
		return handleGeminiFormat(c, data, info)
	}
	return nil
}

func handleClaudeFormat(c *gin.Context, data string, info *relaycommon.RelayInfo, deferFinish bool) error {
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(data), &streamResponse); err != nil {
		return err
	}

	// 不让空或全零占位 usage 触发提前结束（导致丢弃后续真实 usage 帧）或覆盖已保存的有效计数。
	if !service.ValidUsage(streamResponse.Usage) {
		streamResponse.Usage = nil
	} else {
		// 归一化当前 usage 后保存，使后续流帧与最终结算复用同一计数。
		applyUsagePostProcessing(info, streamResponse.Usage, common.StringToByteSlice(data))
	}
	if streamResponse.Usage != nil {
		info.ClaudeConvertInfo.Usage = streamResponse.Usage
	}
	// 内容增量照常输出，专用模式把最终用量和收尾事件留到流结束时处理。
	claudeResponses := service.StreamResponseOpenAI2Claude(&streamResponse, info, deferFinish)
	for _, resp := range claudeResponses {
		helper.ClaudeData(c, *resp)
	}
	return nil
}

func handleGeminiFormat(c *gin.Context, data string, info *relaycommon.RelayInfo) error {
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(data), &streamResponse); err != nil {
		logger.LogError(c, "failed to unmarshal stream response: "+err.Error())
		return err
	}

	state, err := chatToGeminiStreamState(info, &streamResponse)
	if err != nil {
		return err
	}
	results, err := service.RelayKitHostStreamChunk(c, info, state, &streamResponse)
	if err != nil {
		logger.LogError(c, "failed to convert gemini stream response: "+err.Error())
		return err
	}
	return sendGeminiStreamResults(c, results)
}

func chatToGeminiStreamState(info *relaycommon.RelayInfo, streamResponse *dto.ChatCompletionsStreamResponse) (*relayconvert.ResponseStreamState, error) {
	options := relayconvert.ResponseStreamOptions{}
	if streamResponse != nil {
		options.ID = streamResponse.Id
		options.Model = streamResponse.Model
		options.Created = streamResponse.Created
	}
	return service.RelayKitStreamState(info, "openai_to_gemini", kittypes.RelayFormatOpenAI, kittypes.RelayFormatGemini, options)
}

func sendGeminiStreamResults(c *gin.Context, results []relayconvert.ResponseResult) error {
	for _, result := range results {
		var data []byte
		var err error
		switch value := result.Value.(type) {
		case *kitdto.GeminiChatResponse:
			if value == nil {
				continue
			}
			data, err = common.Marshal(value)
		case kitdto.GeminiChatResponse:
			data, err = common.Marshal(&value)
		default:
			return fmt.Errorf("expected Gemini stream response, got %T", result.Value)
		}
		if err != nil {
			logger.LogError(c, "failed to marshal gemini response: "+err.Error())
			return err
		}
		c.Render(-1, common.CustomEvent{Data: "data: " + string(data)})
		_ = helper.FlushWriter(c)
	}
	return nil
}

func ProcessStreamResponse(streamResponse dto.ChatCompletionsStreamResponse, responseTextBuilder *strings.Builder, toolCount *int) error {
	var reasoningTextBuilder strings.Builder
	if err := ProcessStreamResponseParts(streamResponse, responseTextBuilder, &reasoningTextBuilder, toolCount); err != nil {
		return err
	}
	responseTextBuilder.WriteString(reasoningTextBuilder.String())
	return nil
}

func ProcessStreamResponseParts(streamResponse dto.ChatCompletionsStreamResponse, responseTextBuilder *strings.Builder, reasoningTextBuilder *strings.Builder, toolCount *int) error {
	for _, choice := range streamResponse.Choices {
		responseTextBuilder.WriteString(choice.Delta.GetContentString())
		reasoningTextBuilder.WriteString(choice.Delta.GetReasoningContent())
		if choice.Delta.ToolCalls != nil {
			if len(choice.Delta.ToolCalls) > *toolCount {
				*toolCount = len(choice.Delta.ToolCalls)
			}
			for _, tool := range choice.Delta.ToolCalls {
				responseTextBuilder.WriteString(tool.Function.Name)
				responseTextBuilder.WriteString(tool.Function.Arguments)
			}
		}
	}
	return nil
}

func processTokens(info *relaycommon.RelayInfo, streamItems []string, responseTextBuilder *strings.Builder, reasoningTextBuilder *strings.Builder, toolCount *int) error {
	streamResp := "[" + strings.Join(streamItems, ",") + "]"
	relayMode := relayconstant.RelayModeUnknown
	if info != nil {
		relayMode = info.RelayMode
	}

	switch relayMode {
	case relayconstant.RelayModeChatCompletions:
		return processChatCompletions(streamResp, streamItems, responseTextBuilder, reasoningTextBuilder, toolCount)
	case relayconstant.RelayModeCompletions:
		return processCompletions(streamResp, streamItems, responseTextBuilder)
	}
	if info != nil && info.GetFinalRequestRelayFormat() == types.RelayFormatOpenAI {
		return processChatCompletions(streamResp, streamItems, responseTextBuilder, reasoningTextBuilder, toolCount)
	}
	return nil
}

func processChatCompletions(streamResp string, streamItems []string, responseTextBuilder *strings.Builder, reasoningTextBuilder *strings.Builder, toolCount *int) error {
	var streamResponses []dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(streamResp), &streamResponses); err != nil {
		// 一次性解析失败，逐个解析
		common.SysLog("error unmarshalling stream response: " + err.Error())
		for _, item := range streamItems {
			var streamResponse dto.ChatCompletionsStreamResponse
			if err := common.Unmarshal(common.StringToByteSlice(item), &streamResponse); err != nil {
				return err
			}
			if err := ProcessStreamResponseParts(streamResponse, responseTextBuilder, reasoningTextBuilder, toolCount); err != nil {
				common.SysLog("error processing stream response: " + err.Error())
			}
		}
		return nil
	}

	// 批量处理所有响应
	for _, streamResponse := range streamResponses {
		for _, choice := range streamResponse.Choices {
			responseTextBuilder.WriteString(choice.Delta.GetContentString())
			reasoningTextBuilder.WriteString(choice.Delta.GetReasoningContent())
			if choice.Delta.ToolCalls != nil {
				if len(choice.Delta.ToolCalls) > *toolCount {
					*toolCount = len(choice.Delta.ToolCalls)
				}
				for _, tool := range choice.Delta.ToolCalls {
					responseTextBuilder.WriteString(tool.Function.Name)
					responseTextBuilder.WriteString(tool.Function.Arguments)
				}
			}
		}
	}
	return nil
}

func processCompletions(streamResp string, streamItems []string, responseTextBuilder *strings.Builder) error {
	var streamResponses []dto.CompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(streamResp), &streamResponses); err != nil {
		// 一次性解析失败，逐个解析
		common.SysLog("error unmarshalling stream response: " + err.Error())
		for _, item := range streamItems {
			var streamResponse dto.CompletionsStreamResponse
			if err := common.Unmarshal(common.StringToByteSlice(item), &streamResponse); err != nil {
				continue
			}
			for _, choice := range streamResponse.Choices {
				responseTextBuilder.WriteString(choice.Text)
			}
		}
		return nil
	}

	// 批量处理所有响应
	for _, streamResponse := range streamResponses {
		for _, choice := range streamResponse.Choices {
			responseTextBuilder.WriteString(choice.Text)
		}
	}
	return nil
}

func handleLastResponse(lastStreamData string, responseId *string, createAt *int64,
	systemFingerprint *string, model *string, usage **dto.Usage,
	containStreamUsage *bool, info *relaycommon.RelayInfo,
	shouldSendLastResp *bool) error {

	var lastStreamResponse dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(lastStreamData), &lastStreamResponse); err != nil {
		return err
	}

	*responseId = lastStreamResponse.Id
	*createAt = lastStreamResponse.Created
	*systemFingerprint = lastStreamResponse.GetSystemFingerprint()
	*model = lastStreamResponse.Model

	if service.ValidUsage(lastStreamResponse.Usage) {
		*containStreamUsage = true
		*usage = lastStreamResponse.Usage
		if !info.ShouldIncludeUsage {
			*shouldSendLastResp = lo.SomeBy(lastStreamResponse.Choices, func(choice dto.ChatCompletionsStreamResponseChoice) bool {
				return choice.Delta.GetContentString() != "" || choice.Delta.GetReasoningContent() != ""
			})
		}
	}

	return nil
}

func HandleFinalResponse(c *gin.Context, info *relaycommon.RelayInfo, lastStreamData string,
	responseId string, createAt int64, model string, systemFingerprint string,
	usage *dto.Usage, containStreamUsage bool) {

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if info.ShouldIncludeUsage && !containStreamUsage {
			response := helper.GenerateFinalUsageResponse(responseId, createAt, model, *usage)
			response.SetSystemFingerprint(systemFingerprint)
			helper.ObjectData(c, response)
		}
		helper.Done(c)

	case types.RelayFormatClaude:
		if lastStreamData == "" {
			if !usesDeepSeekMessagesChat(info) {
				for _, resp := range service.FinalizeStreamOpenAI2Claude(info, usage) {
					_ = helper.ClaudeData(c, *resp)
				}
				if info.ClaudeConvertInfo != nil {
					info.ClaudeConvertInfo.Done = true
				}
			}
			return
		}
		var streamResponse dto.ChatCompletionsStreamResponse
		if err := common.Unmarshal(common.StringToByteSlice(lastStreamData), &streamResponse); err != nil {
			common.SysLog("error unmarshalling stream response: " + err.Error())
			return
		}

		info.ClaudeConvertInfo.Usage = usage
		// 转换器优先取末帧自己的用量，避免末帧原始值覆盖渠道归一后的缓存计数。
		if usage != nil {
			streamResponse.Usage = usage
		}

		// 最终事件已经由调用方选择了权威 usage，此处不再延迟收尾。
		useLegacyDeepSeekConverter := usesDeepSeekMessagesChat(info)
		var claudeResponses []*dto.ClaudeResponse
		if useLegacyDeepSeekConverter {
			claudeResponses = service.StreamResponseOpenAI2ClaudeLegacy(&streamResponse, info, false)
		} else {
			claudeResponses = service.StreamResponseOpenAI2Claude(&streamResponse, info, false)
		}
		for _, resp := range claudeResponses {
			_ = helper.ClaudeData(c, *resp)
		}
		if !useLegacyDeepSeekConverter {
			for _, resp := range service.FinalizeStreamOpenAI2Claude(info, usage) {
				_ = helper.ClaudeData(c, *resp)
			}
		}
		info.ClaudeConvertInfo.Done = true

	case types.RelayFormatGemini:
		var streamResponse dto.ChatCompletionsStreamResponse
		if lastStreamData != "" {
			if err := common.Unmarshal(common.StringToByteSlice(lastStreamData), &streamResponse); err != nil {
				common.SysLog("error unmarshalling stream response: " + err.Error())
				return
			}
		}

		state, err := chatToGeminiStreamState(info, &streamResponse)
		if err != nil {
			common.SysLog("error creating Gemini stream state: " + err.Error())
			return
		}
		if usage != nil {
			state.SetUsage(service.KitUsageFromHostUsage(usage))
		}

		if lastStreamData != "" {
			results, err := service.RelayKitHostStreamChunk(c, info, state, &streamResponse)
			if err != nil {
				common.SysLog("error converting final Gemini stream response: " + err.Error())
				return
			}
			if err := sendGeminiStreamResults(c, results); err != nil {
				common.SysLog("error sending final Gemini stream response: " + err.Error())
				return
			}
		}

		results, err := service.RelayKitFinalizeStream(c, info, state)
		if err != nil {
			common.SysLog("error finalizing Gemini stream response: " + err.Error())
			return
		}
		if err := sendGeminiStreamResults(c, results); err != nil {
			common.SysLog("error sending finalized Gemini stream response: " + err.Error())
		}
	}
}

func sendResponsesStreamData(c *gin.Context, streamResponse dto.ResponsesStreamResponse, data string) {
	if data == "" {
		return
	}
	helper.ResponseChunkData(c, streamResponse, data)
}
