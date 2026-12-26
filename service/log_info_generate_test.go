package service

import (
	"errors"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAppendStreamStatusSanitizesNetworkDiagnostics(t *testing.T) {
	status := relaycommon.NewStreamStatus()
	status.SetEndReason(relaycommon.StreamEndReasonScannerErr, errors.New("read tcp backend.test:8080: i/o timeout"))
	status.RecordError("dial tcp backend.test:8080: i/o timeout")
	status.RecordError("Overloaded")
	info := &relaycommon.RelayInfo{IsStream: true, StreamStatus: status}
	other := map[string]interface{}{}

	appendStreamStatus(info, other)

	streamStatus, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, kitutil.NetworkErrorMessage, streamStatus["end_error"])
	assert.Equal(t, []string{kitutil.NetworkErrorMessage, "Overloaded"}, streamStatus["errors"])
}
