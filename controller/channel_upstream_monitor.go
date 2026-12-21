package controller

import (
	"io"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type channelUpstreamMonitorConfigView struct {
	Enabled                bool   `json:"enabled"`
	Adapter                string `json:"adapter"`
	Endpoint               string `json:"endpoint"`
	GroupIDs               []int  `json:"group_ids"`
	HeadersConfigured      bool   `json:"headers_configured"`
	RefreshTokenConfigured bool   `json:"refresh_token_configured"`
	RefreshAt              int64  `json:"refresh_at,omitempty"`
}

func upstreamMonitorConfigView(config upstreammonitor.Config) channelUpstreamMonitorConfigView {
	return channelUpstreamMonitorConfigView{
		Enabled:                config.Enabled,
		Adapter:                config.Adapter,
		Endpoint:               config.Endpoint,
		GroupIDs:               config.GroupIDs,
		HeadersConfigured:      len(config.Headers) > 0,
		RefreshTokenConfigured: config.RefreshToken != "",
		RefreshAt:              config.RefreshAt,
	}
}

func upstreamMonitorChannel(c *gin.Context) (*model.Channel, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid channel ID")
		return nil, false
	}
	channel, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiErrorMsg(c, "Channel not found")
		return nil, false
	}
	return channel, true
}

func GetChannelUpstreamMonitorConfig(c *gin.Context) {
	channel, ok := upstreamMonitorChannel(c)
	if !ok {
		return
	}
	config, err := model.GetChannelUpstreamMonitorConfig(channel.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": upstreamMonitorConfigView(config)})
}

func SaveChannelUpstreamMonitorConfig(c *gin.Context) {
	channel, ok := upstreamMonitorChannel(c)
	if !ok {
		return
	}
	var request *struct {
		upstreammonitor.Config
		KeepHeaders       bool `json:"keep_headers"`
		ClearRefreshToken bool `json:"clear_refresh_token"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil || common.Unmarshal(body, &request) != nil || request == nil {
		common.ApiErrorMsg(c, "Invalid upstream monitor configuration")
		return
	}
	if err := model.SaveChannelUpstreamMonitorConfig(channel.Id, request.Config, request.KeepHeaders, request.ClearRefreshToken); err != nil {
		common.ApiError(c, err)
		return
	}
	config, err := model.GetChannelUpstreamMonitorConfig(channel.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if config.Enabled && channel.Status == common.ChannelStatusEnabled {
		service.TriggerChannelUpstreamMonitorWarmup(channel, config)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": upstreamMonitorConfigView(config)})
}

func GetChannelUpstreamMonitor(c *gin.Context) {
	channel, ok := upstreamMonitorChannel(c)
	if !ok {
		return
	}
	config, err := model.GetChannelUpstreamMonitorConfig(channel.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	snapshot, err := service.FetchChannelUpstreamMonitor(c.Request.Context(), channel, config)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": snapshot})
}
