package common

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/tidwall/gjson"
)

// PublicError returns the error suitable for a response or a stored failure
// shown to users. Network and transport diagnostics are replaced with a stable
// public message; callers keep the original error for retry and server logs.
func PublicError(err error) error {
	if err == nil {
		return nil
	}
	if kitutil.IsNetworkError(err) {
		return errors.New(kitutil.NetworkErrorMessage)
	}
	return err
}

// PublicErrorText handles a failure that a provider or an older record
// supplies as text.
func PublicErrorText(message string) string { return kitutil.PublicErrorText(message) }

// PublicErrorFieldsJSON protects diagnostic fields in stored records. Keep
// other fields byte-for-byte, including configured URLs and large integers.
func PublicErrorFieldsJSON(raw string) string {
	if raw == "" {
		return raw
	}
	if !kitutil.Valid(StringToByteSlice(raw)) {
		if PublicErrorText(raw) != raw {
			return "{}"
		}
		return raw
	}

	var out strings.Builder
	last := 0
	replace := func(value gjson.Result, replacement string) {
		out.WriteString(raw[last:value.Index])
		out.WriteString(replacement)
		last = value.Index + len(value.Raw)
	}
	var visit func(gjson.Result, bool)
	visit = func(value gjson.Result, diagnostic bool) {
		switch value.Type {
		case gjson.JSON:
			value.ForEach(func(key, child gjson.Result) bool {
				switch strings.ToLower(key.Str) {
				case "error", "errors", "end_error", "plugin_errors", "database_error", "error_message", "errormessage",
					"last_error", "lasterror", "error_description", "reason", "fail_reason", "failreason",
					"status_reason", "reject_reason", "message", "detail", "description", "content_parts":
					visit(child, true)
				case "address", "host", "hostname", "ip", "port", "url", "endpoint":
					// A transport error can be the object itself, with the
					// connection coordinates alongside its message.
					message := value.Get("message").Str
					if diagnostic || PublicErrorText(message) != message {
						replace(child, "null")
					}
				case "result":
					// Task APIs also use result for a successful asset URL.
					if child.Type == gjson.String && !strings.HasPrefix(child.Str, "http://") && !strings.HasPrefix(child.Str, "https://") && !strings.HasPrefix(child.Str, "data:") {
						visit(child, true)
					} else {
						visit(child, diagnostic)
					}
				default:
					visit(child, diagnostic)
				}
				return true
			})
		case gjson.String:
			if diagnostic {
				if public := PublicErrorText(value.Str); public != value.Str {
					replace(value, strconv.Quote(public))
				}
			}
		}
	}
	root := gjson.Parse(raw)
	visit(root, root.Type == gjson.String)
	if last == 0 {
		return raw
	}
	out.WriteString(raw[last:])
	return out.String()
}
