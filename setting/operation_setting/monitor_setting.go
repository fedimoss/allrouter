package operation_setting

import (
	"os"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type MonitorSetting struct {
	AutoTestChannelEnabled        bool    `json:"auto_test_channel_enabled"`
	AutoTestChannelMinutes        float64 `json:"auto_test_channel_minutes"`
	AutoTestChannelModelAllowlist string  `json:"auto_test_channel_model_allowlist"`
}

// 默认配置
var monitorSetting = MonitorSetting{
	AutoTestChannelEnabled: false,
	AutoTestChannelMinutes: 10,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("monitor_setting", &monitorSetting)
}

func GetMonitorSetting() *MonitorSetting {
	// Option updates hold this lock. Return a snapshot rather than exposing
	// mutable settings to scheduled jobs and status-request goroutines.
	common.OptionMapRWMutex.RLock()
	snapshot := monitorSetting
	common.OptionMapRWMutex.RUnlock()
	if os.Getenv("CHANNEL_TEST_FREQUENCY") != "" {
		frequency, err := strconv.Atoi(os.Getenv("CHANNEL_TEST_FREQUENCY"))
		if err == nil && frequency > 0 {
			snapshot.AutoTestChannelEnabled = true
			snapshot.AutoTestChannelMinutes = float64(frequency)
		}
	}
	return &snapshot
}
