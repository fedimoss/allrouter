package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"golang.org/x/sync/singleflight"
)

const upstreamMonitorMaxBody = 8 << 20
const upstreamMonitorCacheTTL = 30 * time.Second

type upstreamMonitorCacheEntry struct {
	key      [32]byte
	snapshot upstreammonitor.Snapshot
	expires  time.Time
}

var upstreamMonitorCache = struct {
	sync.Mutex
	entries map[int]upstreamMonitorCacheEntry
}{entries: make(map[int]upstreamMonitorCacheEntry)}

var upstreamMonitorRequests singleflight.Group

// FetchChannelUpstreamMonitor only sends explicitly configured monitor headers.
// Relay API keys and header overrides are deliberately not inherited. A short
// bounded cache is shared by channels with the same ID in this process.
func FetchChannelUpstreamMonitor(ctx context.Context, channel *model.Channel, config upstreammonitor.Config) (upstreammonitor.Snapshot, error) {
	config.Normalize()
	if err := config.Validate(); err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	if !config.Enabled {
		return upstreammonitor.Snapshot{}, errors.New("Upstream monitoring is disabled")
	}
	endpoint, err := upstreammonitor.ResolveEndpoint(channel.GetBaseURL(), config.Endpoint)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	if err := config.CheckHeadersOrigin(endpoint); err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	// GetSetting repairs invalid settings by saving the channel. Monitoring is a
	// read-only operation, so parse locally and leave invalid data untouched.
	var channelSettings dto.ChannelSettings
	if channel.Setting != nil && *channel.Setting != "" && common.UnmarshalJsonStr(*channel.Setting, &channelSettings) != nil {
		return upstreammonitor.Snapshot{}, errors.New("Invalid channel proxy configuration")
	}
	proxy := channelSettings.Proxy
	settings := *system_setting.GetFetchSetting()
	fingerprint, err := common.Marshal([]any{config, endpoint, proxy, settings})
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	key := sha256.Sum256(fingerprint)
	result := upstreamMonitorRequests.DoChan(fmt.Sprintf("%d:%x", channel.Id, key), func() (any, error) {
		upstreamMonitorCache.Lock()
		entry, found := upstreamMonitorCache.entries[channel.Id]
		upstreamMonitorCache.Unlock()
		if found && entry.key == key && time.Now().Before(entry.expires) {
			snapshot := entry.snapshot
			snapshot.Cached = true
			return snapshot, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := common.ValidateURLWithFetchSetting(endpoint, settings.EnableSSRFProtection, settings.AllowPrivateIp, settings.DomainFilterMode, settings.IpFilterMode, settings.DomainList, settings.IpList, settings.AllowedPorts, settings.ApplyIPFilterForDomain); err != nil {
			return nil, errors.New("Upstream monitor URL is blocked by fetch settings")
		}
		baseClient, err := NewProxyHttpClient(proxy)
		if err != nil {
			return nil, errors.New("Invalid channel proxy configuration")
		}
		snapshot, err := fetchUpstreamMonitor(fetchCtx, baseClient, endpoint, config)
		if err != nil {
			return nil, err
		}
		upstreamMonitorCache.Lock()
		// Bound both retention and cardinality; snapshots can include history.
		for id, old := range upstreamMonitorCache.entries {
			if time.Now().After(old.expires) {
				delete(upstreamMonitorCache.entries, id)
			}
		}
		if len(upstreamMonitorCache.entries) >= 32 {
			for id := range upstreamMonitorCache.entries {
				delete(upstreamMonitorCache.entries, id)
				break
			}
		}
		upstreamMonitorCache.entries[channel.Id] = upstreamMonitorCacheEntry{key: key, snapshot: snapshot, expires: time.Now().Add(upstreamMonitorCacheTTL)}
		upstreamMonitorCache.Unlock()
		return snapshot, nil
	})
	select {
	case <-ctx.Done():
		return upstreammonitor.Snapshot{}, ctx.Err()
	case value := <-result:
		if value.Err != nil {
			return upstreammonitor.Snapshot{}, value.Err
		}
		return value.Val.(upstreammonitor.Snapshot), nil
	}
}

func fetchUpstreamMonitor(ctx context.Context, baseClient *http.Client, endpoint string, config upstreammonitor.Config) (upstreammonitor.Snapshot, error) {
	// Disable redirects and the cookie jar so monitor credentials cannot follow
	// a redirect, and login HTML cannot be mistaken for an empty healthy result.
	client := &http.Client{Transport: baseClient.Transport, Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return upstreammonitor.Snapshot{}, errors.New("Invalid upstream monitor URL")
	}
	request.Header.Set("Accept", "application/json")
	for name, value := range config.Headers {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		// Do not expose URLs (which may contain query tokens), headers, or bodies.
		return upstreammonitor.Snapshot{}, errors.New("Unable to fetch upstream monitor data; check URL, authentication and network")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return upstreammonitor.Snapshot{}, fmt.Errorf("Upstream monitor HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, upstreamMonitorMaxBody+1))
	if err != nil {
		return upstreammonitor.Snapshot{}, errors.New("Unable to read upstream monitor response")
	}
	if len(body) > upstreamMonitorMaxBody {
		return upstreammonitor.Snapshot{}, errors.New("Upstream monitor response exceeds 8 MiB")
	}
	snapshot, err := upstreammonitor.Parse(config.Adapter, body)
	if err != nil {
		return upstreammonitor.Snapshot{}, err
	}
	filtered := upstreammonitor.FilterGroups(*snapshot, config.GroupIDs)
	filtered.FetchedAt = time.Now().Unix()
	return filtered, nil
}
