package common

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublicErrorFieldsJSONSanitizesStreamDiagnostics(t *testing.T) {
	raw := `{"stream_status":{"status":"error","end_reason":"scanner_error","end_error":"read tcp backend.test:8080: i/o timeout","errors":["dial tcp backend.test:8080: i/o timeout","Overloaded"]}}`
	want := `{"stream_status":{"status":"error","end_reason":"scanner_error","end_error":"Network connection failed or server not responding","errors":["Network connection failed or server not responding","Overloaded"]}}`
	require.JSONEq(t, want, PublicErrorFieldsJSON(raw))
}

func TestPublicErrorFieldsJSONPreservesNonDiagnosticFields(t *testing.T) {
	raw := `{"models":"gpt-4o","large_id":9007199254740993,"stream_status":{"status":"error","end_error":"EOF","errors":["Overloaded"]}}`
	got := PublicErrorFieldsJSON(raw)
	assert.Contains(t, got, `"models":"gpt-4o"`)
	assert.Contains(t, got, `"large_id":9007199254740993`)
	assert.Contains(t, got, `"end_error":"EOF"`)
}

func TestPublicErrorFieldsJSONRejectsBareNetworkDiagnostic(t *testing.T) {
	assert.Equal(t, "{}", PublicErrorFieldsJSON("dial tcp 10.0.0.8:8080: connect: connection refused"))
}

func TestPublicErrorReplacesNetworkDetails(t *testing.T) {
	networkErr := &url.Error{Op: "Post", URL: "https://secret-upstream.test/v1/chat", Err: errors.New("i/o timeout")}
	assert.Equal(t, kitutil.NetworkErrorMessage, PublicError(networkErr).Error())

	businessErr := errors.New("model not found")
	assert.Equal(t, businessErr, PublicError(businessErr))
	assert.Nil(t, PublicError(nil))
}

func TestPublicErrorTextOnlyReplacesNetworkFailures(t *testing.T) {
	assert.Equal(t, kitutil.NetworkErrorMessage, PublicErrorText("dial tcp backend.test:8080: i/o timeout"))
	assert.Equal(t, "rate limit exceeded", PublicErrorText("rate limit exceeded"))
	if !strings.Contains(PublicErrorText("read tcp [2001:db8::1]:443: i/o timeout"), "Network") {
		t.Fatal("expected IPv6 transport error to be replaced")
	}
}
