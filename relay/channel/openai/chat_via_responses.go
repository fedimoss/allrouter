package openai

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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

func OaiResponsesToChatHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}

	var responsesResp dto.OpenAIResponsesResponse
	if err := common.Unmarshal(body, &responsesResp); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if oaiError := responsesResp.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, service.NormalizeUpstreamStatusCode(resp.StatusCode))
	}
	if len(responsesResp.Status) > 0 {
		var responseStatus string
		if err := common.Unmarshal(responsesResp.Status, &responseStatus); err == nil && responseStatus == "failed" {
			return nil, types.NewOpenAIError(fmt.Errorf("responses response failed"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
	}

	counter := &responsesToolCounter{}
	counter.observeResponse(info, &responsesResp)
	counter.images.Commit(info)
	info.ApplyVendorToolUsage(body)

	kitResp, err := service.KitOpenAIResponsesResponseFromHost(&responsesResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if responseID := helper.GetResponseID(c); responseID != "" {
		kitResp.ID = responseID
	}

	chatResp, usage, err := service.ResponseResponsesToOpenAI(c, info, kitResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if usage == nil || usage.TotalTokens == 0 {
		text := relayconvert.ExtractOutputTextFromResponses(kitResp)
		usage = service.ResponseText2Usage(c, text, info.UpstreamModelName, info.GetEstimatePromptTokens())
	}
	chatResp.Usage = *usage

	auditResponseText, auditReasoningText := service.ModelContentAuditOpenAIResponseParts(chatResp)
	service.SetModelContentAuditResponseText(c, auditResponseText)
	service.SetModelContentAuditReasoningText(c, auditReasoningText)

	var responseBody []byte
	switch info.RelayFormat {
	case types.RelayFormatClaude:
		claudeResp := service.ResponseOpenAI2Claude(chatResp, info)
		responseBody, err = common.Marshal(claudeResp)
	case types.RelayFormatGemini:
		geminiResp := service.ResponseOpenAI2Gemini(chatResp, info)
		responseBody, err = common.Marshal(geminiResp)
	default:
		responseBody, err = common.Marshal(chatResp)
	}
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)
	return usage, nil
}

func sanitizeResponsesErrorDetail(detail types.OpenAIError) types.OpenAIError {
	if detail.Param != "" && common.MaskSensitiveInfo(detail.Param) != detail.Param {
		detail.Param = ""
	}
	if detail.Type != "" && common.MaskSensitiveInfo(detail.Type) != detail.Type {
		detail.Type = string(types.ErrorTypeUpstreamError)
	}
	if detail.Code != nil {
		code := fmt.Sprint(detail.Code)
		if common.PublicErrorText(code) != code || common.MaskSensitiveInfo(code) != code {
			detail.Code = string(types.ErrorCodeBadResponseStatusCode)
		}
	}
	return detail
}

func responsesStreamEventError(event *kitdto.ResponsesStreamResponse) *types.NewAPIError {
	if event == nil {
		return types.NewOpenAIError(fmt.Errorf("responses stream error"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	kind := event.FailureType()
	if kind == "" {
		kind = event.Type
	}
	detail := types.OpenAIError{Code: event.Code, Message: event.Message, Param: event.Param}
	if event.Response != nil {
		if nested := event.Response.GetOpenAIError(); nested != nil && (nested.Type != "" || nested.Message != "") {
			hostNested := types.OpenAIError{Type: nested.Type, Message: nested.Message, Param: nested.Param, Code: nested.Code}
			// Keep the existing policy for recognized legacy failure payloads.
			if nested.Type != "" && kind != "error" {
				return types.WithOpenAIError(hostNested, http.StatusInternalServerError)
			}
			detail = hostNested
		}
	}
	failure := fmt.Errorf("responses stream error: %s", kind)
	if detail.Code == nil || detail.Code == "" {
		detail.Code = string(types.ErrorCodeBadResponse)
	}
	if detail.Message == "" {
		detail.Message = failure.Error()
	}
	detail = sanitizeResponsesErrorDetail(detail)
	// Provider diagnostics are for the client. Never use their arbitrary code
	// or text as evidence for a fee, channel disable or retry exclusion.
	return types.NewOpenAIError(failure, types.ErrorCodeBadResponse, http.StatusInternalServerError, types.ErrOptionWithClientDetail(detail))
}

func OaiResponsesToChatStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	responseId := helper.GetResponseID(c)
	createAt := time.Now().Unix()
	target := kittypes.RelayFormat(info.RelayFormat)
	if target == "" {
		target = kittypes.RelayFormatOpenAI
	}
	state, err := relayconvert.NewResponseStreamState(kittypes.RelayFormatOpenAIResponses, target, relayconvert.ResponseStreamOptions{
		ID:      responseId,
		Model:   info.UpstreamModelName,
		Created: createAt,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	var streamErr *types.NewAPIError
	sentUsage := false
	sentClientOutput := false
	upstreamFailed := false
	var failedUsage *dto.Usage
	counter := &responsesToolCounter{}
	defer counter.images.Commit(info)

	sendChatChunk := func(chunk *dto.ChatCompletionsStreamResponse) bool {
		if chunk == nil {
			return true
		}
		if chunk.Usage != nil && chunk.Usage.TotalTokens > 0 {
			sentUsage = true
		}
		if err := helper.ObjectData(c, chunk); err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
		sentClientOutput = true
		return true
	}

	sendResult := func(result relayconvert.ResponseResult) bool {
		switch value := result.Value.(type) {
		case *kitdto.ChatCompletionsStreamResponse:
			hostChunk, bridgeErr := service.HostChatCompletionsStreamResponseFromKit(value)
			if bridgeErr != nil {
				streamErr = types.NewOpenAIError(bridgeErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			return sendChatChunk(hostChunk)
		case kitdto.ChatCompletionsStreamResponse:
			hostChunk, bridgeErr := service.HostChatCompletionsStreamResponseFromKit(&value)
			if bridgeErr != nil {
				streamErr = types.NewOpenAIError(bridgeErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			return sendChatChunk(hostChunk)
		case *kitdto.ClaudeResponse:
			if value == nil {
				return true
			}
			hostResp, bridgeErr := service.HostClaudeResponseFromKit(value)
			if bridgeErr != nil {
				streamErr = types.NewOpenAIError(bridgeErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			if hostResp != nil {
				if err := helper.ClaudeData(c, *hostResp); err != nil {
					streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
					return false
				}
				sentClientOutput = true
			}
			return true
		case kitdto.ClaudeResponse:
			hostResp, bridgeErr := service.HostClaudeResponseFromKit(&value)
			if bridgeErr != nil {
				streamErr = types.NewOpenAIError(bridgeErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			if hostResp != nil {
				if err := helper.ClaudeData(c, *hostResp); err != nil {
					streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
					return false
				}
				sentClientOutput = true
			}
			return true
		case *kitdto.GeminiChatResponse:
			if value == nil {
				return true
			}
			if err := helper.ObjectData(c, value); err != nil {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			sentClientOutput = true
			return true
		case kitdto.GeminiChatResponse:
			if err := helper.ObjectData(c, &value); err != nil {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			sentClientOutput = true
			return true
		default:
			streamErr = types.NewOpenAIError(fmt.Errorf("unsupported converted stream response type %T", result.Value), types.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if streamErr != nil {
			sr.Stop(streamErr)
			return
		}

		var hostFrame dto.ResponsesStreamResponse
		if err := common.UnmarshalJsonStr(data, &hostFrame); err == nil {
			counter.observeFrame(info, &hostFrame)
		}
		info.ApplyVendorToolUsage([]byte(data))

		event, parseErr := service.KitResponsesStreamResponseFromJSON([]byte(data))
		if parseErr != nil {
			streamErr = types.NewOpenAIError(parseErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		if event.IsFailure() {
			upstreamFailed = true
			if event.Response != nil {
				failedUsage = service.NormalizeResponsesUsage(service.HostUsageFromKitUsage(event.Response.Usage))
			}
			streamErr = responsesStreamEventError(event)
			if info.StreamStatus != nil {
				info.StreamStatus.MarkFailed(string(streamErr.GetErrorCode()), string(streamErr.GetErrorType()), streamErr.StatusCode)
			}
			sr.Stop(streamErr)
			return
		}

		results, convertErr := service.RelayKitConvertStreamChunk(c, info, state, event)
		if convertErr != nil {
			streamErr = types.NewOpenAIError(convertErr, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		for _, result := range results {
			if !sendResult(result) {
				sr.Stop(streamErr)
				return
			}
		}
	})

	if streamErr != nil {
		if !upstreamFailed || state.UsageText() == "" {
			if sentClientOutput {
				// A role-only event commits the stream but is not billable output.
				// Keep the failure/refund path without retrying a started response.
				streamErr = types.NewError(streamErr, types.ErrorCodeBadResponse, types.ErrOptionWithSkipRetry())
			}
			return nil, streamErr
		}
		// The upstream failed after output reached the client: bill the
		// delivered output (upstream usage when reported, otherwise the
		// estimate) and send the client the error in its own wire protocol.
		usage := failedUsage
		if usage == nil || usage.TotalTokens == 0 {
			usage = service.HostUsageFromKitUsage(state.Usage())
		}
		if usage == nil || usage.TotalTokens == 0 {
			usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		} else if usage.CompletionTokens == 0 || usage.PromptTokens == 0 {
			estimate := service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
			if usage.CompletionTokens == 0 {
				usage.CompletionTokens = estimate.CompletionTokens
			}
			if usage.PromptTokens == 0 {
				usage.PromptTokens = estimate.PromptTokens
			}
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		}
		logger.LogError(c, "responses stream failed after output was delivered, billing the delivered output: "+streamErr.Error())
		if info.StreamStatus != nil {
			common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
		}
		clientErr := streamErr.ForClient()
		helper.StreamErrorEvent(c, info.RelayFormat, clientErr)
		return usage, nil
	}

	usage := service.HostUsageFromKitUsage(state.Usage())
	if usage == nil || usage.TotalTokens == 0 {
		usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		state.SetUsage(service.KitUsageFromHostUsage(usage))
	}

	finalResults, err := service.RelayKitFinalizeStream(c, info, state)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, result := range finalResults {
		if !sendResult(result) {
			if streamErr != nil {
				return nil, streamErr
			}
			return usage, nil
		}
	}

	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo != nil {
		info.ClaudeConvertInfo.Usage = usage
		info.ClaudeConvertInfo.Done = true
	}

	if info.RelayFormat == types.RelayFormatOpenAI {
		if info.ShouldIncludeUsage && !sentUsage && usage != nil {
			if err := helper.ObjectData(c, helper.GenerateFinalUsageResponse(responseId, createAt, info.UpstreamModelName, *usage)); err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			}
		}
		helper.Done(c)
	}

	return usage, nil
}
