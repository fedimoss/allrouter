package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func ResponsesHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	// 普通 Responses 请求先检查本地生图桥接。除 Responses→Chat 渠道外，
	// 普通 OpenAI 兼容渠道也可在客户端未挂载图片工具、但用户明确要求生图时
	// 使用该桥接；显式 image_generation 仍保留原生 Responses 透传。
	if info.RelayMode == relayconstant.RelayModeResponses {
		if handled, newAPIError := tryResponsesImageGenerationBridge(c, info); handled {
			return newAPIError
		}
	}

	// Responses→Chat channel: convert /v1/responses to /v1/chat/completions.
	if info.ApiType == appconstant.APITypeResponsesChat {
		return responsesViaChatCompletions(c, info)
	}

	if info.RelayMode == relayconstant.RelayModeResponsesCompact {
		switch info.ApiType {
		case appconstant.APITypeOpenAI, appconstant.APITypeCodex:
		default:
			return types.NewErrorWithStatusCode(
				fmt.Errorf("unsupported endpoint %q for api type %d", "/v1/responses/compact", info.ApiType),
				types.ErrorCodeInvalidRequest,
				http.StatusBadRequest,
				types.ErrOptionWithSkipRetry(),
			)
		}
	}

	var responsesReq *dto.OpenAIResponsesRequest
	switch req := info.Request.(type) {
	case *dto.OpenAIResponsesRequest:
		responsesReq = req
	case *dto.OpenAIResponsesCompactionRequest:
		responsesReq = &dto.OpenAIResponsesRequest{
			Model:              req.Model,
			Input:              req.Input,
			Instructions:       req.Instructions,
			PreviousResponseID: req.PreviousResponseID,
		}
	default:
		return types.NewErrorWithStatusCode(
			fmt.Errorf("invalid request type, expected dto.OpenAIResponsesRequest or dto.OpenAIResponsesCompactionRequest, got %T", info.Request),
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}

	request, err := common.DeepCopy(responsesReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to GeneralOpenAIRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	auditRequestMessages := service.ModelContentAuditJSONString(request.Input)
	defer func() {
		service.EnqueueModelContentAuditFromRelay(c, info, auditRequestMessages, newAPIError)
	}()

	// 模型映射（model 名称已确定）
	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	// 获取上游适配器
	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)
	var requestBody io.Reader
	// Claude (Anthropic) channels must never take the pass-through path: a raw
	// /v1/responses body is not valid for the Claude Messages endpoint, so the
	// request always has to go through the conversion branch below.
	if info.ApiType != appconstant.APITypeAnthropic &&
		(model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled) {
		logger.LogDebug(c, "responses route using original body pass-through: channel_id=%d channel_type=%d api_type=%d base_url=%q", info.ChannelId, info.ChannelType, info.ApiType, info.ChannelBaseUrl)
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
		}
		requestBody = common.ReaderOnly(storage)
	} else {
		// 请求格式转换的入口
		convertedRequest, err := adaptor.ConvertOpenAIResponsesRequest(c, info, *request)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)
		jsonData, err := common.Marshal(convertedRequest)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}

		// remove disabled fields for OpenAI Responses API
		jsonData, err = relaycommon.RemoveDisabledFields(jsonData, info.ChannelOtherSettings, info.ChannelSetting.PassThroughBodyEnabled)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}

		// apply param override
		if len(info.ParamOverride) > 0 {
			jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
			if err != nil {
				return newAPIErrorFromParamOverride(err)
			}
		}

		logger.LogDebug(c, "requestBody: %s", jsonData)
		requestBody = bytes.NewBuffer(jsonData)
	}

	var httpResp *http.Response
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")

	if resp != nil {
		httpResp = resp.(*http.Response)

		if httpResp.StatusCode != http.StatusOK {
			newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			// reset status code 重置状态码
			service.ResetStatusCode(newAPIError, statusCodeMappingStr)
			return newAPIError
		}
	}

	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	if newAPIError != nil {
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}

	usageDto := usage.(*dto.Usage)
	if info.RelayMode == relayconstant.RelayModeResponsesCompact {
		originModelName := info.OriginModelName
		originPriceData := info.PriceData

		_, err := helper.ModelPriceHelper(c, info, info.GetEstimatePromptTokens(), &types.TokenCountMeta{})
		if err != nil {
			info.OriginModelName = originModelName
			info.PriceData = originPriceData
			return types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithSkipRetry(), types.ErrOptionWithStatusCode(http.StatusBadRequest))
		}
		service.PostTextConsumeQuota(c, info, usageDto, nil)

		info.OriginModelName = originModelName
		info.PriceData = originPriceData
		return nil
	}

	if strings.HasPrefix(info.OriginModelName, "gpt-4o-audio") {
		service.PostAudioConsumeQuota(c, info, usageDto, "")
	} else {
		service.PostTextConsumeQuota(c, info, usageDto, nil)
	}
	return nil
}

// ResponsesChatCompletionsPath 根据渠道 base URL 选择对应的 Chat Completions 端点路径
func ResponsesChatCompletionsPath(baseURL string) string {
	if strings.Contains(baseURL, "ark.cn-beijing.volces.com") {
		return "/api/coding/v3/chat/completions"
	}
	return "/v1/chat/completions"
}

// responsesViaChatCompletions 将 Responses API 请求转换为 Chat Completions 请求，
// 然后委托给 TextHelper 处理。用于不支持 /v1/responses 端点的通道。
func responsesViaChatCompletions(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	// 根据请求的实际类型提取 Responses 请求对象
	var responsesReq *dto.OpenAIResponsesRequest
	switch req := info.Request.(type) {
	case *dto.OpenAIResponsesRequest:
		// 标准的 Responses 请求，直接使用
		responsesReq = req
	case *dto.OpenAIResponsesCompactionRequest:
		// 压缩请求，转换为标准 Responses 请求格式
		responsesReq = &dto.OpenAIResponsesRequest{
			Model:              req.Model,              // 模型名称
			Input:              req.Input,              // 输入内容
			Instructions:       req.Instructions,       // 系统指令
			PreviousResponseID: req.PreviousResponseID, // 上一次响应 ID（用于会话延续）
		}
	default:
		return types.NewErrorWithStatusCode(
			fmt.Errorf("invalid request type for Responses→Chat conversion: %T", info.Request),
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}

	// === Responses→Chat 诊断 dump：初始化缓冲，并在处理结束时（defer）写盘 ===
	// helper.BeginResponsesCompatDump(c, info)
	// defer helper.FlushResponsesCompatDump(c)
	// // [1] response→chat 前请求体：客户端发来的原始 Responses 请求
	// if rawReqBytes, mErr := common.Marshal(responsesReq); mErr == nil {
	// 	helper.DumpResponsesCompatSection(c, helper.ResponsesCompatDumpRequestBefore, rawReqBytes)
	// }

	// 远程压缩 v2 检测：codex 客户端（provider 名为 "OpenAI"）在输入末尾追加
	// {"type":"compaction_trigger"}，期望响应中恰好一个 {"type":"compaction"} output item。
	// chat 上游不理解该协议，此处标记状态并驱动后续摘要指令注入与响应合成。
	// 普通请求无 trigger，ResponsesCompaction 保持 nil，路径零影响。
	if triggerIndex, additionalToolsCount := relaycommon.DetectResponsesCompactionTrigger(responsesReq.Input); triggerIndex >= 0 {
		info.ResponsesCompaction = &relaycommon.ResponsesCompactionState{
			Triggered:             true,
			TriggerIndex:          triggerIndex,
			NeedSyntheticResponse: true,
		}
		logger.LogInfo(c, "responses compaction trigger detected")
		logger.LogDebug(c, "responses compaction trigger: trigger_index=%d additional_tools=%d model=%q", triggerIndex, additionalToolsCount, responsesReq.Model)
	}

	// 将 Responses 请求转换为 Chat Completions 请求。
	// 标准请求走 relaykit 转换；包含 Codex 扩展工具、压缩、媒体工具输出、
	// previous_response_id 等兼容语义的请求保留宿主兼容转换，避免丢失已有能力。
	var chatReq *dto.GeneralOpenAIRequest
	var toolCtx *relaycommon.ResponsesChatToolContext
	var err error
	useRelayKit := info.ResponsesCompaction == nil && !responsesChatRequestNeedsLegacyCompat(responsesReq)
	if useRelayKit {
		chatReq, err = service.OpenAIResponsesRequestToOpenAIChat(c, info, responsesReq)
		if err == nil {
			service.NormalizeResponsesChatToolOutputMessages(chatReq.Messages)
		}
	}
	if !useRelayKit || err != nil {
		useRelayKit = false
		chatReq, toolCtx, err = service.ResponsesRequestToChatCompletionsCompatRequestWithContext(responsesReq)
	}
	if err != nil {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("failed to convert responses request to chat request: %w", err),
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	// 把工具上下文挂到 RelayInfo，供响应阶段读取（仅 Responses→Chat 兼容路径使用）。
	if !useRelayKit && toolCtx != nil {
		info.ResponsesChatToolCtx = toolCtx
		service.SyncResponsesToolStateFromChatToolContext(info)
	}

	// 压缩请求的 chat 上游必须产出纯文本摘要：剥离全部工具相关字段与输出格式控制，
	// 防止模型返回 tool_call 或 schema 约束的 JSON 摘要（对齐 vekil normalizeCompactionRequestFields）。
	// 同时追加一条 user 摘要指令（而非覆盖 system/instructions，保留 codex base instructions）。
	if info.ResponsesCompaction != nil {
		chatReq.Tools = nil
		chatReq.ToolChoice = nil
		chatReq.ParallelTooCalls = nil
		chatReq.ResponseFormat = nil
		// 追加摘要指令：明确声明这不是用户请求，防止模型继续执行原任务。
		chatReq.Messages = append(chatReq.Messages, dto.Message{
			Role:    "user",
			Content: relaycommon.CompactionSummarizePrompt,
		})
	}

	// 保存原始的请求信息，以便在 defer 中恢复，避免影响后续处理
	savedRequest := info.Request                                       // 原始请求对象
	savedRelayMode := info.RelayMode                                   // 原始中继模式
	savedRequestURLPath := info.RequestURLPath                         // 原始请求路径
	savedForceRequestBodyConversion := info.ForceRequestBodyConversion // 原始请求体转换标记
	defer func() {
		// 恢复原始信息，防止 TextHelper 内部修改泄漏
		info.Request = savedRequest
		info.RelayMode = savedRelayMode
		info.RequestURLPath = savedRequestURLPath
		info.ForceRequestBodyConversion = savedForceRequestBodyConversion
	}()

	// 将中继信息切换为 Chat Completions 模式
	info.Request = chatReq                                                  // 替换为转换后的 Chat 请求
	info.RelayMode = relayconstant.RelayModeChatCompletions                 // 切换为 Chat Completions 中继模式
	info.RequestURLPath = ResponsesChatCompletionsPath(info.ChannelBaseUrl) // 修改请求路径为 Chat Completions 端点
	info.ForceRequestBodyConversion = true                                  // 强制使用转换后的请求体
	logger.LogDebug(c, "responses route converted to chat completions: channel_id=%d original_path=%q new_path=%q", info.ChannelId, savedRequestURLPath, info.RequestURLPath)

	// 委托给 TextHelper 以 Chat Completions 模式处理请求
	info.PreserveRelayKitMetaOnNextInit()
	return TextHelper(c, info)
}

// responsesChatRequestNeedsLegacyCompat reports whether a Responses→Chat
// request uses Codex-specific features that only the host compatibility
// converter models (stateful continuation, non-function tools, media inside
// tool output, compaction items). Plain chat-shaped requests use relaykit.
func responsesChatRequestNeedsLegacyCompat(req *dto.OpenAIResponsesRequest) bool {
	if req == nil {
		return false
	}
	if strings.TrimSpace(req.PreviousResponseID) != "" {
		return true
	}
	if len(req.Conversation) > 0 || len(req.Prompt) > 0 || len(req.ContextManagement) > 0 {
		return true
	}
	if len(req.Tools) > 0 {
		var tools []struct {
			Type string `json:"type"`
		}
		if err := common.Unmarshal(req.Tools, &tools); err != nil {
			return true
		}
		for _, tool := range tools {
			toolType := strings.TrimSpace(tool.Type)
			if toolType == "" || toolType == "function" {
				continue
			}
			return true
		}
	}
	if len(req.Input) == 0 {
		return false
	}
	raw := strings.TrimSpace(string(req.Input))
	if raw == "" || raw[0] != '[' {
		return false
	}
	var items []struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
		Output  json.RawMessage `json:"output"`
	}
	if err := common.Unmarshal(req.Input, &items); err != nil {
		return true
	}
	for _, item := range items {
		switch item.Type {
		case "", "message":
			if len(item.Content) == 0 {
				continue
			}
			content := strings.TrimSpace(string(item.Content))
			if len(content) == 0 || content[0] != '[' {
				continue
			}
			var parts []struct {
				Type string `json:"type"`
			}
			if err := common.Unmarshal(item.Content, &parts); err != nil {
				return true
			}
			for _, part := range parts {
				switch part.Type {
				case "", "input_text", "output_text", "text", "input_image":
				default:
					return true
				}
			}
		case "function_call", "function_call_output", "reasoning":
			// A tool output that carries non-text media (data URLs or media
			// part arrays) needs the host media extraction pass.
			if item.Type == "function_call_output" {
				output := strings.TrimSpace(string(item.Output))
				if len(output) > 0 && output[0] == '[' {
					return true
				}
			}
		default:
			return true
		}
	}
	return false
}
