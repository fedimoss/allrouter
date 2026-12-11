package common

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeepCopyRawMessageCompatibility(t *testing.T) {
	type request struct {
		Input    json.RawMessage
		Empty    json.RawMessage
		Absent   json.RawMessage
		Nested   []json.RawMessage
		Metadata map[string]any
		Count    *int
		Stream   *bool
	}
	zero, disabled := 0, false
	source := &request{
		Input:    json.RawMessage(`{"temperature":0,"stream":false}`),
		Empty:    json.RawMessage{},
		Nested:   []json.RawMessage{json.RawMessage(`{"value":1}`)},
		Metadata: map[string]any{"raw": json.RawMessage(`{"value":2}`), "list": []any{"original"}},
		Count:    &zero, Stream: &disabled,
	}
	first, err := DeepCopy(source)
	require.NoError(t, err)
	require.Equal(t, source, first)
	second, err := DeepCopy(source)
	require.NoError(t, err)
	first.Input[0] = '['
	first.Nested[0][0] = '['
	first.Metadata["raw"].(json.RawMessage)[0] = '['
	first.Metadata["list"].([]any)[0] = "changed"
	*first.Count, *first.Stream = 7, true
	require.Equal(t, source, second, "mutating the first retry must preserve source and subsequent retries")
	source.Input[1] = 'X'
	require.NotEqual(t, source.Input, second.Input)
	require.Nil(t, second.Absent)
	require.NotNil(t, second.Empty)
	require.Zero(t, *second.Count)
	require.False(t, *second.Stream)
}

func TestDeepCopyNilSourceCompatibility(t *testing.T) {
	var source *json.RawMessage
	clone, err := DeepCopy(source)
	require.Nil(t, clone)
	require.EqualError(t, err, "copy source cannot be nil")
}
