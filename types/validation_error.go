package types

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	validationMessage = regexp.MustCompile(`(?im)^[ \t]*(?:([^:\r\n]+)(?:[ \t]*:[ \t]*|\r?\n[ \t]+))?` +
		`(value error|field required|extra inputs are not permitted|input should be a valid (?:integer|string|boolean|list|number|dictionary)|` +
		`input should be (?:less|greater) than or equal to|input should be)\b`)
	validationHeader = regexp.MustCompile(`(?im)^(?:\d+ )?validation errors?(?: for |:|$)|\[type=\w+, input_value=`)
	validationIndex  = regexp.MustCompile(`\.([0-9]{1,6})\b`)
	validationField  = regexp.MustCompile(`^(?:model|messages|input|instructions|prompt|system|stream|stream_options|max_tokens|max_completion_tokens|` +
		`max_output_tokens|temperature|top_p|top_k|stop|seed|n|frequency_penalty|presence_penalty|logprobs|top_logprobs|logit_bias|` +
		`response_format|tools|tool_choice|parallel_tool_calls|reasoning_effort|user|metadata|` +
		`(?:messages|input)\[[0-9]{1,6}\]\.(?:role|name|content|tool_calls|tool_call_id)|tools\[[0-9]{1,6}\]\.(?:type|function))$`)
)

func publicValidationField(path string) string {
	if len(path) > 128 {
		return ""
	}
	path = strings.TrimPrefix(strings.TrimSpace(path), "body.")
	path = validationIndex.ReplaceAllString(path, "[$1]")
	if validationField.MatchString(path) {
		return path
	}
	return ""
}

func (detail OpenAIError) PublicValidationError() (OpenAIError, bool) {
	message := strings.TrimSpace(detail.Message)
	if len(detail.Metadata) > 0 {
		message = strings.TrimSuffix(message, " ("+string(detail.Metadata)+")")
	}
	match := validationMessage.FindStringSubmatch(message)
	if match == nil && !validationHeader.MatchString(message) &&
		detail.Type != "validation_error" && detail.Code != "validation_error" {
		return OpenAIError{}, false
	}
	if isContextLengthOverflowMessage(strings.ToLower(message), detail.Code) {
		return OpenAIError{}, false
	}

	result := OpenAIError{
		Type:    "invalid_request_error",
		Code:    "invalid_value",
		Message: "Invalid request parameters. Please check your request.",
		Param:   publicValidationField(detail.Param),
	}
	if match == nil {
		return result, true
	}
	kind := strings.ToLower(match[2])
	if result.Param == "" {
		result.Param = publicValidationField(match[1])
	}
	if result.Param == "" && kind == "field required" {
		if _, path, found := strings.Cut(message, ":"); found {
			result.Param = publicValidationField(path)
		}
	}
	if result.Param == "" {
		return result, true
	}

	result.Message = fmt.Sprintf("Invalid value for '%s'.", result.Param)
	switch kind {
	case "field required":
		result.Code = "missing_required_parameter"
		result.Message = fmt.Sprintf("Missing required parameter: '%s'.", result.Param)
	case "extra inputs are not permitted":
		result.Code = "unsupported_parameter"
		result.Message = fmt.Sprintf("Unsupported parameter: '%s'.", result.Param)
	case "input should be less than or equal to":
		result.Message = fmt.Sprintf("Value for '%s' exceeds the allowed maximum.", result.Param)
	case "input should be greater than or equal to":
		result.Message = fmt.Sprintf("Value for '%s' is below the allowed minimum.", result.Param)
	default:
		if expected, found := strings.CutPrefix(kind, "input should be a valid "); found {
			switch expected {
			case "integer":
				expected = "an integer"
			case "list":
				expected = "an array"
			case "dictionary":
				expected = "an object"
			default:
				expected = "a " + expected
			}
			result.Code = "invalid_type"
			result.Message += " Expected " + expected + "."
		}
	}
	return result, true
}
