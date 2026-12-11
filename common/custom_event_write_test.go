package common

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

type eventErrorWriter struct {
	calls  int
	failAt int
	err    error
}

func (w *eventErrorWriter) Write(payload []byte) (int, error) {
	w.calls++
	if w.calls == w.failAt {
		return 0, w.err
	}
	return len(payload), nil
}

func TestCustomEventPropagatesWriteErrors(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		writer := &eventErrorWriter{failAt: failAt, err: io.ErrClosedPipe}
		err := encode(writer, CustomEvent{Data: "data: hello"})
		require.True(t, errors.Is(err, io.ErrClosedPipe))
		require.Equal(t, failAt, writer.calls)
	}
}

func TestCustomEventSuccessfulFramingCompatibility(t *testing.T) {
	for _, test := range []struct{ data, expected string }{
		{"data: hello", "data: hello\n\n"},
		{"data: hello\r\nworld", "data: hello\\r\nworld\n\n"},
		{"event: ping\n\n", "event: ping\n\n"},
	} {
		var buf bytes.Buffer
		require.NoError(t, encode(&buf, CustomEvent{Data: test.data}))
		require.Equal(t, test.expected, buf.String())
	}
}
