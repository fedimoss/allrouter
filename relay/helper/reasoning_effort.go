package helper

import (
	"strings"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func fallbackReasoningEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none", "null", "nil", "undefined":
		return "high"
	default:
		return effort
	}
}

// NormalizeChatReasoningEffort treats stringified null/no-effort markers as high.
// A nested marker also supplies the top-level effort needed by Chat->Responses.
// An explicit top-level level takes precedence over a nested marker.
func NormalizeChatReasoningEffort(request *dto.GeneralOpenAIRequest) error {
	request.ReasoningEffort = fallbackReasoningEffort(request.ReasoningEffort)
	// RawMessage retains JSON null. Treat it as unset when an effort is
	// supplied, so an adapter can build its provider-specific reasoning object.
	if request.ReasoningEffort != "" && gjson.ParseBytes(request.Reasoning).Type == gjson.Null {
		request.Reasoning = nil
	}
	effort := gjson.GetBytes(request.Reasoning, "effort")
	if effort.Type != gjson.String || fallbackReasoningEffort(effort.Str) == effort.Str {
		return nil
	}
	if request.ReasoningEffort == "" {
		request.ReasoningEffort = "high"
	}
	var err error
	request.Reasoning, err = sjson.SetBytes(request.Reasoning, "effort", request.ReasoningEffort)
	return err
}

// NormalizeChatReasoningEffortBody runs after model suffixes and overrides, for
// Chat requests and their converted Responses payloads. Patch only marker strings
// so nulls, omitted values, provider extensions, and explicit zeroes are preserved.
func NormalizeChatReasoningEffortBody(body []byte, info *relaycommon.RelayInfo) ([]byte, error) {
	fields := gjson.GetManyBytes(body, "reasoning_effort", "reasoning.effort")
	paths := []string{"reasoning_effort", "reasoning.effort"}
	primaryEffort := ""
	for i, effort := range fields {
		//reasoning_effort判断类型是否str
		if effort.Type != gjson.String {
			continue
		}
		//判断是否reasoning_effort是空的字符串
		normalized := fallbackReasoningEffort(effort.Str)
		if i == 0 {
			primaryEffort = normalized
		}
		if normalized != effort.Str {
			if i == 1 && primaryEffort != "" {
				normalized = primaryEffort
			}
			var err error
			//复写思考等级
			body, err = sjson.SetBytes(body, paths[i], normalized)
			if err != nil {
				return nil, err
			}
		}
		if info != nil && (i == 0 || primaryEffort == "") && normalized != "" {
			info.ReasoningEffort = normalized
		}
	}
	return body, nil
}
