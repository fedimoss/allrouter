package model

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatUserLogsSanitizesStoredNetworkDiagnostics(t *testing.T) {
	logs := []*Log{{
		Type:    LogTypeError,
		Content: "dial tcp backend.test:8080: i/o timeout",
		Other:   `{"error":"read tcp backend.test:8080: i/o timeout","model":"gpt-4o"}`,
	}}

	formatUserLogs(logs, 0)

	require.Len(t, logs, 1)
	assert.Equal(t, kitutil.NetworkErrorMessage, logs[0].Content)
	assert.JSONEq(t, `{"error":"Network connection failed or server not responding","model":"gpt-4o"}`, logs[0].Other)
}
