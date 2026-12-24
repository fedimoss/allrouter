package gemini

import (
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// Gemini 3 reports search queries, not a billed count. Match upstream's best
// estimate: unique non-empty queries across all candidates and stream frames.
// Gemini 2.5 and older instead price one grounded prompt via model overrides.
type geminiGroundingCounter struct {
	queries map[string]struct{}
}

func (g *geminiGroundingCounter) observe(response *dto.GeminiChatResponse) {
	if response == nil {
		return
	}
	for _, candidate := range response.Candidates {
		metadata := candidate.GroundingMetadata
		if metadata == nil {
			continue
		}
		for _, query := range slices.Concat(metadata.WebSearchQueries, metadata.ImageSearchQueries) {
			query = strings.TrimSpace(query)
			if query == "" {
				continue
			}
			if g.queries == nil {
				g.queries = make(map[string]struct{})
			}
			g.queries[query] = struct{}{}
		}
	}
}

func (g *geminiGroundingCounter) commit(info *relaycommon.RelayInfo) {
	if len(g.queries) > 0 {
		info.SetBillableToolCount(dto.BuildInToolGoogleSearch, len(g.queries))
		info.SetBillableToolCount(relaycommon.GoogleSearchGroundedPromptTool, 1)
	}
}

func countGeminiBillableFunctionCalls(info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) {
	if info == nil || response == nil {
		return
	}
	for _, candidate := range response.Candidates {
		for _, part := range candidate.Content.Parts {
			call := part.FunctionCall
			if call == nil || (call.WillContinue != nil && *call.WillContinue) {
				continue
			}
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, call.FunctionName)
		}
	}
}
