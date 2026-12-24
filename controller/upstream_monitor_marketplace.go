package controller

import (
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Only publish local group names and measurements. Channel identity,
// upstream group IDs, names, model mappings and credentials stay private.
type marketplaceUpstreamMonitorSource = upstreammonitor.ModelPerformanceGroup

type marketplaceUpstreamMonitorResponse struct {
	Model   string                             `json:"model"`
	Sources []marketplaceUpstreamMonitorSource `json:"sources"`
	service.MarketplaceMonitorStatus
}

func marketplaceMonitorError(c *gin.Context, err error) {
	common.SysError("failed to load marketplace upstream monitoring: " + err.Error())
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "Unable to load upstream monitoring"})
}

func GetMarketplaceUpstreamMonitor(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	name := strings.TrimSpace(c.Query("model"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "model is required"})
		return
	}
	visible, err := marketplaceMonitorVisibility(c)
	if err != nil {
		marketplaceMonitorError(c, err)
		return
	}
	entry, ok := visible[name]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Model is not available"})
		return
	}
	if group := strings.TrimSpace(c.Query("group")); group != "" && group != "all" {
		if !slices.Contains(entry.groups, group) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Model group is not available"})
			return
		}
		entry.groups = []string{group}
	}
	observations, err := readMarketplaceMonitors(c, map[string][]string{entry.baseModel: entry.groups}, false)
	if err != nil {
		marketplaceMonitorError(c, err)
		return
	}
	response := marketplaceUpstreamMonitorResponse{Model: name, Sources: []marketplaceUpstreamMonitorSource{}}
	response.Status = "unknown"
	for _, obs := range observations[entry.baseModel] {
		response.Add(obs)
		snapshot := obs.Snapshot
		for _, item := range snapshot.Items {
			response.Sources = append(response.Sources, item.Group(snapshot, obs.Groups))
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": response})
}

func GetMarketplaceUpstreamMonitorSummary(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	visible, err := marketplaceMonitorVisibility(c)
	if err != nil {
		marketplaceMonitorError(c, err)
		return
	}
	baseGroups := make(map[string][]string)
	for _, entry := range visible {
		for _, group := range entry.groups {
			if !slices.Contains(baseGroups[entry.baseModel], group) {
				baseGroups[entry.baseModel] = append(baseGroups[entry.baseModel], group)
			}
		}
	}
	observations, err := readMarketplaceMonitors(c, baseGroups, true)
	if err != nil {
		marketplaceMonitorError(c, err)
		return
	}
	models := make(map[string]map[string]*service.MarketplaceMonitorStatus, len(visible))
	for name, entry := range visible {
		// A provider may publish more than one alias for the same local model.
		// Project the shared fetch onto each alias's own visible groups.
		groups := make(map[string]*service.MarketplaceMonitorStatus)
		for _, group := range entry.groups {
			groups[group] = &service.MarketplaceMonitorStatus{Status: "unknown"}
		}
		all := &service.MarketplaceMonitorStatus{Status: "unknown"}
		for _, obs := range observations[entry.baseModel] {
			matched := false
			for _, group := range obs.Groups {
				if status := groups[group]; status != nil {
					status.Add(obs)
					matched = true
				}
			}
			if matched {
				all.Add(obs)
			}
		}
		groups["all"] = all
		models[name] = groups
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"models": models}})
}
