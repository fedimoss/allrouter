package moonshot

import (
	"encoding/json"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

// Cache options belong to Moonshot Chat/Responses, not Messages cache_control.
// Inspect raw JSON so explicit invalid values cannot disappear in conversion.
func validatePromptCacheOptionsBody(body []byte) *types.NewAPIError {
	var request map[string]json.RawMessage
	if err := common.Unmarshal(body, &request); err != nil || request == nil {
		return invalidMoonshotParameter("body", "must be a JSON object")
	}
	raw := request["prompt_cache_options"]
	if isUnsetMoonshotValue(raw) {
		return nil
	}
	var options map[string]json.RawMessage
	if err := common.Unmarshal(raw, &options); err != nil || options == nil {
		return invalidMoonshotParameter("prompt_cache_options", "must be an object")
	}
	if err := validatePromptCacheEnum(options["mode"], "prompt_cache_options.mode", "implicit"); err != nil {
		return err
	}
	return validatePromptCacheEnum(options["ttl"], "prompt_cache_options.ttl", "5m", "1h")
}

func validatePromptCacheEnum(raw json.RawMessage, param string, allowed ...string) *types.NewAPIError {
	if isUnsetMoonshotValue(raw) {
		return nil
	}
	var value string
	if err := common.Unmarshal(raw, &value); err == nil {
		for _, option := range allowed {
			if value == option {
				return nil
			}
		}
	}
	return invalidMoonshotParameter(param, fmt.Sprintf("must be one of %v for Moonshot cache options", allowed))
}
