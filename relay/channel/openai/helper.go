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
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		info.SendResponseCount++
		return sendStreamData(c, info, data, forceFormat, thinkToContent)
	case types.RelayFormatClaude:
		return handleClaudeFormat(c, data, info, deferClaudeFinish, nil) // 只有 Messages 转换使用延迟收尾标记。
	case types.RelayFormatGemini:
		info.SendResponseCount++
		return handleGeminiFormat(c, data, info)
	}
	return nil
}

func handleClaudeFormat(c *gin.Context, data string, info *relaycommon.RelayInfo, deferFinish bool, finalUsage *dto.Usage) error {
	if info.ClaudeConvertInfo != nil && info.ClaudeConvertInfo.Done {
		return nil
	}
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.Unmarshal(common.StringToByteSlice(data), &streamResponse); err != nil {
		return err
	}
	info.SendResponseCount++

	// The Chat DTO has no error field. An upstream error must not turn into a
	// successful terminal chunk when finalUsage is supplied by the host.
	if info.StreamStatus != nil && info.StreamStatus.ResponseFailed() &&
		(len(streamResponse.Choices) == 0 || streamResponse.IsFinished()) {
		if info.ClaudeConvertInfo != nil {
			info.ClaudeConvertInfo.Done = true
		}
		helper.StreamErrorData(c, info.RelayFormat, types.NewError(fmt.Errorf("upstream chat stream failed"), types.ErrorCodeBadResponse))
		return nil
	}

	if finalUsage != nil {
		// finalUsage is already normalized by the host; preserve it on the frame.
		streamResponse.Usage = finalUsage
	} else if !service.ValidUsage(streamResponse.Usage) {
		// 不让空或全零占位 usage 触发提前结束（导致丢弃后续真实 usage 帧）或覆盖已保存的有效计数。
		streamResponse.Usage = nil
	} else {
		// 归一化当前 usage 后保存，使后续流帧与最终结算复用同一计数。
		applyUsagePostProcessing(info, streamResponse.Usage, common.StringToByteSlice(data))
	}
	if streamResponse.Usage != nil && info.ClaudeConvertInfo != nil {
		info.ClaudeConvertInfo.Usage = streamResponse.Usage
	}

	useLegacyDeepSeekConverter := usesDeepSeekMessagesChat(info)
	var claudeResponses []*dto.ClaudeResponse
	if useLegacyDeepSeekConverter {
		// DeepSeek Messages relies on deferred terminal events; on the final pass
		// deferFinish is false so the legacy converter emits message_delta/stop.
		claudeResponses = service.StreamResponseOpenAI2ClaudeLegacy(&streamResponse, info, deferFinish)
	} else {
		// 内容增量照常输出；非 DeepSeek 路径使用 relaykit 状态转换器。
		claudeResponses = service.StreamResponseOpenAI2Claude(&streamResponse, info, false)
	}

	// The converter waits for trailing usage after a finish. If no finish
	// arrived, only a clean [DONE]/completed stream can confirm completion.
	if finalUsage != nil && !useLegacyDeepSeekConverter && info.StreamStatus != nil {
		end := info.StreamStatus.OutcomeSnapshot()
		if end.Response == relaycommon.ResponseOutcomeCompleted ||
			(end.Response == relaycommon.ResponseOutcomeUnknown && end.EndReason == relaycommon.StreamEndReasonDone && !end.HasErrors) {
			claudeResponses = append(claudeResponses, service.FinalizeStreamOpenAI2Claude(info, finalUsage)...)
		}
	}
	for _, resp := range claudeResponses {
		if resp.Type == "error" && info.StreamStatus != nil {
			info.StreamStatus.MarkFailed(string(types.ErrorCodeBadResponse), "api_error", 0)
		}
		_ = helper.ClaudeData(c, *resp)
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
			return
		}
		if err := handleClaudeFormat(c, lastStreamData, info, false, usage); err != nil {
			common.SysLog("error converting Claude stream response: " + err.Error())
		}
		if info.ClaudeConvertInfo != nil {
			info.ClaudeConvertInfo.Done = true
		}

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
	if streamResponse.Type == "error" || streamResponse.Type == "response.error" || streamResponse.Type == "response.failed" ||
		(streamResponse.Response != nil && streamResponse.Response.Error != nil) {
		data, _ = publicValidationFrame(data)
	}
	helper.ResponseChunkData(c, streamResponse, data)
}

func publicValidationFrame(data string) (string, bool) {
	if !strings.Contains(data, `"error"`) && !strings.Contains(data, `"message"`) {
		return data, false
	}
	var frame map[string]any
	if common.UnmarshalJsonStr(data, &frame) != nil {
		return data, false
	}
	changed := false
	response, _ := frame["response"].(map[string]any)
	for _, container := range []map[string]any{frame, response} {
		if detail := dto.GetOpenAIError(container["error"]); detail != nil {
			if public, ok := detail.PublicValidationError(); ok {
				container["error"] = public
				changed = true
			}
		}
	}
	if frame["message"] != nil {
		if public, ok := dto.GetOpenAIError(frame).PublicValidationError(); ok {
			frame["message"], frame["code"], frame["param"] = public.Message, public.Code, public.Param
			changed = true
		}
	}
	if !changed {
		return data, false
	}
	delete(frame, "metadata")
	encoded, err := common.Marshal(frame)
	if err != nil {
		return data, false
	}
	return string(encoded), true
}
