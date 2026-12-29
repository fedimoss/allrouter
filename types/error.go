package types

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

type OpenAIError struct {
	Message  string          `json:"message"`
	Type     string          `json:"type"`
	Param    string          `json:"param"`
	Code     any             `json:"code"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

type ClaudeError struct {
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
}

type ErrorType string

const (
	ErrorTypeNewAPIError     ErrorType = "new_api_error"
	ErrorTypeOpenAIError     ErrorType = "openai_error"
	ErrorTypeClaudeError     ErrorType = "claude_error"
	ErrorTypeMidjourneyError ErrorType = "midjourney_error"
	ErrorTypeGeminiError     ErrorType = "gemini_error"
	ErrorTypeRerankError     ErrorType = "rerank_error"
	ErrorTypeUpstreamError   ErrorType = "upstream_error"
)

type ErrorCode string

const (
	ErrorCodeInvalidRequest         ErrorCode = "invalid_request"
	ErrorCodeSensitiveWordsDetected ErrorCode = "sensitive_words_detected"
	ErrorCodeViolationFeeGrokCSAM   ErrorCode = "violation_fee.grok.csam"

	// All Router error
	ErrorCodeCountTokenFailed   ErrorCode = "count_token_failed"
	ErrorCodeModelPriceError    ErrorCode = "model_price_error"
	ErrorCodeInvalidApiType     ErrorCode = "invalid_api_type"
	ErrorCodeJsonMarshalFailed  ErrorCode = "json_marshal_failed"
	ErrorCodeDoRequestFailed    ErrorCode = "do_request_failed"
	ErrorCodeGetChannelFailed   ErrorCode = "get_channel_failed"
	ErrorCodeGenRelayInfoFailed ErrorCode = "gen_relay_info_failed"

	// channel error
	ErrorCodeChannelNoAvailableKey        ErrorCode = "channel:no_available_key"
	ErrorCodeChannelParamOverrideInvalid  ErrorCode = "channel:param_override_invalid"
	ErrorCodeChannelHeaderOverrideInvalid ErrorCode = "channel:header_override_invalid"
	ErrorCodeChannelModelMappedError      ErrorCode = "channel:model_mapped_error"
	ErrorCodeChannelAwsClientError        ErrorCode = "channel:aws_client_error"
	ErrorCodeChannelInvalidKey            ErrorCode = "channel:invalid_key"
	ErrorCodeChannelResponseTimeExceeded  ErrorCode = "channel:response_time_exceeded"

	// client request error
	ErrorCodeReadRequestBodyFailed ErrorCode = "read_request_body_failed"
	ErrorCodeConvertRequestFailed  ErrorCode = "convert_request_failed"
	ErrorCodeAccessDenied          ErrorCode = "access_denied"

	// request error
	ErrorCodeBadRequestBody ErrorCode = "bad_request_body"

	// response error
	ErrorCodeReadResponseBodyFailed ErrorCode = "read_response_body_failed"
	ErrorCodeBadResponseStatusCode  ErrorCode = "bad_response_status_code"
	ErrorCodeBadResponse            ErrorCode = "bad_response"
	ErrorCodeBadResponseBody        ErrorCode = "bad_response_body"
	ErrorCodeEmptyResponse          ErrorCode = "empty_response"
	ErrorCodeAwsInvokeError         ErrorCode = "aws_invoke_error"
	ErrorCodeModelNotFound          ErrorCode = "model_not_found"
	ErrorCodePromptBlocked          ErrorCode = "prompt_blocked"

	// sql error
	ErrorCodeQueryDataError  ErrorCode = "query_data_error"
	ErrorCodeUpdateDataError ErrorCode = "update_data_error"

	// quota error
	ErrorCodeInsufficientUserQuota      ErrorCode = "insufficient_user_quota"
	ErrorCodePreConsumeTokenQuotaFailed ErrorCode = "pre_consume_token_quota_failed"
)

type NewAPIError struct {
	Err        error
	RelayError any
	skipRetry  bool
	// skipChannelErrorHandling 表示错误来自当前文本渠道之外的内部子请求，
	// 外层中继不应将它记到当前所选渠道，也不应据此自动禁用当前渠道。
	skipChannelErrorHandling bool
	recordErrorLog           *bool
	errorType                ErrorType
	errorCode                ErrorCode
	clientDetail             *OpenAIError
	StatusCode               int
	Metadata                 json.RawMessage
}

// Unwrap enables errors.Is / errors.As to work with NewAPIError by exposing the underlying error.
func (e *NewAPIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *NewAPIError) GetErrorCode() ErrorCode {
	if e == nil {
		return ""
	}
	return e.errorCode
}

func (e *NewAPIError) GetErrorType() ErrorType {
	if e == nil {
		return ""
	}
	return e.errorType
}

func (e *NewAPIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		// fallback message when underlying error is missing
		return string(e.errorCode)
	}
	return e.Err.Error()
}

func (e *NewAPIError) ErrorWithStatusCode() string {
	if e == nil {
		return ""
	}
	msg := e.Error()
	if e.StatusCode == 0 {
		return msg
	}
	if msg == "" {
		return fmt.Sprintf("status_code=%d", e.StatusCode)
	}
	return fmt.Sprintf("status_code=%d, %s", e.StatusCode, msg)
}

func (e *NewAPIError) MaskSensitiveError() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return string(e.errorCode)
	}
	errStr := e.Err.Error()
	if e.errorCode == ErrorCodeCountTokenFailed {
		return errStr
	}
	return common.MaskSensitiveInfo(errStr)
}

func (e *NewAPIError) MaskSensitiveErrorWithStatusCode() string {
	if e == nil {
		return ""
	}
	msg := e.MaskSensitiveError()
	if e.StatusCode == 0 {
		return msg
	}
	if msg == "" {
		return fmt.Sprintf("status_code=%d", e.StatusCode)
	}
	return fmt.Sprintf("status_code=%d, %s", e.StatusCode, msg)
}

func (e *NewAPIError) SetMessage(message string) {
	e.Err = errors.New(message)
}

func (e *NewAPIError) ToOpenAIError() OpenAIError {
	var result OpenAIError
	switch e.errorType {
	case ErrorTypeOpenAIError:
		if openAIError, ok := e.RelayError.(OpenAIError); ok {
			result = openAIError
		}
	case ErrorTypeClaudeError:
		if claudeError, ok := e.RelayError.(ClaudeError); ok {
			result = OpenAIError{
				Message: e.Error(),
				Type:    claudeError.Type,
				Param:   "",
				Code:    e.errorCode,
			}
		}
	default:
		result = OpenAIError{
			Message: e.Error(),
			Type:    string(e.errorType),
			Param:   "",
			Code:    e.errorCode,
		}
	}
	if e.errorCode != ErrorCodeCountTokenFailed {
		result.Message = common.MaskSensitiveInfo(result.Message)
	}
	if result.Message == "" {
		result.Message = string(e.errorType)
	}
	return result
}

var (
	claudeRequestIDSuffixRe         = regexp.MustCompile(`\s+\(request id:\s*[^)]+\)\s*$`)
	claudeInputLongerThanContextRe  = regexp.MustCompile(`(?i)the input\s*\((\d+)\s*tokens?\)\s*is longer than the model'?s context length\s*\((\d+)\s*tokens?\)`)
	claudeMaxContextLengthRequestRe = regexp.MustCompile(`(?i)maximum context length is\s*(\d+)\s*tokens?.*?(?:resulted in|requested)\s+(\d+)\s*tokens?`)
	claudeExceedsContextLengthRe    = regexp.MustCompile(`(?i)(?:input tokens?|request has)\s*\(?(\d+)\)?(?:\s*input tokens?)?,?\s*(?:which\s+)?exceeds?.*?context\s+(?:length|window|limit)(?:\s*of)?\s*\(?(\d+)\)?`)
)

func isStandardClaudeErrorType(errType string) bool {
	switch errType {
	case "invalid_request_error",
		"authentication_error",
		"permission_error",
		"not_found_error",
		"request_too_large",
		"rate_limit_error",
		"api_error",
		"overloaded_error":
		return true
	default:
		return false
	}
}

func defaultClaudeErrorTypeForStatus(statusCode int) string {
	switch statusCode {
	case http.StatusBadRequest:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusServiceUnavailable, 529:
		return "overloaded_error"
	default:
		return "api_error"
	}
}

func formatOpenAIErrorCode(code any) string {
	if code == nil {
		return ""
	}
	str := strings.TrimSpace(fmt.Sprintf("%v", code))
	if str == "" || str == "<nil>" {
		return ""
	}
	return str
}

func normalizeClaudeErrorType(statusCode int, rawType string, rawCode any) string {
	rawType = strings.TrimSpace(rawType)
	if isStandardClaudeErrorType(rawType) {
		return rawType
	}
	codeStr := formatOpenAIErrorCode(rawCode)
	if isStandardClaudeErrorType(codeStr) {
		return codeStr
	}
	if statusCode == http.StatusBadRequest {
		switch strings.ToLower(rawType) {
		case "", "badrequesterror", "bad_request_error", "bad_request", "invalid_request", "upstream_error", "bad_response_status_code":
			return "invalid_request_error"
		}
		if codeStr == "400" || strings.EqualFold(codeStr, "context_length_exceeded") || strings.EqualFold(codeStr, "invalid_request") {
			return "invalid_request_error"
		}
	}
	if rawType != "" && rawType != "upstream_error" && rawType != string(ErrorCodeBadResponseStatusCode) {
		return rawType
	}
	if codeStr != "" && codeStr != "unknown_error" && codeStr != string(ErrorCodeBadResponseStatusCode) {
		return codeStr
	}
	return defaultClaudeErrorTypeForStatus(statusCode)
}

func isContextLengthOverflowMessage(lowerMsg string, rawCode any) bool {
	if strings.EqualFold(formatOpenAIErrorCode(rawCode), "context_length_exceeded") {
		return true
	}
	for _, needle := range []string{
		"longer than the model's context length",
		"longer than the models context length",
		"maximum context length",
		"context_length_exceeded",
		"exceeds the context window",
		"exceeds the model's context",
		"exceeds maximum context",
		"input is too long",
		"context length exceeded",
	} {
		if strings.Contains(lowerMsg, needle) {
			return true
		}
	}
	return false
}

// normalizeClaudeContextLengthMessage rewrites non-Anthropic 400 context-overflow
// messages (such as SGLang/vLLM/OpenAI wording) into Anthropic's standard
// "prompt is too long: <input> tokens > <max> maximum" format so Claude Code
// can detect the overflow and compute exact head-truncation during compaction.
func normalizeClaudeContextLengthMessage(message string, rawCode any) (string, bool) {
	suffix := ""
	core := message
	if loc := claudeRequestIDSuffixRe.FindStringIndex(message); loc != nil {
		core = strings.TrimSpace(message[:loc[0]])
		suffix = message[loc[0]:]
	}

	lowerCore := strings.ToLower(core)
	if strings.Contains(lowerCore, "prompt is too long") {
		return message, true
	}
	if m := claudeInputLongerThanContextRe.FindStringSubmatch(core); len(m) == 3 {
		return fmt.Sprintf("prompt is too long: %s tokens > %s maximum%s", m[1], m[2], suffix), true
	}
	if m := claudeMaxContextLengthRequestRe.FindStringSubmatch(core); len(m) == 3 {
		return fmt.Sprintf("prompt is too long: %s tokens > %s maximum%s", m[2], m[1], suffix), true
	}
	if m := claudeExceedsContextLengthRe.FindStringSubmatch(core); len(m) == 3 {
		return fmt.Sprintf("prompt is too long: %s tokens > %s maximum%s", m[1], m[2], suffix), true
	}
	if isContextLengthOverflowMessage(lowerCore, rawCode) {
		return fmt.Sprintf("prompt is too long: %s%s", core, suffix), true
	}
	return message, false
}

func (e *NewAPIError) ToClaudeError() ClaudeError {
	var result ClaudeError
	var rawCode any
	switch e.errorType {
	case ErrorTypeOpenAIError:
		if openAIError, ok := e.RelayError.(OpenAIError); ok {
			rawCode = openAIError.Code
			result = ClaudeError{
				Message: e.Error(),
				Type:    normalizeClaudeErrorType(e.StatusCode, openAIError.Type, openAIError.Code),
			}
		}
	case ErrorTypeClaudeError:
		if claudeError, ok := e.RelayError.(ClaudeError); ok {
			result = claudeError
			if result.Message == "" {
				result.Message = e.Error()
			}
			result.Type = normalizeClaudeErrorType(e.StatusCode, result.Type, nil)
		}
	default:
		result = ClaudeError{
			Message: e.Error(),
			Type:    normalizeClaudeErrorType(e.StatusCode, string(e.errorType), e.errorCode),
		}
	}
	if e.errorCode != ErrorCodeCountTokenFailed {
		result.Message = common.MaskSensitiveInfo(result.Message)
	}
	if result.Message == "" {
		result.Message = string(e.errorType)
	}
	if e.StatusCode == http.StatusBadRequest {
		if normalized, ok := normalizeClaudeContextLengthMessage(result.Message, rawCode); ok {
			result.Type = "invalid_request_error"
			result.Message = normalized
		}
	}
	return result
}

type NewAPIErrorOptions func(*NewAPIError)

func NewError(err error, errorCode ErrorCode, ops ...NewAPIErrorOptions) *NewAPIError {
	var newErr *NewAPIError
	// 保留深层传递的 new err
	if errors.As(err, &newErr) {
		for _, op := range ops {
			op(newErr)
		}
		return newErr
	}
	statusCode := http.StatusInternalServerError
	switch errorCode {
	case ErrorCodeInvalidRequest:
		statusCode = http.StatusBadRequest
	case ErrorCodeInsufficientUserQuota:
		statusCode = http.StatusPaymentRequired
	}
	e := &NewAPIError{
		Err:        err,
		RelayError: nil,
		errorType:  ErrorTypeNewAPIError,
		StatusCode: classifyOutboundRequestError(err, statusCode),
		errorCode:  errorCode,
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func NewOpenAIError(err error, errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	var newErr *NewAPIError
	// 保留深层传递的 new err
	if errors.As(err, &newErr) {
		if newErr.RelayError == nil {
			openaiError := OpenAIError{
				Message: newErr.Error(),
				Type:    string(errorCode),
				Code:    errorCode,
			}
			newErr.RelayError = openaiError
		}
		for _, op := range ops {
			op(newErr)
		}
		return newErr
	}
	openaiError := OpenAIError{
		Message: err.Error(),
		Type:    string(errorCode),
		Code:    errorCode,
	}
	statusCode = classifyOutboundRequestError(err, statusCode)
	return WithOpenAIError(openaiError, statusCode, ops...)
}

func classifyOutboundRequestError(err error, statusCode int) int {
	if statusCode != http.StatusInternalServerError || err == nil {
		return statusCode
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return statusCode
	}
	if errors.Is(err, context.DeadlineExceeded) || urlErr.Timeout() {
		return http.StatusRequestTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return http.StatusRequestTimeout
	}
	return http.StatusBadGateway
}

func InitOpenAIError(errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	openaiError := OpenAIError{
		Type: string(errorCode),
		Code: errorCode,
	}
	return WithOpenAIError(openaiError, statusCode, ops...)
}

func NewErrorWithStatusCode(err error, errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	e := &NewAPIError{
		Err: err,
		RelayError: OpenAIError{
			Message: err.Error(),
			Type:    string(errorCode),
		},
		errorType:  ErrorTypeNewAPIError,
		StatusCode: statusCode,
		errorCode:  errorCode,
	}
	for _, op := range ops {
		op(e)
	}

	return e
}

func NewInvalidRequestParamError(err error, param string) *NewAPIError {
	if err == nil {
		err = errors.New("invalid request parameter")
	}
	return WithOpenAIError(OpenAIError{
		Message: err.Error(),
		Type:    "invalid_request_error",
		Param:   param,
		Code:    ErrorCodeInvalidRequest,
	}, http.StatusBadRequest, ErrOptionWithSkipRetry())
}

func WithOpenAIError(openAIError OpenAIError, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	code, ok := openAIError.Code.(string)
	if !ok {
		if openAIError.Code != nil {
			code = fmt.Sprintf("%v", openAIError.Code)
		} else {
			code = "unknown_error"
		}
	}
	if openAIError.Type == "" {
		openAIError.Type = "upstream_error"
	}
	e := &NewAPIError{
		RelayError: openAIError,
		errorType:  ErrorTypeOpenAIError,
		StatusCode: statusCode,
		Err:        errors.New(openAIError.Message),
		errorCode:  ErrorCode(code),
	}
	// OpenRouter
	if len(openAIError.Metadata) > 0 {
		openAIError.Message = fmt.Sprintf("%s (%s)", openAIError.Message, openAIError.Metadata)
		e.Metadata = openAIError.Metadata
		e.RelayError = openAIError
		e.Err = errors.New(openAIError.Message)
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func WithClaudeError(claudeError ClaudeError, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	if claudeError.Type == "" {
		claudeError.Type = "upstream_error"
	}
	e := &NewAPIError{
		RelayError: claudeError,
		errorType:  ErrorTypeClaudeError,
		StatusCode: statusCode,
		Err:        errors.New(claudeError.Message),
		errorCode:  ErrorCode(claudeError.Type),
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func IsChannelError(err *NewAPIError) bool {
	if err == nil {
		return false
	}
	return strings.HasPrefix(string(err.errorCode), "channel:")
}

func IsSkipRetryError(err *NewAPIError) bool {
	if err == nil {
		return false
	}

	return err.skipRetry
}

// ErrOptionWithClientDetail keeps diagnostics used to render a response
// separate from the failure used by billing, retry and channel policy.
func ErrOptionWithClientDetail(detail OpenAIError) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.clientDetail = &detail
	}
}

// ForClient selects the final wire error, after policy decisions are complete.
// The regular protocol serializers still apply their public-field filters.
func (e *NewAPIError) ForClient() *NewAPIError {
	if e == nil {
		return nil
	}
	if e.clientDetail != nil {
		e = WithOpenAIError(*e.clientDetail, e.StatusCode)
	}
	var detail OpenAIError
	switch upstream := e.RelayError.(type) {
	case OpenAIError:
		detail = upstream
	case ClaudeError:
		detail = OpenAIError{Message: upstream.Message, Type: upstream.Type}
	default:
		return e
	}
	if public, ok := detail.PublicValidationError(); ok {
		return WithOpenAIError(public, e.StatusCode)
	}
	return e
}

func ErrOptionWithSkipRetry() NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.skipRetry = true
	}
}

// ErrOptionWithSkipChannelErrorHandling 阻止外层中继把错误归因到当前所选渠道。
// 典型场景是一个文本请求内部又调用了独立的图片渠道，而失败实际来自图片子请求。
func ErrOptionWithSkipChannelErrorHandling() NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.skipChannelErrorHandling = true
	}
}

// IsSkipChannelErrorHandling 返回该错误是否应跳过当前渠道的错误记录与自动禁用流程。
func IsSkipChannelErrorHandling(err *NewAPIError) bool {
	return err != nil && err.skipChannelErrorHandling
}

func ErrOptionWithNoRecordErrorLog() NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.recordErrorLog = common.GetPointer(false)
	}
}

func ErrOptionWithStatusCode(statusCode int) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.StatusCode = statusCode
	}
}

func ErrOptionWithHideErrMsg(replaceStr string) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		if common.DebugEnabled {
			fmt.Printf("ErrOptionWithHideErrMsg: %s, origin error: %s", replaceStr, e.Err)
		}
		e.Err = errors.New(replaceStr)
	}
}

func IsRecordErrorLog(e *NewAPIError) bool {
	if e == nil {
		return false
	}
	if e.recordErrorLog == nil {
		// default to true if not set
		return true
	}
	return *e.recordErrorLog
}
