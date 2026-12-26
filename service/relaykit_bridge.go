package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func init() {
	relayconvert.SetMediaResolver(relayconvert.MediaResolver{
		// relayconvert is gin-free; recover the gin context when the caller
		// passed one so file caching/cleanup keeps working.
		GetBase64Data: func(ctx context.Context, source kittypes.FileSource, reason ...string) (string, string, error) {
			ginCtx, _ := ctx.(*gin.Context)
			return GetBase64Data(ginCtx, relayKitFileSourceToHost(source), reason...)
		},
		DecodeBase64FileData: DecodeBase64FileData,
	})
}

// relayKitFileSourceToHost converts the relaykit FileSource interface into the
// host types.FileSource implementation used by the file service.
func relayKitFileSourceToHost(source kittypes.FileSource) types.FileSource {
	if source == nil {
		return nil
	}
	switch typed := source.(type) {
	case *kittypes.URLSource:
		return types.NewURLFileSource(typed.URL)
	case *kittypes.Base64Source:
		return types.NewBase64FileSource(typed.Base64Data, typed.MimeType)
	}
	if source.IsURL() {
		return types.NewURLFileSource(source.GetRawData())
	}
	return types.NewFileSourceFromData(source.GetRawData(), "")
}

func relayKitContext(c *gin.Context) context.Context {
	if c != nil {
		return c
	}
	return context.Background()
}

// RelayKitMetaOf returns the relaykit conversion context for the request.
// A nil RelayInfo yields a nil receiver whose methods are all safe to call.
func RelayKitMetaOf(info *relaycommon.RelayInfo) convmeta.Meta {
	if info == nil {
		return (*relaycommon.RelayKitMeta)(nil)
	}
	return info.KitMeta()
}

func relayKitBridgeJSON(from any, to any) error {
	data, err := common.Marshal(from)
	if err != nil {
		return err
	}
	return common.Unmarshal(data, to)
}

// RelayKitConvertRequest runs relayconvert.ConvertRequest against this host's
// RelayInfo and records the request conversion chain on success.
func RelayKitConvertRequest(c *gin.Context, info *relaycommon.RelayInfo, target kittypes.RelayFormat, request any) (*relayconvert.RequestResult, error) {
	return relayconvert.ConvertRequest(relayKitContext(c), RelayKitMetaOf(info), target, request)
}

// RelayKitConvertRequestByID runs a specific registered request converter.
func RelayKitConvertRequestByID(c *gin.Context, info *relaycommon.RelayInfo, converter string, request any) (*relayconvert.RequestResult, error) {
	return relayconvert.ConvertRequestByID(relayKitContext(c), RelayKitMetaOf(info), converter, request)
}

// RelayKitConvertResponse converts a response DTO to target with relaykit.
func RelayKitConvertResponse(c *gin.Context, info *relaycommon.RelayInfo, target kittypes.RelayFormat, response any) (*relayconvert.ResponseResult, error) {
	return relayconvert.ConvertResponse(relayKitContext(c), RelayKitMetaOf(info), target, response)
}

// RelayKitNewResponseStreamState creates the stateful stream converter.
func RelayKitNewResponseStreamState(from kittypes.RelayFormat, target kittypes.RelayFormat, options relayconvert.ResponseStreamOptions) (*relayconvert.ResponseStreamState, error) {
	return relayconvert.NewResponseStreamState(from, target, options)
}

// RelayKitConvertStreamChunk feeds one upstream stream event into the stateful
// converter.
func RelayKitConvertStreamChunk(c *gin.Context, info *relaycommon.RelayInfo, state *relayconvert.ResponseStreamState, response any) ([]relayconvert.ResponseResult, error) {
	return relayconvert.ConvertStreamResponseChunk(relayKitContext(c), RelayKitMetaOf(info), state, response)
}

// RelayKitFinalizeStream flushes pending terminal events from the converter.
func RelayKitFinalizeStream(c *gin.Context, info *relaycommon.RelayInfo, state *relayconvert.ResponseStreamState) ([]relayconvert.ResponseResult, error) {
	return relayconvert.FinalizeStreamResponse(relayKitContext(c), RelayKitMetaOf(info), state)
}

// RelayKitFailResponsesStream emits protocol-native error events when a
// Claude/OpenAI stream fails after output reached the client.
func RelayKitFailResponsesStream(c *gin.Context, info *relaycommon.RelayInfo, state *relayconvert.ResponseStreamState, err error) ([]relayconvert.ResponseResult, bool) {
	message := err.Error()
	return state.FailResponsesStream("server_error", message, "")
}

// KitResponsesRequestFromHost bridges the host OpenAIResponsesRequest DTO into
// the relaykit DTO.
func KitResponsesRequestFromHost(request *dto.OpenAIResponsesRequest) (*kitdto.OpenAIResponsesRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out kitdto.OpenAIResponsesRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostResponsesRequestFromKit bridges a relaykit Responses request into the
// host DTO.
func HostResponsesRequestFromKit(request *kitdto.OpenAIResponsesRequest) (*dto.OpenAIResponsesRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out dto.OpenAIResponsesRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ResponsesRequestToClaudeMessages converts a Responses API request to an
// Anthropic Messages request using relaykit's direct converter.
func ResponsesRequestToClaudeMessages(c *gin.Context, info *relaycommon.RelayInfo, request *dto.OpenAIResponsesRequest) (*dto.ClaudeRequest, error) {
	kitRequest, err := KitResponsesRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatClaude, kitRequest)
	if err != nil {
		return nil, err
	}
	kitClaudeRequest, ok := result.Value.(*kitdto.ClaudeRequest)
	if !ok {
		return nil, fmt.Errorf("expected Anthropic Messages request, got %T", result.Value)
	}
	var out dto.ClaudeRequest
	if err := relayKitBridgeJSON(kitClaudeRequest, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ClaudeMessagesToOpenAIChatRequest converts an Anthropic Messages request to
// an OpenAI Chat Completions request using relaykit's converter.
func ClaudeMessagesToOpenAIChatRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ClaudeRequest) (*dto.GeneralOpenAIRequest, error) {
	kitRequest, err := KitClaudeRequestFromHost(&request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatOpenAI, kitRequest)
	if err != nil {
		return nil, err
	}
	kitOpenAIRequest, ok := result.Value.(*kitdto.GeneralOpenAIRequest)
	if !ok {
		return nil, fmt.Errorf("expected OpenAI chat completions request, got %T", result.Value)
	}
	return HostGeneralOpenAIRequestFromKit(kitOpenAIRequest)
}

// KitClaudeRequestFromHost bridges the host ClaudeRequest DTO into relaykit.
func KitClaudeRequestFromHost(request *dto.ClaudeRequest) (*kitdto.ClaudeRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out kitdto.ClaudeRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostClaudeRequestFromKit bridges a relaykit ClaudeRequest into the host DTO.
func HostClaudeRequestFromKit(request *kitdto.ClaudeRequest) (*dto.ClaudeRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out dto.ClaudeRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostGeneralOpenAIRequestFromKit bridges a relaykit Chat Completions request
// into the host DTO.
func HostGeneralOpenAIRequestFromKit(request *kitdto.GeneralOpenAIRequest) (*dto.GeneralOpenAIRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out dto.GeneralOpenAIRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// KitChatCompletionsStreamResponseFromHost bridges a host Chat chunk.
func KitChatCompletionsStreamResponseFromHost(response *dto.ChatCompletionsStreamResponse) (*kitdto.ChatCompletionsStreamResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out kitdto.ChatCompletionsStreamResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostChatCompletionsStreamResponseFromKit bridges a relaykit Chat chunk.
func HostChatCompletionsStreamResponseFromKit(response *kitdto.ChatCompletionsStreamResponse) (*dto.ChatCompletionsStreamResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out dto.ChatCompletionsStreamResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// KitOpenAITextResponseFromHost bridges a host non-stream Chat response.
func KitOpenAITextResponseFromHost(response *dto.OpenAITextResponse) (*kitdto.OpenAITextResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out kitdto.OpenAITextResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostOpenAITextResponseFromKit bridges a relaykit non-stream Chat response.
func HostOpenAITextResponseFromKit(response *kitdto.OpenAITextResponse) (*dto.OpenAITextResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out dto.OpenAITextResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// KitClaudeResponseFromJSON parses upstream Claude JSON with relaykit DTOs.
func KitClaudeResponseFromJSON(data []byte) (*kitdto.ClaudeResponse, error) {
	var out kitdto.ClaudeResponse
	if err := common.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostClaudeResponseFromKit bridges a relaykit Claude response to the host DTO.
func HostClaudeResponseFromKit(response *kitdto.ClaudeResponse) (*dto.ClaudeResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out dto.ClaudeResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// KitClaudeResponseFromHost bridges a host Claude response to relaykit.
func KitClaudeResponseFromHost(response *dto.ClaudeResponse) (*kitdto.ClaudeResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out kitdto.ClaudeResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostUsageFromKitUsage bridges relaykit Usage to the host Usage DTO.
func HostUsageFromKitUsage(usage *kitdto.Usage) *dto.Usage {
	if usage == nil {
		return nil
	}
	var out dto.Usage
	if err := relayKitBridgeJSON(usage, &out); err != nil {
		return &dto.Usage{}
	}
	return &out
}

// KitUsageFromHostUsage bridges a host Usage DTO to relaykit.
func KitUsageFromHostUsage(usage *dto.Usage) *kitdto.Usage {
	if usage == nil {
		return nil
	}
	var out kitdto.Usage
	if err := relayKitBridgeJSON(usage, &out); err != nil {
		return &kitdto.Usage{}
	}
	return &out
}

// ClaudeToOpenAIRequest converts an Anthropic Messages request into an OpenAI
// Chat Completions request using relaykit, then re-applies the host's
// DeepSeek-specific thinking conventions.
func ClaudeToOpenAIRequest(claudeRequest dto.ClaudeRequest, info *relaycommon.RelayInfo) (*dto.GeneralOpenAIRequest, error) {
	openAIRequest, err := ClaudeMessagesToOpenAIChatRequest(nil, info, claudeRequest)
	if err != nil {
		return nil, err
	}
	if err := applyClaudeToChatHostCustomizations(&claudeRequest, info, openAIRequest); err != nil {
		return nil, err
	}
	return openAIRequest, nil
}

func applyClaudeToChatHostCustomizations(claudeRequest *dto.ClaudeRequest, info *relaycommon.RelayInfo, openAIRequest *dto.GeneralOpenAIRequest) error {
	if claudeRequest == nil || info == nil || info.ChannelMeta == nil {
		return nil
	}
	if info.ChannelType == constant.ChannelTypeOpenRouter {
		// relaykit already wrote the OpenRouter reasoning object (and verbosity)
		// when the OpenRouter dialect is enabled.
		return nil
	}
	if relaycommon.UsesDeepSeekFlashChatThinking(info.ChannelType, claudeRequest.Model) {
		if err := convertDeepSeekFlashMessagesThinking(claudeRequest, openAIRequest); err != nil {
			return err
		}
		// Disabling thinking takes precedence over any effort relaykit derived
		// from the Claude request.
		if claudeRequest.Thinking != nil && claudeRequest.Thinking.Type == "disabled" {
			openAIRequest.ReasoningEffort = ""
		}
		info.ReasoningEffort = openAIRequest.ReasoningEffort
		return nil
	}
	if isDeepSeekV4MessagesChatHost(info, claudeRequest.Model) {
		// DeepSeek V4/V4.1 Messages→Chat maps the thinking switch in the
		// OpenAI adaptor instead of generic reasoning_effort.
		openAIRequest.ReasoningEffort = ""
	}
	return nil
}

func isDeepSeekV4MessagesChatHost(info *relaycommon.RelayInfo, model string) bool {
	if info == nil || info.ChannelMeta == nil || info.RelayFormat != types.RelayFormatClaude {
		return false
	}
	switch info.ApiType {
	case constant.APITypeOpenAI, constant.APITypeResponsesChat:
	default:
		return false
	}
	upstreamModel := strings.ToLower(info.UpstreamModelName)
	if upstreamModel == "" {
		upstreamModel = strings.ToLower(model)
	}
	return strings.HasPrefix(upstreamModel, "deepseek-v4-") || strings.HasPrefix(upstreamModel, "deepseek-v4.1-")
}

// StreamResponseOpenAI2Claude converts one upstream Chat Completions stream
// chunk into Anthropic Messages stream events. The DeepSeek Messages path keeps
// the legacy deferred-finalize conversion because it relies on custom usage
// ordering; every other path uses relaykit.
func StreamResponseOpenAI2Claude(openAIResponse *dto.ChatCompletionsStreamResponse, info *relaycommon.RelayInfo, deferFinish bool) []*dto.ClaudeResponse {
	if openAIResponse == nil || info == nil {
		return nil
	}
	if deferFinish {
		return streamResponseOpenAI2ClaudeLegacy(openAIResponse, info, deferFinish)
	}
	kitChunk, err := KitChatCompletionsStreamResponseFromHost(openAIResponse)
	if err != nil {
		return streamResponseOpenAI2ClaudeLegacy(openAIResponse, info, deferFinish)
	}
	result, err := relayconvert.ConvertStreamResponse(nil, RelayKitMetaOf(info), kittypes.RelayFormatClaude, kitChunk)
	if err != nil {
		return streamResponseOpenAI2ClaudeLegacy(openAIResponse, info, deferFinish)
	}
	kitResponses, ok := result.Value.([]*kitdto.ClaudeResponse)
	if !ok {
		return streamResponseOpenAI2ClaudeLegacy(openAIResponse, info, deferFinish)
	}
	hostResponses := make([]*dto.ClaudeResponse, 0, len(kitResponses))
	for _, kitResponse := range kitResponses {
		if kitResponse == nil {
			continue
		}
		hostResponse, err := HostClaudeResponseFromKit(kitResponse)
		if err != nil {
			continue
		}
		fillClaudeReasoningTokensFromChatUsage(hostResponse, openAIResponse.Usage)
		hostResponses = append(hostResponses, hostResponse)
	}
	return hostResponses
}

// StreamResponseOpenAI2ClaudeLegacy exposes the host DeepSeek-specific stream
// converter for callers that must finish a deferred DeepSeek stream.
func StreamResponseOpenAI2ClaudeLegacy(openAIResponse *dto.ChatCompletionsStreamResponse, info *relaycommon.RelayInfo, deferFinish bool) []*dto.ClaudeResponse {
	return streamResponseOpenAI2ClaudeLegacy(openAIResponse, info, deferFinish)
}

// FinalizeStreamOpenAI2Claude flushes the terminal Claude stream events for a
// relaykit Chat→Claude conversion that ended without an explicit final usage
// frame.
func FinalizeStreamOpenAI2Claude(info *relaycommon.RelayInfo, usage *dto.Usage) []*dto.ClaudeResponse {
	if info == nil {
		return nil
	}
	meta := info.KitMeta()
	state := meta.EnsureClaudeConvertInfo()
	if state == nil {
		return nil
	}
	if usage != nil && ValidUsage(usage) {
		kitUsage := KitUsageFromHostUsage(usage)
		if state.Usage == nil {
			state.Usage = kitUsage
		} else {
			state.Usage = kitdto.MergeUsageNonZero(state.Usage, kitUsage)
		}
	}
	// relaykit only starts a message when content or a finish reason arrives.
	// For an empty completion, feed a synthetic terminal chunk so the client
	// still receives message_start/message_delta/message_stop.
	if !state.MessageStarted && state.Usage != nil {
		synthetic := &kitdto.ChatCompletionsStreamResponse{
			Id:    state.MessageID,
			Model: state.MessageModel,
			Usage: state.Usage,
		}
		finishReason := "stop"
		synthetic.Choices = append(synthetic.Choices, kitdto.ChatCompletionsStreamResponseChoice{
			FinishReason: &finishReason,
		})
		result, err := relayconvert.ConvertStreamResponse(nil, meta, kittypes.RelayFormatClaude, synthetic)
		if err == nil {
			if kitResponses, ok := result.Value.([]*kitdto.ClaudeResponse); ok {
				hostResponses := make([]*dto.ClaudeResponse, 0, len(kitResponses))
				for _, kitResponse := range kitResponses {
					hostResponse, convErr := HostClaudeResponseFromKit(kitResponse)
					if convErr != nil {
						continue
					}
					fillClaudeReasoningTokensFromChatUsage(hostResponse, usage)
					hostResponses = append(hostResponses, hostResponse)
				}
				return hostResponses
			}
		}
	}
	if state.Done || !state.MessageStarted {
		return nil
	}
	kitResponses := relayconvert.FinalizeStreamResponseOpenAI2Claude(meta)
	hostResponses := make([]*dto.ClaudeResponse, 0, len(kitResponses))
	for _, kitResponse := range kitResponses {
		hostResponse, err := HostClaudeResponseFromKit(kitResponse)
		if err != nil {
			continue
		}
		fillClaudeReasoningTokensFromChatUsage(hostResponse, usage)
		hostResponses = append(hostResponses, hostResponse)
	}
	return hostResponses
}

// ResponseOpenAI2Claude converts a non-stream Chat Completions response into
// an Anthropic Messages response using relaykit.
func ResponseOpenAI2Claude(openAIResponse *dto.OpenAITextResponse, info *relaycommon.RelayInfo) *dto.ClaudeResponse {
	if openAIResponse == nil {
		return nil
	}
	kitResponse, err := KitOpenAITextResponseFromHost(openAIResponse)
	if err == nil {
		result, convertErr := relayconvert.ConvertResponse(nil, RelayKitMetaOf(info), kittypes.RelayFormatClaude, kitResponse)
		if convertErr == nil {
			if kitClaudeResponse, ok := result.Value.(*kitdto.ClaudeResponse); ok {
				claudeResponse, bridgeErr := HostClaudeResponseFromKit(kitClaudeResponse)
				if bridgeErr == nil {
					fillClaudeReasoningTokensFromChatUsage(claudeResponse, &openAIResponse.Usage)
					applyMatchedClaudeStopSequence(claudeResponse, openAIResponse, info)
					return claudeResponse
				}
			}
		}
	}
	return responseOpenAI2ClaudeLegacy(openAIResponse, info)
}

func fillClaudeReasoningTokensFromChatUsage(claudeResponse *dto.ClaudeResponse, chatUsage *dto.Usage) {
	if claudeResponse == nil || claudeResponse.Usage == nil || chatUsage == nil {
		return
	}
	reasoningTokens := chatUsage.CompletionTokenDetails.ReasoningTokens
	if reasoningTokens < 0 {
		reasoningTokens = 0
	}
	if reasoningTokens > 0 && claudeResponse.Usage.ReasoningTokens == 0 {
		claudeResponse.Usage.ReasoningTokens = reasoningTokens
	}
}

func applyMatchedClaudeStopSequence(claudeResponse *dto.ClaudeResponse, openAIResponse *dto.OpenAITextResponse, info *relaycommon.RelayInfo) {
	if claudeResponse == nil || openAIResponse == nil {
		return
	}
	var matchedStopSequence string
	for _, choice := range openAIResponse.Choices {
		if choice.FinishReason != "stop" {
			continue
		}
		if matchedStop, ok := matchedClaudeStopSequence(choice.MatchedStop, openAIResponse.MatchedStop, info); ok {
			matchedStopSequence = matchedStop
		}
	}
	if matchedStopSequence != "" {
		claudeResponse.StopReason = "stop_sequence"
		claudeResponse.StopSequence = common.GetPointer(matchedStopSequence)
	}
}
