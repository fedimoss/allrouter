package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayKitFailResponsesStreamSanitizesErrors(t *testing.T) {
	state, err := relayconvert.NewResponseStreamState(
		kittypes.RelayFormatOpenAI,
		kittypes.RelayFormatOpenAIResponses,
		relayconvert.ResponseStreamOptions{Model: "gpt-4o"},
	)
	require.NoError(t, err)

	results, handled := RelayKitFailResponsesStream(nil, nil, state, errors.New("dial tcp backend.test:8080: i/o timeout"))
	require.True(t, handled)
	require.NotEmpty(t, results)
	var payload strings.Builder
	for _, result := range results {
		data, marshalErr := common.Marshal(result.Value)
		require.NoError(t, marshalErr)
		payload.Write(data)
	}
	assert.Contains(t, payload.String(), kitutil.NetworkErrorMessage)
	assert.NotContains(t, payload.String(), "backend.test")

	businessState, err := relayconvert.NewResponseStreamState(
		kittypes.RelayFormatOpenAI,
		kittypes.RelayFormatOpenAIResponses,
		relayconvert.ResponseStreamOptions{Model: "gpt-4o"},
	)
	require.NoError(t, err)
	results, handled = RelayKitFailResponsesStream(nil, nil, businessState, errors.New("upstream https://secret.example.com/v1 failed"))
	require.True(t, handled)
	require.NotEmpty(t, results)
	payload.Reset()
	for _, result := range results {
		data, marshalErr := common.Marshal(result.Value)
		require.NoError(t, marshalErr)
		payload.Write(data)
	}
	assert.NotContains(t, payload.String(), "secret.example.com")
}
