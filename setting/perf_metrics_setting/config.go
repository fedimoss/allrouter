package perf_metrics_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

type PerfMetricsSetting struct {
	Enabled         bool   `json:"enabled"`
	DisplayPriority string `json:"display_priority"`
	ModelAllowlist  string `json:"model_allowlist"`
	FlushInterval   int    `json:"flush_interval"`
	BucketTime      string `json:"bucket_time"`
	RetentionDays   int    `json:"retention_days"`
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
	return perfMetricsSetting
}

// PreferPassive controls public presentation without changing collection.
// Missing or unrecognized values preserve configured monitoring precedence.
func (s PerfMetricsSetting) PreferPassive() bool {
	return s.DisplayPriority == "passive_first"
}

// ShouldCollectModel matches the local request model name before channel model
// mapping. An empty allowlist preserves collection for all models.
func (s PerfMetricsSetting) ShouldCollectModel(modelName string) bool {
	if !s.Enabled || modelName == "" {
		return false
	}
	models := strings.FieldsFunc(s.ModelAllowlist, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == '，'
	})
	hasModels := false
	for _, name := range models {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		hasModels = true
		if name == modelName {
			return true
		}
	}
	return !hasModels
}

func GetBucketSeconds() int64 {
	switch perfMetricsSetting.BucketTime {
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
	if perfMetricsSetting.FlushInterval < 1 {
		return 1
	}
	return perfMetricsSetting.FlushInterval
}
