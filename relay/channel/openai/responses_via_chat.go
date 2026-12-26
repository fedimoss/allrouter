package openai

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func responsesMaxOutputTokens(info *relaycommon.RelayInfo) int {
	if info == nil {
		return 0
	}
	switch request := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		return common.SafeIntFromUint(request.GetMaxTokens())
	case *dto.OpenAIResponsesRequest:
		if request.MaxOutputTokens != nil {
			return common.SafeIntFromUint(*request.MaxOutputTokens)
		}
	}
	return 0
}

// OaiChatToResponsesHandler converts a non-stream Chat Completions response
// into an OpenAI Responses response using relaykit.
func OaiChatToResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, chatResp *dto.OpenAITextResponse) (*dto.Usage, *types.NewAPIError) {
	if chatResp == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	kitResp, err := service.KitOpenAITextResponseFromHost(chatResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if kitResp.Id == "" {
		kitResp.Id = helper.GetResponseID(c)
	}

	result, err := service.RelayKitConvertResponse(c, info, kittypes.RelayFormatOpenAIResponses, kitResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	responsesResp, ok := result.Value.(*kitdto.OpenAIResponsesResponse)
	if !ok {
		return nil, types.NewOpenAIError(fmt.Errorf("expected OpenAI Responses response, got %T", result.Value), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	if maxTokens := responsesMaxOutputTokens(info); maxTokens > 0 {
		responsesResp.MaxOutputTokens = maxTokens
	}

	usage := service.HostUsageFromKitUsage(result.Usage)
	if usage == nil {
		usage = &chatResp.Usage
	}
	if usage.TotalTokens == 0 && (chatResp.Usage.PromptTokens != 0 || chatResp.Usage.CompletionTokens != 0) {
		*usage = chatResp.Usage
	}

	text := ""
	reasoningText := ""
	if len(chatResp.Choices) > 0 {
		text = chatResp.Choices[0].Message.StringContent()
		reasoningText = chatResp.Choices[0].Message.GetReasoningContent()
	}
	service.SetModelContentAuditResponseText(c, text)
	service.SetModelContentAuditReasoningText(c, reasoningText)

	if info != nil && info.RelayFormat == types.RelayFormatOpenAIResponses {
		if hostResp, bridgeErr := service.HostOpenAIResponsesResponseFromKit(responsesResp); bridgeErr == nil && hostResp != nil {
			service.RememberResponsesChatToolHistory(hostResp.ID, hostResp.Output)
		}
	}

	responseBody, err := common.Marshal(responsesResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}
	service.IOCopyBytesGracefully(c, nil, responseBody)
	return usage, nil
}

type chatToResponsesStreamWriter struct {
	started    bool
	sentOutput bool
}

func (w *chatToResponsesStreamWriter) sendEvent(c *gin.Context, event relayconvert.ChatToResponsesStreamEvent) bool {
	payload := event.Payload
	payload.Type = event.Type
	data, err := common.Marshal(payload)
	if err != nil {
		return false
	}
	helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: event.Type}, string(data))
	w.started = true
	if payload.Delta != "" {
		w.sentOutput = true
	}
	if item := payload.Item; event.Type == "response.output_item.added" && item != nil && item.Type != "message" && item.Type != "reasoning" {
		w.sentOutput = true
	}
	return true
}

func (w *chatToResponsesStreamWriter) sendResults(c *gin.Context, results []relayconvert.ResponseResult) bool {
	for _, result := range results {
		switch event := result.Value.(type) {
		case relayconvert.ChatToResponsesStreamEvent:
			if !w.sendEvent(c, event) {
				return false
			}
		case *relayconvert.ChatToResponsesStreamEvent:
			if event != nil && !w.sendEvent(c, *event) {
				return false
			}
		}
	}
	return true
}

// OaiChatToResponsesStreamHandler converts a Chat Completions SSE stream into
// OpenAI Responses events using relaykit's stateful converter.
func OaiChatToResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	responseID := helper.GetResponseID(c)
	created := time.Now().Unix()
	state, err := service.RelayKitNewResponseStreamState(kittypes.RelayFormatOpenAI, kittypes.RelayFormatOpenAIResponses, relayconvert.ResponseStreamOptions{
		ID:                 responseID,
		Model:              info.UpstreamModelName,
		Created:            created,
		EmitSequenceNumber: true,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	writer := &chatToResponsesStreamWriter{}
	var streamErr *types.NewAPIError
	var auditText, auditReasoning strings.Builder

	failResponsesStream := func(streamError error) {
		if results, handled := service.RelayKitFailResponsesStream(c, info, state, streamError); handled {
			writer.sendResults(c, results)
		}
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if streamErr != nil {
			sr.Stop(streamErr)
			return
		}

		var errorResp dto.OpenAITextResponse
		if err := common.UnmarshalJsonStr(data, &errorResp); err == nil {
			if oaiErr := errorResp.GetOpenAIError(); oaiErr != nil && oaiErr.Type != "" {
				streamErr = types.WithOpenAIError(*oaiErr, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
				failResponsesStream(streamErr)
				sr.Stop(streamErr)
				return
			}
		}

		var chunk dto.ChatCompletionsStreamResponse
		if err := common.UnmarshalJsonStr(data, &chunk); err != nil {
			logger.LogError(c, "failed to unmarshal chat stream response: "+err.Error())
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			failResponsesStream(streamErr)
			sr.Stop(streamErr)
			return
		}
		for _, choice := range chunk.Choices {
			if delta := choice.Delta.GetContentString(); delta != "" {
				auditText.WriteString(delta)
			}
			if delta := choice.Delta.GetReasoningContent(); delta != "" {
				auditReasoning.WriteString(delta)
			}
			for _, tool := range choice.Delta.ToolCalls {
				auditText.WriteString(tool.Function.Name)
				auditText.WriteString(tool.Function.Arguments)
			}
		}

		results, convertErr := service.RelayKitHostStreamChunk(c, info, state, &chunk)
		if convertErr != nil {
			streamErr = types.NewOpenAIError(convertErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			failResponsesStream(streamErr)
			sr.Stop(streamErr)
			return
		}
		if !writer.sendResults(c, results) {
			streamErr = types.NewOpenAIError(fmt.Errorf("failed to write responses stream event"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
	})

	if streamErr != nil {
		return nil, streamErr
	}

	usage := service.HostUsageFromKitUsage(state.Usage())
	if usage == nil || usage.TotalTokens == 0 {
		usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		state.SetUsage(service.KitUsageFromHostUsage(usage))
	}

	finalResults, err := service.RelayKitFinalizeStream(c, info, state)
	if err != nil {
		failResponsesStream(err)
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	if !writer.sendResults(c, finalResults) {
		return nil, types.NewOpenAIError(fmt.Errorf("failed to write final responses stream event"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	service.SetModelContentAuditResponseText(c, auditText.String())
	service.SetModelContentAuditReasoningText(c, auditReasoning.String())
	return usage, nil
}

// responsesChatToolContextHasToolSearch reports whether the legacy
// ResponsesChat tool context contains the tool_search proxy. Relaykit does not
// model tool_search_call yet, so those requests keep the legacy converter.
func responsesChatToolContextHasToolSearch(info *relaycommon.RelayInfo) bool {
	if info == nil || info.ResponsesChatToolCtx == nil {
		return false
	}
	for _, spec := range info.ResponsesChatToolCtx.ChatNameToSpec {
		if spec != nil && spec.Kind == relaycommon.ResponsesChatToolKindToolSearch {
			return true
		}
	}
	return false
}
