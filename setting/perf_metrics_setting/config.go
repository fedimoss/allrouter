package perf_metrics_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type PerfMetricsSetting struct {
	Enabled                bool   `json:"enabled"`
	DisplayPriority        string `json:"display_priority"`
	ModelAllowlist         string `json:"model_allowlist"`
	ModelDisplayPriorities string `json:"model_display_priorities"`
	FlushInterval          int    `json:"flush_interval"`
	BucketTime             string `json:"bucket_time"`
	RetentionDays          int    `json:"retention_days"`
}

var perfMetricsSetting = PerfMetricsSetting{
	Enabled:         true,
	DisplayPriority: "configured_first",
	FlushInterval:   5,
	BucketTime:      "hour",
	RetentionDays:   0,
}

func init() {
	config.GlobalConfig.Register("perf_metrics_setting", &perfMetricsSetting)
}

func GetSetting() PerfMetricsSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return perfMetricsSetting
}

// PreferPassive controls public presentation without changing collection.
// Missing or unrecognized values preserve configured monitoring precedence.
func (s PerfMetricsSetting) PreferPassive() bool {
	return s.DisplayPriority == "passive_first"
}

// DisplayPriorityForModel allows a model to override the global monitoring
// source priority. Supported values are passive_first, configured_first, and
// active_first. Invalid entries fall back to the global setting.
func (s PerfMetricsSetting) DisplayPriorityForModel(modelName string) string {
	priority := ""
	for _, line := range strings.Split(s.ModelDisplayPriorities, "\n") {
		model, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(model) == modelName {
			priority = strings.TrimSpace(value)
		}
	}
	switch priority {
	case "passive_first", "configured_first", "active_first":
		return priority
	default:
		switch s.DisplayPriority {
		case "passive_first", "active_first":
			return s.DisplayPriority
		}
		return "configured_first"
	}
}

// ShouldCollectModel matches the local request model name before channel model
// mapping. Collection is opt-in: an empty allowlist collects no models.
func (s PerfMetricsSetting) ShouldCollectModel(modelName string) bool {
	if !s.Enabled || modelName == "" {
		return false
	}
	models := strings.FieldsFunc(s.ModelAllowlist, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == '，'
	})
	for _, name := range models {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if name == modelName {
			return true
		}
	}
	return false
}

func GetBucketSeconds() int64 {
	switch GetSetting().BucketTime {
	case "minute":
		return 60
	case "5min":
		return 300
	case "hour":
		return 3600
	default:
		return 3600
	}
}

func GetFlushIntervalMinutes() int {
	interval := GetSetting().FlushInterval
	if interval < 1 {
		return 1
	}
	return interval
}
