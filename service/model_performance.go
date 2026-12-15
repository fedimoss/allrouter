package service

import (
	"context"
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/dto"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
)

// ObserveModelPerformanceUsage captures usage without recording a second sample
// from settlement. A relay can settle usage and still fail later in the stream.
func ObserveModelPerformanceUsage(info *relaycommon.RelayInfo, usage *dto.Usage) {
	if info == nil || usage == nil {
		return
	}
	info.PerformanceOutputTokens = int64(usageCompletionTokens(usage))
}

// RecordModelPerformance runs after the final relay outcome. Retries belong to
// one client request; validation, billing refusals and client cancellation do not
// measure provider availability.
func RecordModelPerformance(info *relaycommon.RelayInfo, relayErr *types.NewAPIError, attempted bool, requestErr error) {
	if info == nil || !attempted || info.IsPlayground || errors.Is(requestErr, context.Canceled) {
		return
	}
	success := relayErr == nil
	if relayErr != nil {
		switch relayErr.GetErrorCode() {
		case types.ErrorCodeInvalidRequest, types.ErrorCodeSensitiveWordsDetected, types.ErrorCodeInsufficientUserQuota,
			types.ErrorCodePreConsumeTokenQuotaFailed, types.ErrorCodeModelPriceError, types.ErrorCodeCountTokenFailed,
			types.ErrorCodeBadRequestBody, types.ErrorCodeReadRequestBodyFailed, types.ErrorCodePromptBlocked:
			return
		}
		status := relayErr.StatusCode
		if status >= 400 && status < 500 && status != http.StatusUnauthorized &&
			status != http.StatusForbidden && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests {
			return
		}
	}
	if info.StreamStatus != nil {
		switch info.StreamStatus.EndReason {
		case relaycommon.StreamEndReasonClientGone, relaycommon.StreamEndReasonPingFail:
			return
		case relaycommon.StreamEndReasonNone:
		default:
			success = success && info.StreamStatus.IsNormalEnd() && !info.StreamStatus.HasErrors()
		}
		if info.StreamStatus.HasErrors() {
			success = false
		}
	}
	perfmetrics.RecordRelaySample(info, success, info.PerformanceOutputTokens)
}
