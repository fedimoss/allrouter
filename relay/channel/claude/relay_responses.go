package claude

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

type claudeResponsesStream struct {
	started    bool
	sentOutput bool
}

func (s *claudeResponsesStream) sendEvent(c *gin.Context, event relayconvert.ChatToResponsesStreamEvent) *types.NewAPIError {
	event.Payload.Type = event.Type
	data, err := common.Marshal(event.Payload)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	if err := helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: event.Type}, string(data)); err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	s.started = true
	// Text and reasoning items start as empty placeholders. Tool calls carry
	// their identity on the item itself, before the first argument.
	if event.Payload.Delta != "" {
		s.sentOutput = true
	}
	if item := event.Payload.Item; event.Type == dto.ResponsesOutputTypeItemAdded && item != nil && item.Type != "message" && item.Type != "reasoning" {
		s.sentOutput = true
	}
	return nil
}

func (s *claudeResponsesStream) sendResults(c *gin.Context, results []relayconvert.ResponseResult) *types.NewAPIError {
	for _, result := range results {
		switch event := result.Value.(type) {
		case relayconvert.ChatToResponsesStreamEvent:
			if err := s.sendEvent(c, event); err != nil {
				return err
			}
		case *relayconvert.ChatToResponsesStreamEvent:
			if event != nil {
				if err := s.sendEvent(c, *event); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// accumulateClaudeResponsesHostEvent keeps the host's billing, audit and tool
// accounting in sync with upstream Claude stream events that were accepted by
// the relaykit converter.
func accumulateClaudeResponsesHostEvent(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, data string) *types.NewAPIError {
	var claudeResponse dto.ClaudeResponse
	if err := common.UnmarshalJsonStr(data, &claudeResponse); err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
		return types.WithClaudeError(*claudeError, http.StatusInternalServerError)
	}
	countClaudeStreamBillableTools(info, &claudeResponse)
	if claudeResponse.StopReason != "" {
		maybeMarkClaudeRefusal(c, claudeResponse.StopReason)
	}
	if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
		maybeMarkClaudeRefusal(c, *claudeResponse.Delta.StopReason)
	}
	if claudeResponse.Type == "message_start" && claudeResponse.Message != nil {
		info.UpstreamModelName = claudeResponse.Message.Model
	}
	responseText, reasoningText := service.ModelContentAuditResponsePartsFromJSON([]byte(data))
	service.AppendModelContentAuditResponseText(c, responseText)
	service.AppendModelContentAuditReasoningText(c, reasoningText)
	FormatClaudeResponseInfo(&claudeResponse, nil, claudeInfo)
	return nil
}

func markClaudeResponsesStreamFailed(c *gin.Context, info *relaycommon.RelayInfo, err *types.NewAPIError) {
	if info == nil || info.StreamStatus == nil || err == nil {
		return
	}
	info.StreamStatus.MarkFailed(string(err.GetErrorCode()), string(err.GetErrorType()), err.StatusCode)
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
}

// ClaudeResponsesStreamHandler converts a Claude Messages SSE stream into the
// OpenAI Responses protocol for clients such as Codex CLI.
func ClaudeResponsesStreamHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	claudeInfo := &ClaudeResponseInfo{
		ResponseId:    helper.GetResponseID(c),
		Created:       common.GetTimestamp(),
		Model:         info.UpstreamModelName,
		ResponseText:  strings.Builder{},
		ReasoningText: strings.Builder{},
		Usage:         &dto.Usage{},
	}
	state, err := service.RelayKitNewResponseStreamState(kittypes.RelayFormatClaude, kittypes.RelayFormatOpenAIResponses, relayconvert.ResponseStreamOptions{
		ID:                 claudeInfo.ResponseId,
		Model:              claudeInfo.Model,
		Created:            claudeInfo.Created,
		EmitSequenceNumber: true,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	hostedBridge := relayconvert.NewClaudeHostedStreamBridge()
	stream := &claudeResponsesStream{}
	var upstreamErr, writeErr *types.NewAPIError

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if upstreamErr != nil {
			sr.Stop(upstreamErr)
			return
		}
		if writeErr != nil {
			sr.Stop(writeErr)
			return
		}
		claudeResponse, decodeErr := service.KitClaudeResponseFromJSON([]byte(data))
		if decodeErr != nil {
			upstreamErr = types.NewOpenAIError(decodeErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}
		if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
			upstreamErr = types.WithClaudeError(types.ClaudeError{Type: claudeError.Type, Message: claudeError.Message}, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}
		if claudeResponse.Type == "message_start" && claudeResponse.Message != nil {
			info.UpstreamModelName = claudeResponse.Message.Model
		}
		hostedEvents, consumed, hostedErr := hostedBridge.Convert(claudeResponse, state)
		if hostedErr != nil {
			upstreamErr = types.NewOpenAIError(hostedErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}
		if consumed {
			if apiErr := accumulateClaudeResponsesHostEvent(c, info, claudeInfo, data); apiErr != nil {
				upstreamErr = apiErr
				sr.Stop(upstreamErr)
				return
			}
			for _, event := range hostedEvents {
				if sendErr := stream.sendEvent(c, event); sendErr != nil {
					writeErr = sendErr
					sr.Stop(writeErr)
					return
				}
			}
			return
		}
		results, convertErr := service.RelayKitConvertStreamChunk(c, info, state, claudeResponse)
		if convertErr != nil {
			upstreamErr = types.NewOpenAIError(convertErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}
		if apiErr := accumulateClaudeResponsesHostEvent(c, info, claudeInfo, data); apiErr != nil {
			upstreamErr = apiErr
			sr.Stop(upstreamErr)
			return
		}
		if sendErr := stream.sendResults(c, results); sendErr != nil {
			writeErr = sendErr
			sr.Stop(writeErr)
			return
		}
	})
	if info.StreamStatus != nil {
		info.StreamStatus.RequireTerminal()
	}

	usageCompleted := false
	completeUsage := func() {
		if usageCompleted {
			return
		}
		completeClaudeStreamUsage(c, info, claudeInfo)
		service.SetModelContentAuditResponseText(c, claudeInfo.ResponseText.String())
		service.SetModelContentAuditReasoningText(c, claudeInfo.ReasoningText.String())
		usageCompleted = true
	}

	if stream.sentOutput || (upstreamErr == nil && writeErr == nil) {
		completeUsage()
	}

	if upstreamErr == nil && writeErr == nil {
		kitUsage := service.KitUsageFromHostUsage(claudeInfo.Usage)
		openAIUsage := relayconvert.UsageFromClaudeUsage(kitUsage)
		state.SetUsage(openAIUsage)
		results, finalizeErr := service.RelayKitFinalizeStream(c, info, state)
		if finalizeErr != nil {
			upstreamErr = types.NewOpenAIError(finalizeErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			markClaudeResponsesStreamFailed(c, info, upstreamErr)
		} else if sendErr := stream.sendResults(c, results); sendErr != nil {
			writeErr = sendErr
		}
	}

	if upstreamErr != nil {
		if !stream.started {
			return nil, upstreamErr
		}
		types.ErrOptionWithSkipRetry()(upstreamErr)
		results, handled := service.RelayKitFailResponsesStream(c, info, state, upstreamErr)
		if handled {
			if sendErr := stream.sendResults(c, results); sendErr != nil {
				writeErr = sendErr
			} else {
				markClaudeResponsesStreamFailed(c, info, upstreamErr)
			}
		}
		// A zero usage object can still incur a fixed charge. Return the
		// actual failure so the relay refunds the reservation.
		if !stream.sentOutput {
			return nil, upstreamErr
		}
	}
	if writeErr != nil {
		markClaudeResponsesStreamFailed(c, info, writeErr)
		if !stream.sentOutput {
			return nil, writeErr
		}
	}
	if !usageCompleted {
		completeUsage()
	}
	return claudeInfo.Usage, nil
}
