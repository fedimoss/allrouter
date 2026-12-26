package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/reasonmap"
	"github.com/samber/lo"
)

func generateStopBlock(index int) *dto.ClaudeResponse {
	return &dto.ClaudeResponse{
		Type:  "content_block_stop",
		Index: common.GetPointer[int](index),
	}
}

// buildClaudeUsageFromOpenAIUsage 只转换对外的用量口径，结算仍使用原始用量。
func buildClaudeUsageFromOpenAIUsage(oaiUsage *dto.Usage) *dto.ClaudeUsage {
	if oaiUsage == nil {
		return nil
	}
	cacheCreation5m, cacheCreation1h := NormalizeCacheCreationSplit(
		oaiUsage.PromptTokensDetails.CachedCreationTokens,
		oaiUsage.ClaudeCacheCreation5mTokens,
		oaiUsage.ClaudeCacheCreation1hTokens,
	)
	// 写入总数取归一后的 TTL 分项之和，不把上游聚合值重复加进去。
	cacheCreation := cacheCreation5m + cacheCreation1h
	cacheRead := oaiUsage.PromptTokensDetails.CachedTokens
	inputTokens := oaiUsage.PromptTokens
	// OpenAI 的总输入包含缓存读写，Anthropic 的 input_tokens 已排除这两项。
	if oaiUsage.UsageSemantic != "anthropic" {
		inputTokens -= cacheRead + cacheCreation
		if inputTokens < 0 {
			common.SysError(fmt.Sprintf("Chat to Messages usage: prompt_tokens=%d is less than cache read (%d) plus cache creation (%d)", oaiUsage.PromptTokens, cacheRead, cacheCreation))
			inputTokens = 0
		}
	}
	usage := &dto.ClaudeUsage{
		InputTokens:              inputTokens,
		OutputTokens:             oaiUsage.CompletionTokens,
		ReasoningTokens:          max(0, oaiUsage.CompletionTokenDetails.ReasoningTokens), // 过滤负值，不把思考明细再加到总输出。
		CacheCreationInputTokens: cacheCreation,
		CacheReadInputTokens:     cacheRead,
	}
	if cacheCreation5m > 0 || cacheCreation1h > 0 {
		usage.CacheCreation = &dto.ClaudeCacheCreationUsage{
			Ephemeral5mInputTokens: cacheCreation5m,
			Ephemeral1hInputTokens: cacheCreation1h,
		}
	}
	return usage
}

func NormalizeCacheCreationSplit(totalTokens int, tokens5m int, tokens1h int) (int, int) {
	remainder := lo.Max([]int{totalTokens - tokens5m - tokens1h, 0})
	return tokens5m + remainder, tokens1h
}

// streamResponseOpenAI2ClaudeLegacy keeps the DeepSeek Messages stream path,
// which depends on deferred terminal events for trailing usage frames; other
// paths use the relaykit-based StreamResponseOpenAI2Claude.
func streamResponseOpenAI2ClaudeLegacy(openAIResponse *dto.ChatCompletionsStreamResponse, info *relaycommon.RelayInfo, deferFinish bool) []*dto.ClaudeResponse {
	if info == nil || info.ClaudeConvertInfo == nil || openAIResponse == nil {
		return nil
	}
	convertInfo := info.ClaudeConvertInfo
	if convertInfo.Done {
		return nil
	}
	// GenRelayInfoClaude initializes this field, but treating an omitted/zero
	// value as "none" makes the converter robust for direct callers and tests.
	if convertInfo.LastMessagesType == "" {
		convertInfo.LastMessagesType = relaycommon.LastMessageTypeNone
	}

	var claudeResponses []*dto.ClaudeResponse
	// stopOpenBlocks emits the required content_block_stop event(s) for the
	// currently open Anthropic content block(s).  Parallel OpenAI tool calls
	// occupy a contiguous range beginning at ToolCallBaseIndex.
	stopOpenBlocks := func() {
		switch convertInfo.LastMessagesType {
		case relaycommon.LastMessageTypeText, relaycommon.LastMessageTypeThinking:
			claudeResponses = append(claudeResponses, generateStopBlock(convertInfo.Index))
		case relaycommon.LastMessageTypeTools:
			for offset := 0; offset <= convertInfo.ToolCallMaxIndexOffset; offset++ {
				claudeResponses = append(claudeResponses, generateStopBlock(convertInfo.ToolCallBaseIndex+offset))
			}
		}
	}

	// Close the current block(s) and reserve the next index for a different
	// content type.  This is needed when a single OpenAI delta contains text
	// and tool_calls, or when reasoning changes to visible text.
	stopOpenBlocksAndAdvance := func() {
		if convertInfo.LastMessagesType == relaycommon.LastMessageTypeNone {
			return
		}
		stopOpenBlocks()
		switch convertInfo.LastMessagesType {
		case relaycommon.LastMessageTypeTools:
			convertInfo.Index = convertInfo.ToolCallBaseIndex + convertInfo.ToolCallMaxIndexOffset + 1
			convertInfo.ToolCallBaseIndex = 0
			convertInfo.ToolCallMaxIndexOffset = 0
		default:
			convertInfo.Index++
		}
		convertInfo.LastMessagesType = relaycommon.LastMessageTypeNone
	}

	// Emit one OpenAI choice in protocol order.  A choice can legally carry
	// reasoning/content and tool_calls together; each part is handled
	// independently so no data is silently discarded.
	emitChoice := func(choice dto.ChatCompletionsStreamResponseChoice) {
		reasoning := choice.Delta.GetReasoningContent()
		if reasoning != "" {
			if convertInfo.LastMessagesType != relaycommon.LastMessageTypeThinking {
				stopOpenBlocksAndAdvance()
				idx := convertInfo.Index
				claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
					Index: &idx,
					Type:  "content_block_start",
					ContentBlock: &dto.ClaudeMediaMessage{
						Type:     "thinking",
						Thinking: common.GetPointer[string](""),
					},
				})
			}
			convertInfo.LastMessagesType = relaycommon.LastMessageTypeThinking
			idx := convertInfo.Index
			claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
				Index: &idx,
				Type:  "content_block_delta",
				Delta: &dto.ClaudeMediaMessage{
					Type:     "thinking_delta",
					Thinking: &reasoning,
				},
			})
		}

		textContent := choice.Delta.GetContentString()
		if textContent != "" {
			if convertInfo.LastMessagesType != relaycommon.LastMessageTypeText {
				stopOpenBlocksAndAdvance()
				idx := convertInfo.Index
				claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
					Index: &idx,
					Type:  "content_block_start",
					ContentBlock: &dto.ClaudeMediaMessage{
						Type: "text",
						Text: common.GetPointer[string](""),
					},
				})
			}
			convertInfo.LastMessagesType = relaycommon.LastMessageTypeText
			idx := convertInfo.Index
			claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
				Index: &idx,
				Type:  "content_block_delta",
				Delta: &dto.ClaudeMediaMessage{
					Type: "text_delta",
					Text: common.GetPointer[string](textContent),
				},
			})
		}

		if len(choice.Delta.ToolCalls) == 0 {
			return
		}
		if convertInfo.LastMessagesType != relaycommon.LastMessageTypeTools {
			stopOpenBlocksAndAdvance()
			convertInfo.ToolCallBaseIndex = convertInfo.Index
			convertInfo.ToolCallMaxIndexOffset = 0
		}
		convertInfo.LastMessagesType = relaycommon.LastMessageTypeTools
		base := convertInfo.ToolCallBaseIndex
		maxOffset := convertInfo.ToolCallMaxIndexOffset
		for i, toolCall := range choice.Delta.ToolCalls {
			offset := i
			if toolCall.Index != nil {
				offset = *toolCall.Index
			}
			if offset < 0 {
				offset = i
			}
			if offset > maxOffset {
				maxOffset = offset
			}
			idx := base + offset
			if toolCall.Function.Name != "" {
				claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
					Index: &idx,
					Type:  "content_block_start",
					ContentBlock: &dto.ClaudeMediaMessage{
						Id:    toolCall.ID,
						Type:  "tool_use",
						Name:  toolCall.Function.Name,
						Input: map[string]interface{}{},
					},
				})
			}
			if toolCall.Function.Arguments != "" {
				arguments := toolCall.Function.Arguments
				claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
					Index: &idx,
					Type:  "content_block_delta",
					Delta: &dto.ClaudeMediaMessage{
						Type:        "input_json_delta",
						PartialJson: &arguments,
					},
				})
			}
		}
		convertInfo.ToolCallMaxIndexOffset = maxOffset
		convertInfo.Index = base + maxOffset
	}

	// Complete the Anthropic message once a finish reason and usage are
	// available.  OpenAI-compatible servers often send these in separate SSE
	// chunks; callers can therefore invoke this closure later from a
	// choices-empty usage chunk or finalization pass.
	finishMessage := func(reason string, usage *dto.Usage) {
		// 继续等后续用量帧，不在这里关闭内容块或标记消息结束。
		if deferFinish {
			return
		}
		if reason != "" {
			info.FinishReason = reason
		}
		stopOpenBlocks()
		if usage != nil {
			stopReason := stopReasonOpenAI2Claude(info.FinishReason)
			if stopReason == "" {
				stopReason = "end_turn"
			}
			claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
				Type:  "message_delta",
				Usage: buildClaudeUsageFromOpenAIUsage(usage),
				Delta: &dto.ClaudeMediaMessage{StopReason: common.GetPointer[string](stopReason)},
			})
		}
		claudeResponses = append(claudeResponses, &dto.ClaudeResponse{Type: "message_stop"})
		convertInfo.Done = true
	}

	// The first conversion must emit exactly one message_start.  Do not use
	// SendResponseCount for this: the relay buffers the final SSE chunk and may
	// call this function again while the count is still one.
	if !convertInfo.MessageStarted {
		msg := &dto.ClaudeMediaMessage{
			Id:    openAIResponse.Id,
			Model: openAIResponse.Model,
			Type:  "message",
			Role:  "assistant",
			Usage: &dto.ClaudeUsage{InputTokens: info.GetEstimatePromptTokens(), OutputTokens: 0},
		}
		msg.SetContent(make([]any, 0))
		claudeResponses = append(claudeResponses, &dto.ClaudeResponse{Type: "message_start", Message: msg})
		convertInfo.MessageStarted = true
	}

	if len(openAIResponse.Choices) == 0 {
		// Usage-only terminal chunks are common when stream_options.include_usage
		// is enabled.  The finish reason is retained from the preceding chunk.
		usage := openAIResponse.Usage
		if usage == nil {
			usage = convertInfo.Usage
		}
		if usage != nil {
			finishMessage("", usage)
		}
		return claudeResponses
	}

	choice := openAIResponse.Choices[0]
	emitChoice(choice)
	if choice.FinishReason != nil && *choice.FinishReason != "" {
		info.FinishReason = *choice.FinishReason
		usage := openAIResponse.Usage
		if usage == nil {
			usage = convertInfo.Usage
		}
		// Process any final text/tool delta above even when usage is absent; the
		// subsequent usage-only/finalization pass will close the open block.
		if usage != nil {
			finishMessage(*choice.FinishReason, usage)
		}
	}

	return claudeResponses
}

func responseOpenAI2ClaudeLegacy(openAIResponse *dto.OpenAITextResponse, info *relaycommon.RelayInfo) *dto.ClaudeResponse {
	var stopReason string
	var matchedStopSequence string
	contents := make([]dto.ClaudeMediaMessage, 0)
	claudeResponse := &dto.ClaudeResponse{
		Id:    openAIResponse.Id,
		Type:  "message",
		Role:  "assistant",
		Model: openAIResponse.Model,
	}
	for _, choice := range openAIResponse.Choices {
		stopReason = stopReasonOpenAI2Claude(choice.FinishReason)
		if choice.FinishReason == "stop" {
			if matchedStop, ok := matchedClaudeStopSequence(choice.MatchedStop, openAIResponse.MatchedStop, info); ok {
				matchedStopSequence = matchedStop
			}
		}
		if reasoningContent := choice.Message.GetReasoningContent(); reasoningContent != "" {
			contents = append(contents, dto.ClaudeMediaMessage{
				Type:     "thinking",
				Thinking: common.GetPointer(reasoningContent),
			})
		}
		textContent := choice.Message.StringContent()
		if textContent != "" {
			claudeContent := dto.ClaudeMediaMessage{Type: "text"}
			claudeContent.SetText(textContent)
			contents = append(contents, claudeContent)
		}
		if choice.FinishReason == "tool_calls" {
			for _, toolUse := range choice.Message.ParseToolCalls() {
				claudeContent := dto.ClaudeMediaMessage{}
				claudeContent.Type = "tool_use"
				claudeContent.Id = toolUse.ID
				claudeContent.Name = toolUse.Function.Name
				var mapParams map[string]interface{}
				if err := common.Unmarshal([]byte(toolUse.Function.Arguments), &mapParams); err == nil {
					claudeContent.Input = mapParams
				} else {
					claudeContent.Input = toolUse.Function.Arguments
				}
				contents = append(contents, claudeContent)
			}
		} else if textContent == "" && choice.Message.GetReasoningContent() == "" {
			claudeContent := dto.ClaudeMediaMessage{}
			claudeContent.Type = "text"
			claudeContent.SetText("")
			contents = append(contents, claudeContent)
		}
	}
	if matchedStopSequence != "" {
		stopReason = "stop_sequence"
		claudeResponse.StopSequence = common.GetPointer(matchedStopSequence)
	}
	claudeResponse.Content = contents
	claudeResponse.StopReason = stopReason
	claudeResponse.Usage = buildClaudeUsageFromOpenAIUsage(&openAIResponse.Usage)

	return claudeResponse
}

// matchedClaudeStopSequence only accepts a string that was explicitly requested
// by the original Messages request. Some upstreams use a numeric sentinel (1)
// for "no stop matched", which must not be exposed as a Claude stop sequence.
func matchedClaudeStopSequence(choiceStop, responseStop any, info *relaycommon.RelayInfo) (string, bool) {
	var matched string
	if value, ok := choiceStop.(string); ok {
		matched = value
	} else if value, ok := responseStop.(string); ok {
		matched = value
	}
	if matched == "" || info == nil {
		return "", false
	}

	var stopSequences []string
	switch request := info.Request.(type) {
	case *dto.ClaudeRequest:
		stopSequences = request.StopSequences
	}
	for _, stopSequence := range stopSequences {
		if matched == stopSequence {
			return matched, true
		}
	}
	return "", false
}

func stopReasonOpenAI2Claude(reason string) string {
	return reasonmap.OpenAIFinishReasonToClaudeStopReason(reason)
}

func GeminiToOpenAIRequest(geminiRequest *dto.GeminiChatRequest, info *relaycommon.RelayInfo) (*dto.GeneralOpenAIRequest, error) {
	return GeminiRequestToOpenAIChat(nil, info, geminiRequest)
}
