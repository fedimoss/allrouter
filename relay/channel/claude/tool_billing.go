package claude

import (
	"cmp"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

func countClaudeServerTools(info *relaycommon.RelayInfo, usage *dto.ClaudeUsage) {
	if info == nil || usage == nil || usage.ServerToolUse == nil {
		return
	}
	server := usage.ServerToolUse
	for name, count := range map[string]int{
		cmp.Or(info.WebSearchBillingKey, dto.BuildInToolWebSearch): server.WebSearchRequests,
		cmp.Or(info.WebFetchBillingKey, "web_fetch"):               server.WebFetchRequests,
		"code_execution": server.CodeExecutionRequests,
		"tool_search":    server.ToolSearchRequests,
	} {
		if count > 0 {
			info.SetBillableToolCount(name, count)
		}
	}
}

func countClaudeStreamBillableTools(info *relaycommon.RelayInfo, response *dto.ClaudeResponse) {
	if response == nil {
		return
	}
	if response.Type == "content_block_start" && response.ContentBlock != nil {
		countClaudeContentBlockTools(info, response.ContentBlock)
	}
	countClaudeServerTools(info, response.Usage)
	if response.Message != nil {
		countClaudeServerTools(info, response.Message.Usage)
	}
}

func countClaudeContentBlockTools(info *relaycommon.RelayInfo, block *dto.ClaudeMediaMessage) {
	if info == nil || block == nil {
		return
	}
	switch block.Type {
	case dto.BuildInCallToolUse:
		info.CountBillableToolCall(dto.BuildInCallToolUse, block.Name)
	case "web_search_tool_result":
		// An array (including an empty result set) proves one hosted search
		// completed; error objects do not. A later vendor usage count wins.
		if _, delivered := block.Content.([]any); delivered && info.WebSearchBillingKey != "" {
			info.CountBillableToolCall(dto.BuildInCallWebSearchCall, "")
		}
	}
}
