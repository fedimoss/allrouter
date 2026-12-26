package gemini

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func decodeGeminiResponsesBody(c *gin.Context, info *relaycommon.RelayInfo, body []byte, response *dto.GeminiChatResponse) (*dto.Usage, *types.NewAPIError) {
	var errorEnvelope struct {
		Error *types.OpenAIError `json:"error"`
	}
	if err := common.Unmarshal(body, &errorEnvelope); err == nil && errorEnvelope.Error != nil && errorEnvelope.Error.Message != "" {
		return nil, types.WithOpenAIError(*errorEnvelope.Error, http.StatusInternalServerError)
	}
	if err := common.Unmarshal(body, response); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	var grounding geminiGroundingCounter
	grounding.observe(response)
	grounding.commit(info)
	countGeminiBillableFunctionCalls(info, response)
	usage := buildUsageFromGeminiMetadata(response.UsageMetadata, info.GetEstimatePromptTokens())
	return &usage, nil
}

func GeminiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	logger.LogDebug(c, "Gemini responses response body: %s", responseBody)

	var geminiResponse dto.GeminiChatResponse
	usage, apiErr := decodeGeminiResponsesBody(c, info, responseBody, &geminiResponse)
	if apiErr != nil {
		return nil, apiErr
	}
	if len(geminiResponse.Candidates) == 0 {
		if geminiResponse.PromptFeedback != nil && geminiResponse.PromptFeedback.BlockReason != nil {
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, fmt.Sprintf("gemini_block_reason=%s", *geminiResponse.PromptFeedback.BlockReason))
			return nil, types.NewOpenAIError(
				errors.New("request blocked by Gemini API: "+*geminiResponse.PromptFeedback.BlockReason),
				types.ErrorCodePromptBlocked,
				http.StatusBadRequest,
			)
		}
		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "gemini_empty_candidates")
		return nil, types.NewOpenAIError(
			errors.New("empty response from Gemini API"),
			types.ErrorCodeEmptyResponse,
			http.StatusInternalServerError,
		)
	}

	responsesResp, _, convertErr := service.ResponseGeminiToResponses(c, info, &geminiResponse)
	if convertErr != nil {
		return nil, types.NewOpenAIError(convertErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if responseID := helper.GetResponseID(c); responseID != "" {
		responsesResp.ID = responseID
	}
	responsesResp.Model = info.UpstreamModelName
	responsesResp.Usage = relayconvert.UsageFromChatUsage(service.KitUsageFromHostUsage(usage))

	text, reasoning := geminiChatResponseParts(&geminiResponse)
	service.SetModelContentAuditResponseText(c, text)
	service.SetModelContentAuditReasoningText(c, reasoning)

	responseBody, err = common.Marshal(responsesResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}
	service.IOCopyBytesGracefully(c, resp, responseBody)
	return usage, nil
}

type geminiResponsesStream struct {
	started    bool
	sentOutput bool
}

func (s *geminiResponsesStream) sendEvent(c *gin.Context, event relayconvert.ChatToResponsesStreamEvent) bool {
	payload := event.Payload
	payload.Type = event.Type
	data, err := common.Marshal(payload)
	if err != nil {
		return false
	}
	helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: event.Type}, string(data))
	s.started = true
	if payload.Delta != "" {
		s.sentOutput = true
	}
	if item := payload.Item; event.Type == "response.output_item.added" && item != nil && item.Type != "message" && item.Type != "reasoning" {
		s.sentOutput = true
	}
	return true
}

func (s *geminiResponsesStream) sendResults(c *gin.Context, results []relayconvert.ResponseResult) bool {
	for _, result := range results {
		event, ok := result.Value.(relayconvert.ChatToResponsesStreamEvent)
		if !ok {
			if ptr, ptrOK := result.Value.(*relayconvert.ChatToResponsesStreamEvent); ptrOK && ptr != nil {
				event = *ptr
			} else {
				continue
			}
		}
		if !s.sendEvent(c, event) {
			return false
		}
	}
	return true
}

// GeminiResponsesStreamHandler converts a Gemini generateContent SSE stream
// into OpenAI Responses events using relaykit's stateful converter.
func GeminiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	responseID := helper.GetResponseID(c)
	created := common.GetTimestamp()
	state, err := service.RelayKitNewResponseStreamState(kittypes.RelayFormatGemini, kittypes.RelayFormatOpenAIResponses, relayconvert.ResponseStreamOptions{
		ID:                 responseID,
		Model:              info.UpstreamModelName,
		Created:            created,
		EmitSequenceNumber: true,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	hostedBridge := relayconvert.NewGeminiHostedStreamBridge()
	stream := &geminiResponsesStream{}
	var upstreamErr *types.NewAPIError

	failResponsesStream := func(streamErr error) {
		if results, handled := service.RelayKitFailResponsesStream(c, info, state, streamErr); handled {
			stream.sendResults(c, results)
		}
	}

	usage, streamErr := geminiStreamHandler(c, info, resp, func(_ string, geminiResponse *dto.GeminiChatResponse) bool {
		kitResponse, bridgeErr := service.KitGeminiResponseFromHost(geminiResponse)
		if bridgeErr != nil {
			upstreamErr = types.NewOpenAIError(bridgeErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			return false
		}
		hostedBridge.Observe(kitResponse)
		results, convertErr := service.RelayKitConvertStreamChunk(c, info, state, kitResponse)
		if convertErr != nil {
			upstreamErr = types.NewOpenAIError(convertErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
		if !stream.sendResults(c, results) {
			upstreamErr = types.NewOpenAIError(fmt.Errorf("failed to write responses stream event"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
		return true
	})
	if upstreamErr != nil {
		if !stream.started {
			return nil, upstreamErr
		}
		types.ErrOptionWithSkipRetry()(upstreamErr)
		failResponsesStream(upstreamErr)
		if !stream.sentOutput {
			return nil, upstreamErr
		}
		return usage, nil
	}
	if streamErr != nil {
		if failErr := streamErr; failErr != nil {
			failResponsesStream(failErr)
			if !stream.started {
				return nil, failErr
			}
			types.ErrOptionWithSkipRetry()(failErr)
			if !stream.sentOutput {
				return nil, failErr
			}
			return usage, nil
		}
	}

	hostedEvents, err := hostedBridge.Finalize(state)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, event := range hostedEvents {
		if !stream.sendEvent(c, event) {
			return usage, nil
		}
	}
	if usage != nil {
		state.SetUsage(service.KitUsageFromHostUsage(usage))
	}
	finalResults, err := service.RelayKitFinalizeStream(c, info, state)
	if err != nil {
		failResponsesStream(err)
		if !stream.started {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
		return usage, nil
	}
	stream.sendResults(c, finalResults)
	// Ensure the Responses stream carries usage counters even when the final
	// Gemini frame did not provide usageMetadata tokens.
	if usage != nil && !stream.sentOutput {
		// Nothing was emitted; still return usage for billing.
	}
	if kitdtoUsage := state.Usage(); kitdtoUsage != nil {
		if hostUsage := service.HostUsageFromKitUsage(kitdtoUsage); hostUsage != nil && usage != nil && usage.TotalTokens == 0 {
			*usage = *hostUsage
		}
	}
	return usage, nil
}
