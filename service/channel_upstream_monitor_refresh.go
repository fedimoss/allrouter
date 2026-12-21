package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// Fixed stripes bound memory while avoiding concurrent SQLite write upgrades
// within this process. The database row lock coordinates different instances.
var upstreamMonitorRefreshLocks = func() [64]chan struct{} {
	var locks [64]chan struct{}
	for i := range locks {
		locks[i] = make(chan struct{}, 1)
	}
	return locks
}()

// Mirror sub2api's two-minute lead, but never refresh before half the
// lifetime of a short-lived access token has elapsed.
func upstreamMonitorRefreshAt(issuedAt, lifetime int64) int64 {
	return issuedAt + lifetime - min(120, lifetime/2)
}

func upstreamMonitorRefreshDue(config upstreammonitor.Config, now time.Time) bool {
	if config.RefreshToken == "" {
		return false
	}
	if config.Authorization() == "" {
		return true
	}
	if config.RefreshAt > 0 {
		return now.Unix() >= config.RefreshAt
	}
	// Manually entered and pre-upgrade Bearers have no expires_in yet.
	// JWT timestamps are untrusted scheduling hints only. The upstream
	// authenticates all requests; an opaque Bearer falls back to JSON 401.
	scheme, token, ok := strings.Cut(config.Authorization(), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || !upstreammonitor.ValidSessionToken(token) {
		return false
	}
	parts := strings.SplitN(token, ".", 4)
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		IssuedAt  int64 `json:"iat"`
		ExpiresAt int64 `json:"exp"`
	}
	if common.Unmarshal(payload, &claims) != nil || claims.ExpiresAt <= 0 {
		return false
	}
	if claims.IssuedAt <= 0 || claims.IssuedAt >= claims.ExpiresAt {
		return now.Unix() >= claims.ExpiresAt-120
	}
	return now.Unix() >= upstreamMonitorRefreshAt(claims.IssuedAt, claims.ExpiresAt-claims.IssuedAt)
}

func fetchUpstreamMonitorWithRefresh(ctx context.Context, target upstreamMonitorResolvedTarget, client *http.Client) (upstreammonitor.Snapshot, upstreammonitor.Config, error) {
	config := target.config
	if !upstreamMonitorRefreshDue(config, upstreamMonitorNow()) {
		snapshot, err := fetchUpstreamMonitor(ctx, client, target.endpoint, config)
		var httpErr *upstreamMonitorHTTPError
		if config.RefreshToken == "" || !errors.As(err, &httpErr) || !httpErr.canRefresh {
			return snapshot, config, err
		}
	}

	updated, err := refreshUpstreamMonitorSession(ctx, target, client)
	if err != nil {
		return upstreammonitor.Snapshot{}, config, err
	}
	// Don't rotate again on a failed retry. The new pair is already saved.
	snapshot, err := fetchUpstreamMonitor(ctx, client, target.endpoint, updated)
	return snapshot, updated, err
}

func refreshUpstreamMonitorSession(ctx context.Context, target upstreamMonitorResolvedTarget, client *http.Client) (upstreammonitor.Config, error) {
	expected := target.config
	lockIdx := sha256.Sum256([]byte(expected.RefreshTokenOrigin + "\x00" + expected.RefreshToken))
	lock := upstreamMonitorRefreshLocks[uint(lockIdx[0])%uint(len(upstreamMonitorRefreshLocks))]
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return upstreammonitor.Config{}, errors.New("Unable to refresh upstream monitor authentication")
	}
	channelID := 0
	if target.channel != nil {
		channelID = target.channel.Id
	}
	return model.RotateUpstreamMonitorSession(ctx, channelID, target.modelName, target.group, expected, func(channel *model.Channel, proxy string, current upstreammonitor.Config) (upstreammonitor.SessionTokens, error) {
		var empty upstreammonitor.SessionTokens
		base := ""
		if channel != nil {
			base = channel.GetBaseURL()
			var settings dto.ChannelSettings
			if channel.Setting != nil && *channel.Setting != "" && common.UnmarshalJsonStr(*channel.Setting, &settings) != nil {
				return empty, errors.New("Invalid channel proxy configuration")
			}
			proxy = settings.Proxy
		}
		resolved, err := upstreammonitor.ResolveEndpoint(base, current.Endpoint)
		if err != nil || resolved != target.endpoint || proxy != target.proxy {
			return empty, model.ErrUpstreamMonitorSessionChanged
		}
		if err := current.Validate(); err != nil {
			return empty, err
		}
		if err := current.CheckHeadersOrigin(resolved); err != nil {
			return empty, err
		}
		// Saving any edit changes RefreshSessionID. A different pair with the
		// same version therefore means another worker already rotated it.
		if current.RefreshToken != expected.RefreshToken || current.Authorization() != expected.Authorization() {
			return empty, nil
		}
		return exchangeUpstreamMonitorToken(ctx, client, resolved, current)
	})
}

const upstreamMonitorMaxRefreshBody = 64 << 10

// sub2api's JWT middleware uses a string code, while the refresh endpoint
// returns a numeric code and a reason. Never forward arbitrary error bodies.
func upstreamMonitorAuthReason(r io.Reader) string {
	var payload struct {
		Code   any    `json:"code"`
		Reason string `json:"reason"`
	}
	if common.DecodeJson(io.LimitReader(r, upstreamMonitorMaxRefreshBody), &payload) != nil {
		return ""
	}
	if payload.Reason == "" {
		payload.Reason, _ = payload.Code.(string)
	}
	switch payload.Reason {
	case "REFRESH_TOKEN_INVALID", "REFRESH_TOKEN_REUSED", "REFRESH_TOKEN_EXPIRED", "TOKEN_REVOKED", "SESSION_BINDING_MISMATCH":
		return payload.Reason
	default:
		return ""
	}
}

func exchangeUpstreamMonitorToken(ctx context.Context, baseClient *http.Client, monitorEndpoint string, config upstreammonitor.Config) (upstreammonitor.SessionTokens, error) {
	var empty upstreammonitor.SessionTokens
	endpoint, err := url.Parse(monitorEndpoint)
	if err != nil {
		return empty, errors.New("Invalid upstream monitor URL")
	}
	// Reuse only the origin. Monitor query parameters can contain secrets.
	endpoint.Path, endpoint.RawPath, endpoint.RawQuery, endpoint.Fragment = "/api/v1/auth/refresh", "", "", ""
	endpoint.ForceQuery = false
	settings := *system_setting.GetFetchSetting()
	if err := common.ValidateURLWithFetchSetting(endpoint.String(), settings.EnableSSRFProtection, settings.AllowPrivateIp, settings.DomainFilterMode, settings.IpFilterMode, settings.DomainList, settings.IpList, settings.AllowedPorts, settings.ApplyIPFilterForDomain); err != nil {
		return empty, errors.New("Upstream monitor URL is blocked by fetch settings")
	}
	if err := config.CheckHeadersOrigin(endpoint.String()); err != nil {
		return empty, err
	}
	body, err := common.Marshal(map[string]string{"refresh_token": config.RefreshToken})
	if err != nil {
		return empty, errors.New("Invalid upstream monitor refresh token")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return empty, errors.New("Invalid upstream monitor URL")
	}
	// Carry browser/session headers such as Cookie and User-Agent, but never an
	// expired Authorization or monitor-specific content length/type/encoding.
	for name, value := range config.Headers {
		switch strings.ToLower(name) {
		case "authorization", "content-type", "content-encoding", "accept", "accept-encoding":
			continue
		}
		request.Header.Set(name, value)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	client := &http.Client{Transport: baseClient.Transport, Timeout: upstreamMonitorRequestTimeout, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	startedAt := upstreamMonitorNow().Unix()
	response, err := client.Do(request)
	if err != nil {
		return empty, errors.New("Unable to reach the upstream monitor refresh endpoint")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		httpErr := &upstreamMonitorHTTPError{status: response.StatusCode, refresh: true}
		switch response.StatusCode {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
			httpErr.reason = upstreamMonitorAuthReason(response.Body)
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			httpErr.retryAfter = parseRetryAfter(response.Header.Get("Retry-After"), upstreamMonitorNow())
		}
		return empty, httpErr
	}
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, upstreamMonitorMaxRefreshBody+1))
	if err != nil {
		return empty, errors.New("Unable to read upstream monitor refresh response")
	}
	invalid := errors.New("Invalid upstream monitor refresh response")
	if len(responseBody) > upstreamMonitorMaxRefreshBody {
		return empty, invalid
	}
	var payload struct {
		Code *int `json:"code"`
		Data struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int64  `json:"expires_in"`
			TokenType    string `json:"token_type"`
		} `json:"data"`
	}
	if common.Unmarshal(responseBody, &payload) != nil || payload.Code == nil || *payload.Code != 0 {
		if reason := upstreamMonitorAuthReason(bytes.NewReader(responseBody)); reason != "" {
			return empty, &upstreamMonitorHTTPError{status: response.StatusCode, refresh: true, reason: reason}
		}
		return empty, invalid
	}
	data := payload.Data
	if !upstreammonitor.ValidSessionToken(data.AccessToken) || !upstreammonitor.ValidSessionToken(data.RefreshToken) ||
		data.ExpiresIn <= 0 || data.ExpiresIn > math.MaxInt64-startedAt || !strings.EqualFold(data.TokenType, "Bearer") {
		return empty, invalid
	}
	return upstreammonitor.SessionTokens{
		AccessToken:  data.AccessToken,
		RefreshToken: data.RefreshToken,
		RefreshAt:    upstreamMonitorRefreshAt(startedAt, data.ExpiresIn),
	}, nil
}
