package openai

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// Tool declarations are capabilities, not billable invocations. Observe only
// completed output items, deduplicating item.done and terminal-response copies.
type responsesToolCounter struct {
	seen   map[string]struct{}
	images relaycommon.ImageGenerationCallCounter
}

func (c *responsesToolCounter) observe(info *relaycommon.RelayInfo, item *dto.ResponsesOutput, index *int) {
	if item == nil {
		return
	}
	if item.Type == dto.ResponsesOutputTypeImageGenerationCall {
		c.images.Observe(item, index)
		return
	}
	switch item.Type {
	case dto.BuildInCallWebSearchCall, dto.BuildInCallFileSearchCall, dto.BuildInCallFunctionCall:
	default:
		return
	}
	var aliases []string
	if item.ID != "" {
		aliases = append(aliases, "id:"+item.ID)
	}
	if item.CallId != "" {
		aliases = append(aliases, "call:"+item.CallId)
	}
	if index != nil && *index >= 0 {
		aliases = append(aliases, fmt.Sprintf("index:%d", *index))
	}
	if c.seen == nil {
		c.seen = make(map[string]struct{})
	}
	duplicate := false
	for _, alias := range aliases {
		if _, ok := c.seen[alias]; ok {
			duplicate = true
		}
	}
	for _, alias := range aliases {
		c.seen[alias] = struct{}{}
	}
	if duplicate {
		return
	}
	info.CountBillableToolCall(item.Type, item.Name)
}

func (c *responsesToolCounter) observeResponse(info *relaycommon.RelayInfo, response *dto.OpenAIResponsesResponse) {
	if response == nil {
		return
	}
	for i := range response.Output {
		c.observe(info, &response.Output[i], &i)
	}
}

func (c *responsesToolCounter) observeFrame(info *relaycommon.RelayInfo, frame *dto.ResponsesStreamResponse) {
	switch frame.Type {
	case dto.ResponsesOutputTypeItemDone:
		c.observe(info, frame.Item, frame.OutputIndex)
	case "response.completed", "response.done", "response.incomplete":
		c.observeResponse(info, frame.Response)
	}
}

type chatToolCounter struct {
	names map[string]string
}

func (c *chatToolCounter) observe(data string) {
	var frame dto.ChatCompletionsStreamResponse
	if common.UnmarshalJsonStr(data, &frame) != nil {
		return
	}
	if c.names == nil {
		c.names = make(map[string]string)
	}
	for _, choice := range frame.Choices {
		for i, tool := range choice.Delta.ToolCalls {
			index := i
			if tool.Index != nil {
				index = *tool.Index
			}
			key := fmt.Sprintf("%d:%d", choice.Index, index)
			name := tool.Function.Name
			if name == "" || c.names[key] == name {
				continue
			}
			if strings.HasPrefix(name, c.names[key]) {
				c.names[key] = name
			} else {
				c.names[key] += name
			}
		}
	}
}

func (c *chatToolCounter) commit(info *relaycommon.RelayInfo) {
	for _, name := range c.names {
		info.CountBillableToolCall(dto.BuildInCallFunctionCall, name)
	}
}

func countChatResponseTools(info *relaycommon.RelayInfo, response *dto.OpenAITextResponse) {
	for _, choice := range response.Choices {
		for _, tool := range choice.Message.ParseToolCalls() {
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, tool.Function.Name)
		}
	}
}
