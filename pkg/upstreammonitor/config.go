package upstreammonitor

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/http/httpguts"
)

func (c *Config) Normalize() {
	c.Adapter = strings.TrimSpace(c.Adapter)
	if c.Adapter == "" {
		c.Adapter = "auto"
	}
	c.Endpoint = strings.TrimSpace(c.Endpoint)
	c.RefreshToken = strings.TrimSpace(c.RefreshToken)
	seen := make(map[int]bool)
	ids := make([]int, 0, len(c.GroupIDs))
	for _, id := range c.GroupIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	c.GroupIDs = ids
}

func (c Config) Validate() error {
	switch c.Adapter {
	case "auto", "sub2api_matrix", "sub2api_quality", "normalized":
	default:
		return errors.New("Unsupported upstream monitor format")
	}
	if c.Endpoint != "" {
		if _, err := ResolveEndpoint("https://channel.invalid", c.Endpoint); err != nil {
			return err
		}
	} else if c.Enabled {
		return errors.New("Upstream monitor URL is required")
	}
	if len(c.GroupIDs) > 200 {
		return errors.New("Too many upstream group IDs")
	}
	for _, id := range c.GroupIDs {
		if id <= 0 {
			return errors.New("Upstream group IDs must be positive integers")
		}
	}
	if len(c.Headers) > 20 {
		return errors.New("Too many upstream monitor headers")
	}
	if c.RefreshToken != "" && !ValidSessionToken(c.RefreshToken) {
		return errors.New("Invalid upstream monitor refresh token")
	}
	seenHeaders := make(map[string]bool, len(c.Headers))
	for name, value := range c.Headers {
		if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) || len(name)+len(value) > 16384 {
			return errors.New("Invalid upstream monitor header")
		}
		canonicalName := strings.ToLower(name)
		if seenHeaders[canonicalName] {
			return errors.New("Invalid upstream monitor header")
		}
		seenHeaders[canonicalName] = true
		switch strings.ToLower(name) {
		case "host", "connection", "content-length", "transfer-encoding", "proxy-authorization", "proxy-connection", "upgrade", "trailer", "te":
			return errors.New("Unsupported upstream monitor header")
		}
	}
	return nil
}

var ErrAuthenticationOrigin = errors.New("Monitor authentication must be replaced when the target origin changes")

func EndpointOrigin(endpoint string) (string, error) {
	resolved, err := ResolveEndpoint("", endpoint)
	if err != nil {
		return "", err
	}
	u, _ := url.Parse(resolved)
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return strings.ToLower(u.Scheme + "://" + u.Hostname() + ":" + port), nil
}

// CheckHeadersOrigin must run before reading cached results or issuing requests.
// Unknown origins from legacy configurations require explicitly re-entering the
// headers; inferring an origin after a BaseURL edit could disclose credentials.
func (c Config) CheckHeadersOrigin(endpoint string) error {
	if len(c.Headers) == 0 && c.RefreshToken == "" {
		return nil
	}
	origin, err := EndpointOrigin(endpoint)
	if err != nil {
		return err
	}
	if (len(c.Headers) > 0 && c.HeadersOrigin != origin) || (c.RefreshToken != "" && c.RefreshTokenOrigin != origin) {
		return ErrAuthenticationOrigin
	}
	return nil
}

// ValidSessionToken accepts opaque tokens without whitespace, control bytes,
// or unbounded input. Access tokens must also be safe in a Bearer header.
func ValidSessionToken(token string) bool {
	if len(token) == 0 || len(token) > 8192 {
		return false
	}
	for i := range token {
		if token[i] <= ' ' || token[i] >= 127 {
			return false
		}
	}
	return true
}

func (c Config) Authorization() string {
	for name, value := range c.Headers {
		if strings.EqualFold(name, "Authorization") {
			return value
		}
	}
	return ""
}

// SetAccessToken replaces a case-insensitive Authorization header without
// mutating the caller's map (which may be used by another in-flight request).
func (c *Config) SetAccessToken(token string, origin string) {
	headers := make(map[string]string, len(c.Headers)+1)
	for name, value := range c.Headers {
		if !strings.EqualFold(name, "Authorization") {
			headers[name] = value
		}
	}
	headers["Authorization"] = "Bearer " + token
	c.Headers = headers
	c.HeadersOrigin = origin
}

// Root-relative paths resolve against the channel's origin, even if its API
// base URL contains /v1. Credentials must be explicitly supplied as headers.
func ResolveEndpoint(baseURL, endpoint string) (string, error) {
	invalid := errors.New("Upstream monitor URL must be HTTP(S) or a root-relative path without credentials or fragment")
	if len(endpoint) > 4096 || strings.ContainsAny(endpoint, "\\\r\n\t") {
		return "", invalid
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return "", invalid
	}
	if !u.IsAbs() {
		if !strings.HasPrefix(endpoint, "/") || strings.HasPrefix(endpoint, "//") || u.Host != "" {
			return "", invalid
		}
		base, err := url.Parse(baseURL)
		if err != nil || base.User != nil {
			return "", invalid
		}
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return "", invalid
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", invalid
		}
	}
	return u.String(), nil
}
