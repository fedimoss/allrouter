package relay

import (
	"net/http"

	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
)

// newConvertRequestFailedError marks invalid client media input as a 400 so
// malformed base64 or image payloads are not surfaced as HTTP 500.
func newConvertRequestFailedError(err error) *types.NewAPIError {
	if kitreasoning.IsClientError(err) || service.IsMediaInputError(err) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeConvertRequestFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
}
