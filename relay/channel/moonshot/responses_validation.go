package moonshot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

// Validate the final native payload, after parameter overrides and also when the
// channel forwards the original body. Other providers keep their own contracts.
func validateResponsesBody(body []byte) *types.NewAPIError {
	var request map[string]json.RawMessage
	if err := common.Unmarshal(body, &request); err != nil || request == nil {
		return invalidResponsesParameter("body", "must be a JSON object")
	}
	if raw := request["reasoning"]; !isUnsetResponsesValue(raw) {
		var reasoning map[string]json.RawMessage
		if err := common.Unmarshal(raw, &reasoning); err != nil || reasoning == nil {
			return invalidResponsesParameter("reasoning", "must be an object")
		}
		if err := validateResponsesEnum(reasoning["effort"], "reasoning.effort", "low", "high", "max"); err != nil {
			return err
		}
		// The native Kimi schema does not define summary. Preserve the standard
		// OpenAI summary preferences for SDK compatibility, but reject none and
		// unknown values instead of silently enabling the provider default.
		if err := validateResponsesEnum(reasoning["summary"], "reasoning.summary", "auto", "concise", "detailed"); err != nil {
			return err
		}
	}
	// Kimi native Responses documents auto only. required/none and named-tool
	// objects belong to the broader OpenAI contract used by other channels.
	if err := validateResponsesEnum(request["tool_choice"], "tool_choice", "auto"); err != nil {
		return err
	}
	return nil
}

func isUnsetResponsesValue(value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	return len(value) == 0 || bytes.Equal(value, []byte("null"))
}

func validateResponsesEnum(raw json.RawMessage, param string, allowed ...string) *types.NewAPIError {
	if isUnsetResponsesValue(raw) {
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
	return invalidResponsesParameter(param, fmt.Sprintf("must be one of %v for Moonshot native Responses", allowed))
}

func invalidResponsesParameter(param, message string) *types.NewAPIError {
	return types.WithOpenAIError(types.OpenAIError{
		// Dotted parameter names resemble hosts to the common error sanitizer.
		// Keep the machine-readable dotted path in Param and use words in Message.
		Message: fmt.Sprintf("%s %s", strings.ReplaceAll(param, ".", " "), message),
		Type:    "invalid_request_error",
		Param:   param,
		Code:    string(types.ErrorCodeInvalidRequest),
	}, http.StatusBadRequest, types.ErrOptionWithSkipRetry(), types.ErrOptionWithSkipChannelErrorHandling())
}
