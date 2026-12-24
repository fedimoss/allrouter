package controller

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type modelGroupMonitorCachedPreview struct {
	Status       string                                  `json:"status"`
	SuccessRate  *float64                                `json:"success_rate,omitempty"`
	AvgTtftMs    *float64                                `json:"avg_ttft_ms,omitempty"`
	AvgLatencyMs *float64                                `json:"avg_latency_ms,omitempty"`
	AvgTps       *float64                                `json:"avg_tps,omitempty"`
	CacheRate    *float64                                `json:"cache_rate,omitempty"`
	Buckets      []service.MarketplaceMonitorBucketPoint `json:"buckets,omitempty"`
	FetchedAt    int64                                   `json:"fetched_at,omitempty"`
	Cached       bool                                    `json:"cached"`
	MatchedItems int                                     `json:"matched_items"`
}

type modelGroupMonitorView struct {
	Model                  string                          `json:"model"`
	Group                  string                          `json:"group"`
	Enabled                bool                            `json:"enabled"`
	Mode                   string                          `json:"mode"`
	Adapter                string                          `json:"adapter"`
	Endpoint               string                          `json:"endpoint"`
	GroupIDs               []int                           `json:"group_ids"`
	Proxy                  string                          `json:"proxy,omitempty"`
	UpstreamModel          string                          `json:"upstream_model,omitempty"`
	UpstreamChannels       []string                        `json:"upstream_channels,omitempty"`
	HeadersConfigured      bool                            `json:"headers_configured"`
	RefreshTokenConfigured bool                            `json:"refresh_token_configured"`
	RefreshAt              int64                           `json:"refresh_at,omitempty"`
	Manual                 *upstreammonitor.ManualMetrics  `json:"manual,omitempty"`
	UpdatedAt              int64                           `json:"updated_at,omitempty"`
	Preview                *modelGroupMonitorCachedPreview `json:"preview,omitempty"`
}

func buildModelGroupMonitorView(cfg upstreammonitor.ModelGroupConfig, snap *upstreammonitor.Snapshot) modelGroupMonitorView {
	view := modelGroupMonitorView{
		Model:                  cfg.Model,
		Group:                  cfg.Group,
		Enabled:                cfg.Enabled,
		Mode:                   cfg.Mode,
		Adapter:                cfg.Config.Adapter,
		Endpoint:               cfg.Config.Endpoint,
		GroupIDs:               cfg.Config.GroupIDs,
		Proxy:                  cfg.Proxy,
		UpstreamModel:          cfg.UpstreamModel,
		UpstreamChannels:       cfg.UpstreamChannels,
		HeadersConfigured:      len(cfg.Config.Headers) > 0,
		RefreshTokenConfigured: cfg.Config.RefreshToken != "",
		RefreshAt:              cfg.Config.RefreshAt,
		Manual:                 cfg.Manual,
		UpdatedAt:              cfg.UpdatedAt,
	}
	if view.GroupIDs == nil {
		view.GroupIDs = []int{}
	}
	if view.UpstreamChannels == nil {
		view.UpstreamChannels = []string{}
	}
	if snap != nil {
		var status service.MarketplaceMonitorStatus
		status.Status = "unknown"
		status.Add(service.MarketplaceMonitorObservation{
			Groups:   []string{cfg.Group},
			Snapshot: *snap,
		})
		view.Preview = &modelGroupMonitorCachedPreview{
			Status:       status.Status,
			SuccessRate:  status.SuccessRate,
			AvgTtftMs:    status.AvgTtftMs,
			AvgLatencyMs: status.AvgLatencyMs,
			AvgTps:       status.AvgTps,
			CacheRate:    status.CacheRate,
			Buckets:      status.Buckets,
			FetchedAt:    snap.FetchedAt,
			Cached:       snap.Cached,
			MatchedItems: len(snap.Items),
		}
	}
	return view
}

type legacyChannelMonitorView struct {
	ChannelID              int                 `json:"channel_id"`
	ChannelName            string              `json:"channel_name"`
	ChannelStatus          int                 `json:"channel_status"`
	Enabled                bool                `json:"enabled"`
	Adapter                string              `json:"adapter"`
	Endpoint               string              `json:"endpoint"`
	GroupIDs               []int               `json:"group_ids"`
	HeadersConfigured      bool                `json:"headers_configured"`
	RefreshTokenConfigured bool                `json:"refresh_token_configured"`
	RefreshAt              int64               `json:"refresh_at,omitempty"`
	ModelGroups            map[string][]string `json:"model_groups"`
}

// GetChannelMonitorCatalog lists all configured (model, group) monitors with
// non-blocking cached previews, all available site (model -> groups) pairs,
// any legacy channel-level monitors still stored from the old channel modal,
// and current Redis/sync settings.
func GetChannelMonitorCatalog(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()

	configs, err := model.ListModelGroupUpstreamMonitorConfigs(ctx)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	available, err := model.ListAvailableModelGroups(ctx)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	legacyList, err := model.ListAllChannelUpstreamMonitors(ctx)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	views := make([]modelGroupMonitorView, 0, len(configs))
	local := newLocalMonitorReader(true)
	for _, cfg := range configs {
		var snapPtr *upstreammonitor.Snapshot
		if cfg.Mode == "local" && cfg.Enabled && cfg.Validate() == nil {
			if snapshot, err := local(cfg.Model, cfg.Group); err == nil {
				snapPtr = &snapshot
			}
		} else if snap, ok := service.ReadCachedModelGroupUpstreamMonitor(ctx, cfg); ok {
			snapCopy := snap
			snapPtr = &snapCopy
		}
		views = append(views, buildModelGroupMonitorView(cfg, snapPtr))
	}

	legacyViews := make([]legacyChannelMonitorView, 0, len(legacyList))
	for _, item := range legacyList {
		chName := ""
		chStatus := 0
		endpoint := item.Config.Endpoint
		if item.Channel != nil {
			chName = item.Channel.Name
			chStatus = item.Channel.Status
			if resolved, err := upstreammonitor.ResolveEndpoint(item.Channel.GetBaseURL(), item.Config.Endpoint); err == nil {
				endpoint = resolved
			}
		}
		groupIDs := item.Config.GroupIDs
		if groupIDs == nil {
			groupIDs = []int{}
		}
		legacyViews = append(legacyViews, legacyChannelMonitorView{
			ChannelID:              item.ChannelID,
			ChannelName:            chName,
			ChannelStatus:          chStatus,
			Enabled:                item.Config.Enabled,
			Adapter:                item.Config.Adapter,
			Endpoint:               endpoint,
			GroupIDs:               groupIDs,
			HeadersConfigured:      len(item.Config.Headers) > 0,
			RefreshTokenConfigured: item.Config.RefreshToken != "",
			RefreshAt:              item.Config.RefreshAt,
			ModelGroups:            item.ModelGroups,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"configs":                 views,
			"legacy_channel_monitors": legacyViews,
			"model_groups":            available,
			"sync_info":               service.GetUpstreamMonitorSyncInfo(),
		},
	})
}

func SaveChannelMonitorConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var req *struct {
		Model             string                         `json:"model"`
		Group             string                         `json:"group"`
		Enabled           bool                           `json:"enabled"`
		Mode              string                         `json:"mode"`
		Adapter           string                         `json:"adapter"`
		Endpoint          string                         `json:"endpoint"`
		GroupIDs          []int                          `json:"group_ids"`
		Headers           map[string]string              `json:"headers,omitempty"`
		RefreshToken      string                         `json:"refresh_token,omitempty"`
		Proxy             string                         `json:"proxy,omitempty"`
		UpstreamModel     string                         `json:"upstream_model,omitempty"`
		UpstreamChannels  []string                       `json:"upstream_channels,omitempty"`
		Manual            *upstreammonitor.ManualMetrics `json:"manual,omitempty"`
		KeepHeaders       bool                           `json:"keep_headers"`
		ClearRefreshToken bool                           `json:"clear_refresh_token"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil || common.Unmarshal(body, &req) != nil || req == nil {
		common.ApiErrorMsg(c, "Invalid upstream monitor configuration")
		return
	}

	cfg := upstreammonitor.ModelGroupConfig{
		Model:            req.Model,
		Group:            req.Group,
		Enabled:          req.Enabled,
		Mode:             req.Mode,
		Proxy:            req.Proxy,
		UpstreamModel:    req.UpstreamModel,
		UpstreamChannels: req.UpstreamChannels,
		Manual:           req.Manual,
		Config: upstreammonitor.Config{
			Enabled:      req.Enabled && (req.Mode == "" || req.Mode == "upstream"),
			Adapter:      req.Adapter,
			Endpoint:     req.Endpoint,
			GroupIDs:     req.GroupIDs,
			Headers:      req.Headers,
			RefreshToken: req.RefreshToken,
		},
	}

	saved, err := model.SaveModelGroupUpstreamMonitorConfig(cfg, req.KeepHeaders, req.ClearRefreshToken)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if saved.Enabled && saved.Mode == "upstream" {
		service.TriggerModelGroupUpstreamMonitorWarmup(saved)
	}
	var snapPtr *upstreammonitor.Snapshot
	if saved.Mode == "local" && saved.Enabled {
		if snapshot, err := newLocalMonitorReader(false)(saved.Model, saved.Group); err == nil {
			snapPtr = &snapshot
		}
	} else if snap, ok := service.ReadCachedModelGroupUpstreamMonitor(c.Request.Context(), saved); ok {
		snapCopy := snap
		snapPtr = &snapCopy
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    buildModelGroupMonitorView(saved, snapPtr),
	})
}

func DeleteChannelMonitorConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	modelName := strings.TrimSpace(c.Query("model"))
	group := strings.TrimSpace(c.Query("group"))
	if modelName == "" || group == "" {
		common.ApiErrorMsg(c, "model and group are required")
		return
	}
	if err := model.DeleteModelGroupUpstreamMonitorConfig(modelName, group); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func PreviewChannelMonitorConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	modelName := strings.TrimSpace(c.Query("model"))
	group := strings.TrimSpace(c.Query("group"))
	if modelName == "" || group == "" {
		common.ApiErrorMsg(c, "model and group are required")
		return
	}
	cfg, found, err := model.GetModelGroupUpstreamMonitorConfig(modelName, group)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !found {
		common.ApiErrorMsg(c, "Channel monitor configuration not found")
		return
	}
	var snap upstreammonitor.Snapshot
	if cfg.Mode == "local" && cfg.Enabled && cfg.Validate() == nil {
		snap, err = newLocalMonitorReader(false)(cfg.Model, cfg.Group)
	} else {
		snap, err = service.FetchModelGroupUpstreamMonitor(c.Request.Context(), cfg)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": snap})
}

func SyncChannelMonitorsNow(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	count, err := service.TriggerUpstreamMonitorSyncNow(c.Request.Context())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"synced_endpoints": count,
			"sync_info":        service.GetUpstreamMonitorSyncInfo(),
		},
	})
}

func MigrateLegacyChannelMonitor(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	channelID, err := strconv.Atoi(c.Param("channel_id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorMsg(c, "Invalid channel ID")
		return
	}
	migrated, err := model.MigrateLegacyChannelUpstreamMonitor(c.Request.Context(), channelID, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for _, cfg := range migrated {
		if cfg.Enabled && cfg.Mode == "upstream" {
			service.TriggerModelGroupUpstreamMonitorWarmup(cfg)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"migrated_count": len(migrated),
		},
	})
}

func DeleteLegacyChannelMonitor(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	channelID, err := strconv.Atoi(c.Param("channel_id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorMsg(c, "Invalid channel ID")
		return
	}
	if err := model.DeleteChannelUpstreamMonitorConfig(channelID); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
