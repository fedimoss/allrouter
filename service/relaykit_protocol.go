package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// Host <-> relaykit DTO bridges for the remaining protocol families (Gemini
// and OpenAI Responses). The host keeps its legacy root DTOs; relaykit is the
// single source of truth for cross-protocol semantics, so every conversion
// below marshals across the DTO boundary instead of duplicating logic.

func KitGeminiRequestFromHost(request *dto.GeminiChatRequest) (*kitdto.GeminiChatRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out kitdto.GeminiChatRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func HostGeminiRequestFromKit(request *kitdto.GeminiChatRequest) (*dto.GeminiChatRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out dto.GeminiChatRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func KitGeminiResponseFromHost(response *dto.GeminiChatResponse) (*kitdto.GeminiChatResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out kitdto.GeminiChatResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func HostGeminiResponseFromKit(response *kitdto.GeminiChatResponse) (*dto.GeminiChatResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out dto.GeminiChatResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func KitOpenAIChatRequestFromHost(request *dto.GeneralOpenAIRequest) (*kitdto.GeneralOpenAIRequest, error) {
	if request == nil {
		return nil, fmt.Errorf("request is nil")
	}
	var out kitdto.GeneralOpenAIRequest
	if err := relayKitBridgeJSON(request, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func KitOpenAIResponsesResponseFromHost(response *dto.OpenAIResponsesResponse) (*kitdto.OpenAIResponsesResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out kitdto.OpenAIResponsesResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func HostOpenAIResponsesResponseFromKit(response *kitdto.OpenAIResponsesResponse) (*dto.OpenAIResponsesResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out dto.OpenAIResponsesResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func KitOpenAIResponsesResponseFromJSON(data []byte) (*kitdto.OpenAIResponsesResponse, error) {
	var out kitdto.OpenAIResponsesResponse
	if err := common.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func KitResponsesStreamResponseFromJSON(data []byte) (*kitdto.ResponsesStreamResponse, error) {
	var out kitdto.ResponsesStreamResponse
	if err := common.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func KitResponsesStreamResponseFromHost(response *dto.ResponsesStreamResponse) (*kitdto.ResponsesStreamResponse, error) {
	if response == nil {
		return nil, nil
	}
	var out kitdto.ResponsesStreamResponse
	if err := relayKitBridgeJSON(response, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Claude request/responses already have bridges in relaykit_bridge.go. The
// helpers below expose the generic host -> kit -> host protocol conversions.

func GeminiRequestToClaudeMessages(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (*dto.ClaudeRequest, error) {
	kitRequest, err := KitGeminiRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatClaude, kitRequest)
	if err != nil {
		return nil, err
	}
	kitClaude, ok := result.Value.(*kitdto.ClaudeRequest)
	if !ok {
		return nil, fmt.Errorf("expected Anthropic Messages request, got %T", result.Value)
	}
	return HostClaudeRequestFromKit(kitClaude)
}

func OpenAIChatRequestToClaudeMessages(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (*dto.ClaudeRequest, error) {
	kitRequest, err := KitOpenAIChatRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatClaude, kitRequest)
	if err != nil {
		return nil, err
	}
	kitClaude, ok := result.Value.(*kitdto.ClaudeRequest)
	if !ok {
		return nil, fmt.Errorf("expected Anthropic Messages request, got %T", result.Value)
	}
	hostClaude, err := HostClaudeRequestFromKit(kitClaude)
	if err != nil {
		return nil, err
	}
	preserveOpenAIToClaudeCacheControl(request, hostClaude)
	return hostClaude, nil
}

func OpenAIChatRequestToGemini(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (*dto.GeminiChatRequest, error) {
	kitRequest, err := KitOpenAIChatRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatGemini, kitRequest)
	if err != nil {
		return nil, err
	}
	kitGemini, ok := result.Value.(*kitdto.GeminiChatRequest)
	if !ok {
		return nil, fmt.Errorf("expected Gemini generateContent request, got %T", result.Value)
	}
	return HostGeminiRequestFromKit(kitGemini)
}

func ClaudeRequestToGemini(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (*dto.GeminiChatRequest, error) {
	kitRequest, err := KitClaudeRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatGemini, kitRequest)
	if err != nil {
		return nil, err
	}
	kitGemini, ok := result.Value.(*kitdto.GeminiChatRequest)
	if !ok {
		return nil, fmt.Errorf("expected Gemini generateContent request, got %T", result.Value)
	}
	return HostGeminiRequestFromKit(kitGemini)
}

func OpenAIResponsesRequestToGemini(c *gin.Context, info *relaycommon.RelayInfo, request *dto.OpenAIResponsesRequest) (*dto.GeminiChatRequest, error) {
	kitRequest, err := KitResponsesRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatGemini, kitRequest)
	if err != nil {
		return nil, err
	}
	kitGemini, ok := result.Value.(*kitdto.GeminiChatRequest)
	if !ok {
		return nil, fmt.Errorf("expected Gemini generateContent request, got %T", result.Value)
	}
	return HostGeminiRequestFromKit(kitGemini)
}

func GeminiRequestToOpenAIChat(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (*dto.GeneralOpenAIRequest, error) {
	kitRequest, err := KitGeminiRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatOpenAI, kitRequest)
	if err != nil {
		return nil, err
	}
	kitOpenAI, ok := result.Value.(*kitdto.GeneralOpenAIRequest)
	if !ok {
		return nil, fmt.Errorf("expected OpenAI chat completions request, got %T", result.Value)
	}
	return HostGeneralOpenAIRequestFromKit(kitOpenAI)
}

func OpenAIChatRequestToOpenAIResponses(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (*dto.OpenAIResponsesRequest, error) {
	kitRequest, err := KitOpenAIChatRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatOpenAIResponses, kitRequest)
	if err != nil {
		return nil, err
	}
	kitResponses, ok := result.Value.(*kitdto.OpenAIResponsesRequest)
	if !ok {
		return nil, fmt.Errorf("expected OpenAI Responses request, got %T", result.Value)
	}
	return HostResponsesRequestFromKit(kitResponses)
}

func OpenAIResponsesRequestToOpenAIChat(c *gin.Context, info *relaycommon.RelayInfo, request *dto.OpenAIResponsesRequest) (*dto.GeneralOpenAIRequest, error) {
	kitRequest, err := KitResponsesRequestFromHost(request)
	if err != nil {
		return nil, err
	}
	result, err := RelayKitConvertRequest(c, info, kittypes.RelayFormatOpenAI, kitRequest)
	if err != nil {
		return nil, err
	}
	kitOpenAI, ok := result.Value.(*kitdto.GeneralOpenAIRequest)
	if !ok {
		return nil, fmt.Errorf("expected OpenAI chat completions request, got %T", result.Value)
	}
	return HostGeneralOpenAIRequestFromKit(kitOpenAI)
}

// Response conversion helpers. The host handlers only have root DTOs, so the
// kit result is bridged back to the matching root DTO (Responses stays in the
// kit DTO because the host Responses types do not model every output variant).

func ResponseClaudeToOpenAI(c *gin.Context, info *relaycommon.RelayInfo, response *dto.ClaudeResponse) (*dto.OpenAITextResponse, *dto.Usage, error) {
	kitResponse, err := KitClaudeResponseFromHost(response)
	if err != nil {
		return nil, nil, err
	}
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatOpenAI, kitResponse)
	if err != nil {
		return nil, nil, err
	}
	kitOpenAI, ok := result.Value.(*kitdto.OpenAITextResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected OpenAI chat response, got %T", result.Value)
	}
	hostOpenAI, err := HostOpenAITextResponseFromKit(kitOpenAI)
	if err != nil {
		return nil, nil, err
	}
	return hostOpenAI, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseClaudeToGemini(c *gin.Context, info *relaycommon.RelayInfo, response *dto.ClaudeResponse) (*dto.GeminiChatResponse, *dto.Usage, error) {
	kitResponse, err := KitClaudeResponseFromHost(response)
	if err != nil {
		return nil, nil, err
	}
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatGemini, kitResponse)
	if err != nil {
		return nil, nil, err
	}
	kitGemini, ok := result.Value.(*kitdto.GeminiChatResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected Gemini generateContent response, got %T", result.Value)
	}
	hostGemini, err := HostGeminiResponseFromKit(kitGemini)
	if err != nil {
		return nil, nil, err
	}
	return hostGemini, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseClaudeToResponses(c *gin.Context, info *relaycommon.RelayInfo, response *dto.ClaudeResponse) (*kitdto.OpenAIResponsesResponse, *dto.Usage, error) {
	kitResponse, err := KitClaudeResponseFromHost(response)
	if err != nil {
		return nil, nil, err
	}
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatOpenAIResponses, kitResponse)
	if err != nil {
		return nil, nil, err
	}
	kitResponses, ok := result.Value.(*kitdto.OpenAIResponsesResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected OpenAI Responses response, got %T", result.Value)
	}
	return kitResponses, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseGeminiToOpenAI(c *gin.Context, info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) (*dto.OpenAITextResponse, *dto.Usage, error) {
	kitResponse, err := KitGeminiResponseFromHost(response)
	if err != nil {
		return nil, nil, err
	}
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatOpenAI, kitResponse)
	if err != nil {
		return nil, nil, err
	}
	kitOpenAI, ok := result.Value.(*kitdto.OpenAITextResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected OpenAI chat response, got %T", result.Value)
	}
	hostOpenAI, err := HostOpenAITextResponseFromKit(kitOpenAI)
	if err != nil {
		return nil, nil, err
	}
	return hostOpenAI, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseGeminiToClaude(c *gin.Context, info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) (*dto.ClaudeResponse, *dto.Usage, error) {
	kitResponse, err := KitGeminiResponseFromHost(response)
	if err != nil {
		return nil, nil, err
	}
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatClaude, kitResponse)
	if err != nil {
		return nil, nil, err
	}
	kitClaude, ok := result.Value.(*kitdto.ClaudeResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected Anthropic Messages response, got %T", result.Value)
	}
	hostClaude, err := HostClaudeResponseFromKit(kitClaude)
	if err != nil {
		return nil, nil, err
	}
	return hostClaude, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseGeminiToResponses(c *gin.Context, info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) (*kitdto.OpenAIResponsesResponse, *dto.Usage, error) {
	kitResponse, err := KitGeminiResponseFromHost(response)
	if err != nil {
		return nil, nil, err
	}
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatOpenAIResponses, kitResponse)
	if err != nil {
		return nil, nil, err
	}
	kitResponses, ok := result.Value.(*kitdto.OpenAIResponsesResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected OpenAI Responses response, got %T", result.Value)
	}
	return kitResponses, HostUsageFromKitUsage(result.Usage), nil
}

// ResponseOpenAI2Gemini converts a Chat Completions response to Gemini using
// relaykit. It keeps the host's historical signature.
func ResponseOpenAI2Gemini(openAIResponse *dto.OpenAITextResponse, info *relaycommon.RelayInfo) *dto.GeminiChatResponse {
	if openAIResponse == nil {
		return nil
	}
	kitResponse, err := KitOpenAITextResponseFromHost(openAIResponse)
	if err != nil {
		return nil
	}
	result, err := RelayKitConvertResponse(nil, info, kittypes.RelayFormatGemini, kitResponse)
	if err != nil {
		return nil
	}
	kitGemini, ok := result.Value.(*kitdto.GeminiChatResponse)
	if !ok {
		return nil
	}
	hostGemini, err := HostGeminiResponseFromKit(kitGemini)
	if err != nil {
		return nil
	}
	return hostGemini
}

func ResponseOpenAIToResponses(c *gin.Context, info *relaycommon.RelayInfo, response *dto.OpenAITextResponse) (*kitdto.OpenAIResponsesResponse, *dto.Usage, error) {
	kitResponse, err := KitOpenAITextResponseFromHost(response)
	if err != nil {
		return nil, nil, err
	}
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatOpenAIResponses, kitResponse)
	if err != nil {
		return nil, nil, err
	}
	kitResponses, ok := result.Value.(*kitdto.OpenAIResponsesResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected OpenAI Responses response, got %T", result.Value)
	}
	return kitResponses, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseResponsesToOpenAI(c *gin.Context, info *relaycommon.RelayInfo, response *kitdto.OpenAIResponsesResponse) (*dto.OpenAITextResponse, *dto.Usage, error) {
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatOpenAI, response)
	if err != nil {
		return nil, nil, err
	}
	kitOpenAI, ok := result.Value.(*kitdto.OpenAITextResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected OpenAI chat response, got %T", result.Value)
	}
	hostOpenAI, err := HostOpenAITextResponseFromKit(kitOpenAI)
	if err != nil {
		return nil, nil, err
	}
	return hostOpenAI, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseResponsesToClaude(c *gin.Context, info *relaycommon.RelayInfo, response *kitdto.OpenAIResponsesResponse) (*dto.ClaudeResponse, *dto.Usage, error) {
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatClaude, response)
	if err != nil {
		return nil, nil, err
	}
	kitClaude, ok := result.Value.(*kitdto.ClaudeResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected Anthropic Messages response, got %T", result.Value)
	}
	hostClaude, err := HostClaudeResponseFromKit(kitClaude)
	if err != nil {
		return nil, nil, err
	}
	return hostClaude, HostUsageFromKitUsage(result.Usage), nil
}

func ResponseResponsesToGemini(c *gin.Context, info *relaycommon.RelayInfo, response *kitdto.OpenAIResponsesResponse) (*dto.GeminiChatResponse, *dto.Usage, error) {
	result, err := RelayKitConvertResponse(c, info, kittypes.RelayFormatGemini, response)
	if err != nil {
		return nil, nil, err
	}
	kitGemini, ok := result.Value.(*kitdto.GeminiChatResponse)
	if !ok {
		return nil, nil, fmt.Errorf("expected Gemini generateContent response, got %T", result.Value)
	}
	hostGemini, err := HostGeminiResponseFromKit(kitGemini)
	if err != nil {
		return nil, nil, err
	}
	return hostGemini, HostUsageFromKitUsage(result.Usage), nil
}

// RelayKitHostStreamChunk feeds a host stream DTO into a relaykit stream
// state. The returned values are relaykit DTO values; callers bridge them
// with HostChatCompletionsStreamResponseFromKit /
// HostClaudeResponseFromKit / HostGeminiResponseFromKit.
func RelayKitHostStreamChunk(c *gin.Context, info *relaycommon.RelayInfo, state *relayconvert.ResponseStreamState, hostResponse any) ([]relayconvert.ResponseResult, error) {
	if state == nil {
		return nil, fmt.Errorf("response stream state is required")
	}
	var kitResponse any
	var err error
	switch state.From {
	case kittypes.RelayFormatOpenAI:
		switch typed := hostResponse.(type) {
		case *kitdto.ChatCompletionsStreamResponse:
			kitResponse = typed
		case *dto.ChatCompletionsStreamResponse:
			kitResponse, err = KitChatCompletionsStreamResponseFromHost(typed)
		default:
			err = fmt.Errorf("unsupported OpenAI stream chunk %T", hostResponse)
		}
	case kittypes.RelayFormatClaude:
		switch typed := hostResponse.(type) {
		case *kitdto.ClaudeResponse:
			kitResponse = typed
		case *dto.ClaudeResponse:
			kitResponse, err = KitClaudeResponseFromHost(typed)
		default:
			err = fmt.Errorf("unsupported Claude stream chunk %T", hostResponse)
		}
	case kittypes.RelayFormatGemini:
		switch typed := hostResponse.(type) {
		case *kitdto.GeminiChatResponse:
			kitResponse = typed
		case *dto.GeminiChatResponse:
			kitResponse, err = KitGeminiResponseFromHost(typed)
		default:
			err = fmt.Errorf("unsupported Gemini stream chunk %T", hostResponse)
		}
	case kittypes.RelayFormatOpenAIResponses:
		switch typed := hostResponse.(type) {
		case *kitdto.ResponsesStreamResponse:
			kitResponse = typed
		case *dto.ResponsesStreamResponse:
			kitResponse, err = KitResponsesStreamResponseFromHost(typed)
		default:
			err = fmt.Errorf("unsupported Responses stream chunk %T", hostResponse)
		}
	default:
		err = fmt.Errorf("unsupported source relay format %q", state.From)
	}
	if err != nil {
		return nil, err
	}
	return RelayKitConvertStreamChunk(c, info, state, kitResponse)
}

// RelayKitStreamEventPayload returns the relaykit Responses stream event
// payload (kit DTO) from a conversion result.
func RelayKitStreamEventPayload(value any) (*kitdto.ResponsesStreamResponse, string, bool) {
	switch event := value.(type) {
	case relayconvert.ChatToResponsesStreamEvent:
		payload := event.Payload
		return &payload, event.Type, true
	case *relayconvert.ChatToResponsesStreamEvent:
		if event == nil {
			return nil, "", false
		}
		payload := event.Payload
		return &payload, event.Type, true
	default:
		return nil, "", false
	}
}

// RelayKitStreamState returns a request-scoped relaykit stream state, creating
// it on first use. Retries reset RelayKitMeta, so stale state never leaks.
func RelayKitStreamState(info *relaycommon.RelayInfo, key string, from, to kittypes.RelayFormat, options relayconvert.ResponseStreamOptions) (*relayconvert.ResponseStreamState, error) {
	if info == nil {
		return RelayKitNewResponseStreamState(from, to, options)
	}
	meta := info.KitMeta()
	if existing, ok := meta.StreamState(key).(*relayconvert.ResponseStreamState); ok && existing != nil {
		return existing, nil
	}
	state, err := RelayKitNewResponseStreamState(from, to, options)
	if err != nil {
		return nil, err
	}
	meta.SetStreamState(key, state)
	return state, nil
}

// StreamResponseOpenAI2Gemini converts one Chat stream chunk to a Gemini chunk
// with relaykit state. It is kept for callers that still expect a single
// chunk; multi-result chunks should use RelayKitHostStreamChunk directly.
func StreamResponseOpenAI2Gemini(openAIResponse *dto.ChatCompletionsStreamResponse, info *relaycommon.RelayInfo) *dto.GeminiChatResponse {
	if openAIResponse == nil || info == nil {
		return nil
	}
	state, err := RelayKitStreamState(info, "openai_to_gemini", kittypes.RelayFormatOpenAI, kittypes.RelayFormatGemini, relayconvert.ResponseStreamOptions{
		ID:      openAIResponse.Id,
		Model:   openAIResponse.Model,
		Created: openAIResponse.Created,
	})
	if err != nil {
		return nil
	}
	results, err := RelayKitHostStreamChunk(nil, info, state, openAIResponse)
	if err != nil {
		return nil
	}
	for _, result := range results {
		switch value := result.Value.(type) {
		case *kitdto.GeminiChatResponse:
			if value == nil {
				continue
			}
			host, convErr := HostGeminiResponseFromKit(value)
			if convErr == nil && host != nil {
				return host
			}
		case kitdto.GeminiChatResponse:
			host, convErr := HostGeminiResponseFromKit(&value)
			if convErr == nil && host != nil {
				return host
			}
		}
	}
	return nil
}

// SyncResponsesToolStateFromChatToolContext mirrors the legacy Responses→Chat
// tool context into relaykit's ResponsesToolState so relaykit response
// conversion restores custom_tool_call and namespaced function_call items.
func SyncResponsesToolStateFromChatToolContext(info *relaycommon.RelayInfo) {
	if info == nil || info.ResponsesChatToolCtx == nil || info.ResponsesChatToolCtx.IsEmpty() {
		return
	}
	state := &convmeta.ResponsesToolState{}
	for chatName, spec := range info.ResponsesChatToolCtx.ChatNameToSpec {
		if spec == nil || chatName == "" {
			continue
		}
		switch spec.Kind {
		case relaycommon.ResponsesChatToolKindCustom:
			if state.CustomToolNames == nil {
				state.CustomToolNames = make(map[string]struct{})
			}
			state.CustomToolNames[chatName] = struct{}{}
		case relaycommon.ResponsesChatToolKindNamespace:
			if state.Namespaces == nil {
				state.Namespaces = make(map[string]string)
			}
			state.Namespaces[chatName] = spec.Namespace
		}
	}
	if len(state.CustomToolNames) > 0 || len(state.Namespaces) > 0 {
		info.KitMeta().SetResponsesToolState(state)
	}
}

// preserveOpenAIToClaudeCacheControl restores cache_control declarations from
// the source Chat request that relaykit's OpenAI-to-Claude request converter
// does not carry over (system parts, tool definitions, and text content parts).
func preserveOpenAIToClaudeCacheControl(source *dto.GeneralOpenAIRequest, target *dto.ClaudeRequest) {
	if source == nil || target == nil {
		return
	}
	systemCache := make(map[string]json.RawMessage)
	partCache := make(map[string]json.RawMessage)
	for _, message := range source.Messages {
		if message.IsStringContent() {
			continue
		}
		isSystem := message.Role == "system" || message.Role == "developer"
		for _, part := range message.ParseContent() {
			if len(part.CacheControl) == 0 {
				continue
			}
			if part.Type == "text" && part.Text != "" {
				if isSystem {
					systemCache[part.Text] = part.CacheControl
				} else {
					partCache[part.Text] = part.CacheControl
				}
			}
		}
	}
	toolCache := make(map[string]json.RawMessage)
	for _, tool := range source.Tools {
		name := strings.TrimSpace(tool.Function.Name)
		if name != "" && len(tool.CacheControl) > 0 {
			toolCache[name] = tool.CacheControl
		}
	}
	if len(systemCache) == 0 && len(partCache) == 0 && len(toolCache) == 0 {
		return
	}

	targetData, err := common.Marshal(target)
	if err != nil {
		return
	}
	var targetMap map[string]json.RawMessage
	if err := common.Unmarshal(targetData, &targetMap); err != nil {
		return
	}
	changed := false

	if len(toolCache) > 0 {
		if rawTools := targetMap["tools"]; len(rawTools) > 0 {
			var tools []map[string]json.RawMessage
			if err := common.Unmarshal(rawTools, &tools); err == nil {
				toolsChanged := false
				for _, tool := range tools {
					name := rawString(tool["name"])
					if cacheControl, ok := toolCache[name]; ok && len(tool["cache_control"]) == 0 {
						tool["cache_control"] = cacheControl
						toolsChanged = true
					}
				}
				if toolsChanged {
					if encoded, err := common.Marshal(tools); err == nil {
						targetMap["tools"] = encoded
						changed = true
					}
				}
			}
		}
	}

	if len(systemCache) > 0 {
		if rawSystem := targetMap["system"]; len(rawSystem) > 0 {
			var system []map[string]json.RawMessage
			if err := common.Unmarshal(rawSystem, &system); err == nil {
				systemChanged := false
				for _, block := range system {
					text := rawString(block["text"])
					if cacheControl, ok := systemCache[text]; ok && len(block["cache_control"]) == 0 {
						block["cache_control"] = cacheControl
						systemChanged = true
					}
				}
				if systemChanged {
					if encoded, err := common.Marshal(system); err == nil {
						targetMap["system"] = encoded
						changed = true
					}
				}
			}
		}
	}

	if len(partCache) > 0 {
		if rawMessages := targetMap["messages"]; len(rawMessages) > 0 {
			var messages []map[string]json.RawMessage
			if err := common.Unmarshal(rawMessages, &messages); err == nil {
				messagesChanged := false
				for _, message := range messages {
					rawContent := message["content"]
					if len(rawContent) == 0 || rawContent[0] != '[' {
						continue
					}
					var blocks []map[string]json.RawMessage
					if err := common.Unmarshal(rawContent, &blocks); err != nil {
						continue
					}
					blockChanged := false
					for _, block := range blocks {
						text := rawString(block["text"])
						if cacheControl, ok := partCache[text]; ok && len(block["cache_control"]) == 0 {
							block["cache_control"] = cacheControl
							blockChanged = true
						}
					}
					if blockChanged {
						if encoded, err := common.Marshal(blocks); err == nil {
							message["content"] = encoded
							messagesChanged = true
						}
					}
				}
				if messagesChanged {
					if encoded, err := common.Marshal(messages); err == nil {
						targetMap["messages"] = encoded
						changed = true
					}
				}
			}
		}
	}

	if !changed {
		return
	}
	updated, err := common.Marshal(targetMap)
	if err != nil {
		return
	}
	var out dto.ClaudeRequest
	if err := common.Unmarshal(updated, &out); err == nil {
		*target = out
	}
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value string
	if err := common.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}
