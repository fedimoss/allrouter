package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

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

func fetchUpstreamMonitorWithRefresh(ctx context.Context, channel *model.Channel, client *http.Client, endpoint string, config upstreammonitor.Config) (upstreammonitor.Snapshot, upstreammonitor.Config, error) {
	if config.RefreshToken == "" {
		snapshot, err := fetchUpstreamMonitor(ctx, client, endpoint, config)
		return snapshot, config, err
	}
	var snapshot upstreammonitor.Snapshot
	var err error
	if config.Authorization() != "" {
		snapshot, err = fetchUpstreamMonitor(ctx, client, endpoint, config)
		var httpError *upstreamMonitorHTTPError
		if !errors.As(err, &httpError) || !httpError.canRefresh {
			return snapshot, config, err
		}
	}

	updated, err := refreshUpstreamMonitorSession(ctx, channel, endpoint, config)
	if err != nil {
		return upstreammonitor.Snapshot{}, config, err
	}
	// Never repeat refresh for a failed retry. New tokens are already saved even
	// if this monitor read fails, so the next request can use the rotated pair.
	snapshot, err = fetchUpstreamMonitor(ctx, client, endpoint, updated)
	return snapshot, updated, err
}

func fetchModelGroupUpstreamMonitorWithRefresh(ctx context.Context, modelName, group string, client *http.Client, endpoint, proxy string, config upstreammonitor.Config) (upstreammonitor.Snapshot, upstreammonitor.Config, error) {
	if config.RefreshToken == "" {
		snapshot, err := fetchUpstreamMonitor(ctx, client, endpoint, config)
		return snapshot, config, err
	}
	var snapshot upstreammonitor.Snapshot
	var err error
	if config.Authorization() != "" {
		snapshot, err = fetchUpstreamMonitor(ctx, client, endpoint, config)
		var httpError *upstreamMonitorHTTPError
		if !errors.As(err, &httpError) || !httpError.canRefresh {
			return snapshot, config, err
		}
	}

	lockIdx := sha256.Sum256([]byte(modelName + "\x00" + group))
	lock := upstreamMonitorRefreshLocks[uint(lockIdx[0])%uint(len(upstreamMonitorRefreshLocks))]
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return upstreammonitor.Snapshot{}, config, errors.New("Unable to refresh upstream monitor authentication")
	}

	updatedRecord, err := model.RotateModelGroupUpstreamMonitorSession(ctx, modelName, group, config.RefreshSessionID, func(current upstreammonitor.ModelGroupConfig) (string, string, error) {
		resolved, err := upstreammonitor.ResolveEndpoint("", current.Config.Endpoint)
		if err != nil || resolved != endpoint || current.Proxy != proxy {
			return "", "", model.ErrUpstreamMonitorSessionChanged
		}
		if err := current.Config.CheckHeadersOrigin(resolved); err != nil {
			return "", "", err
		}
		preview := current.Config
		preview.SetAccessToken("validation", current.Config.RefreshTokenOrigin)
		if err := preview.Validate(); err != nil {
			return "", "", err
		}
		oldCopy, currentCopy := config, current.Config
		oldCopy.SetAccessToken("comparison", "")
		currentCopy.SetAccessToken("comparison", "")
		oldCopy.RefreshToken, currentCopy.RefreshToken = "", ""
		oldBytes, _ := common.Marshal(oldCopy)
		currentBytes, _ := common.Marshal(currentCopy)
		if sha256.Sum256(oldBytes) != sha256.Sum256(currentBytes) {
			return "", "", model.ErrUpstreamMonitorSessionChanged
		}
		if current.Config.RefreshToken != config.RefreshToken || current.Config.Authorization() != config.Authorization() {
			return "", "", nil
		}
		refreshClient, err := NewProxyHttpClient(current.Proxy)
		if err != nil {
			return "", "", errors.New("Invalid channel proxy configuration")
		}
		return exchangeUpstreamMonitorToken(ctx, refreshClient, resolved, current.Config)
	})
	if err != nil {
		return upstreammonitor.Snapshot{}, config, err
	}
	snapshot, err = fetchUpstreamMonitor(ctx, client, endpoint, updatedRecord.Config)
	return snapshot, updatedRecord.Config, err
}

func refreshUpstreamMonitorSession(ctx context.Context, channel *model.Channel, endpoint string, expected upstreammonitor.Config) (upstreammonitor.Config, error) {
	lock := upstreamMonitorRefreshLocks[uint(channel.Id)%uint(len(upstreamMonitorRefreshLocks))]
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return upstreammonitor.Config{}, errors.New("Unable to refresh upstream monitor authentication")
	}
	updated, err := model.RotateChannelUpstreamMonitorSession(ctx, channel.Id, expected.RefreshSessionID, func(currentChannel *model.Channel, current upstreammonitor.Config) (string, string, error) {
		resolved, err := upstreammonitor.ResolveEndpoint(currentChannel.GetBaseURL(), current.Endpoint)
		if err != nil || resolved != endpoint {
			return "", "", model.ErrUpstreamMonitorSessionChanged
		}
		if err := current.Validate(); err != nil {
			return "", "", err
		}
		if err := current.CheckHeadersOrigin(resolved); err != nil {
			return "", "", err
		}
		// Validate the future Authorization slot before consuming a one-time
		// refresh token (for example, a full custom-header configuration).
		preview := current
		preview.SetAccessToken("validation", current.RefreshTokenOrigin)
		if err := preview.Validate(); err != nil {
			return "", "", err
		}
		// Edits to headers, proxy, grouping, or format invalidate the old request.
		// A preceding refresh may only replace Authorization and refresh_token.
		oldCopy, currentCopy := expected, current
		oldCopy.SetAccessToken("comparison", "")
		currentCopy.SetAccessToken("comparison", "")
		oldCopy.RefreshToken, currentCopy.RefreshToken = "", ""
		oldBytes, _ := common.Marshal(oldCopy)
		currentBytes, _ := common.Marshal(currentCopy)
		if sha256.Sum256(oldBytes) != sha256.Sum256(currentBytes) || !sameUpstreamMonitorProxy(channel, currentChannel) {
			return "", "", model.ErrUpstreamMonitorSessionChanged
		}
		if current.RefreshToken != expected.RefreshToken || current.Authorization() != expected.Authorization() {
			return "", "", nil // Another request already persisted the rotated pair.
		}
		var channelSettings dto.ChannelSettings
		if currentChannel.Setting != nil && *currentChannel.Setting != "" && common.UnmarshalJsonStr(*currentChannel.Setting, &channelSettings) != nil {
			return "", "", errors.New("Invalid channel proxy configuration")
		}
		client, err := NewProxyHttpClient(channelSettings.Proxy)
		if err != nil {
			return "", "", errors.New("Invalid channel proxy configuration")
		}
		return exchangeUpstreamMonitorToken(ctx, client, resolved, current)
	})
	return updated, err
}

func sameUpstreamMonitorProxy(first, second *model.Channel) bool {
	var a, b dto.ChannelSettings
	if first.Setting != nil && *first.Setting != "" && common.UnmarshalJsonStr(*first.Setting, &a) != nil {
		return false
	}
	if second.Setting != nil && *second.Setting != "" && common.UnmarshalJsonStr(*second.Setting, &b) != nil {
		return false
	}
	return a.Proxy == b.Proxy
}

func exchangeUpstreamMonitorToken(ctx context.Context, baseClient *http.Client, monitorEndpoint string, config upstreammonitor.Config) (string, string, error) {
	failure := errors.New("Unable to refresh upstream monitor authentication; update the refresh token or sign in again")
	endpoint, err := url.Parse(monitorEndpoint)
	if err != nil {
		return "", "", failure
	}
	// Reuse only the origin. Monitor query parameters can contain secrets.
	endpoint.Path, endpoint.RawPath, endpoint.RawQuery, endpoint.Fragment = "/api/v1/auth/refresh", "", "", ""
	endpoint.ForceQuery = false
	settings := *system_setting.GetFetchSetting()
	if err := common.ValidateURLWithFetchSetting(endpoint.String(), settings.EnableSSRFProtection, settings.AllowPrivateIp, settings.DomainFilterMode, settings.IpFilterMode, settings.DomainList, settings.IpList, settings.AllowedPorts, settings.ApplyIPFilterForDomain); err != nil {
		return "", "", errors.New("Upstream monitor URL is blocked by fetch settings")
	}
	if err := config.CheckHeadersOrigin(endpoint.String()); err != nil {
		return "", "", err
	}
	body, err := common.Marshal(map[string]string{"refresh_token": config.RefreshToken})
	if err != nil {
		return "", "", failure
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return "", "", failure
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
	response, err := client.Do(request)
	if err != nil {
		return "", "", failure
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", "", failure
	}
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || len(responseBody) > 64<<10 {
		return "", "", failure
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
	if common.Unmarshal(responseBody, &payload) != nil || payload.Code == nil || *payload.Code != 0 ||
		!upstreammonitor.ValidSessionToken(payload.Data.AccessToken) || !upstreammonitor.ValidSessionToken(payload.Data.RefreshToken) ||
		payload.Data.ExpiresIn <= 0 || !strings.EqualFold(payload.Data.TokenType, "Bearer") {
		return "", "", failure
	}
	return payload.Data.AccessToken, payload.Data.RefreshToken, nil
}
