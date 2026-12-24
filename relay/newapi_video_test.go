package relay

// 本文件检查类型 60 的选路不会改变原生渠道，以及失败历史和映射后的 H3 计费。

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/autodl"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao"
	"github.com/QuantumNous/new-api/relay/channel/task/newapivideo"
	"github.com/QuantumNous/new-api/relay/channel/task/sora"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestNewAPIVideoNativeRouting 确认 54、59、55 仍走各自适配器，60 无论模型族都走新适配器。
func TestNewAPIVideoNativeRouting(t *testing.T) {
	for _, tc := range []struct {
		channel  int
		model    string
		platform constant.TaskPlatform
		adapter  any
	}{
		{54, "doubao-seedance-2-0-260128", "54", &doubao.TaskAdaptor{}},
		{59, constant.ModelMiniMaxH3, "59", &autodl.TaskAdaptor{}},
		{55, constant.ModelMiniMaxH3, "55", &sora.TaskAdaptor{}},
		{constant.ChannelTypeOpenAI, constant.ModelMiniMaxH3, "55", &sora.TaskAdaptor{}},
		{60, constant.ModelMiniMaxH3Ref2va, "60", &newapivideo.TaskAdaptor{}},
		{60, "doubao-seedance-2-0-260128", "60", &newapivideo.TaskAdaptor{}},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("channel_type", tc.channel)
		info := &relaycommon.RelayInfo{OriginModelName: tc.model, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: tc.channel}}
		platform := resolveTaskSubmissionPlatform(c, info)
		require.Equal(t, tc.platform, platform)
		require.IsType(t, tc.adapter, GetTaskAdaptor(platform))
	}
	for taskType, workflow := range map[string]string{
		"t2va":   "minimax_h3_lightx2v_no_pic",
		"fl2va":  "minimax_h3_lightx2v",
		"ref2va": "minimax_h3_image_audio_to_video_v2",
	} {
		queued, err := autodl.BuildQueuedRequest(taskType, "768P", map[string]any{"prompt": "test"})
		require.NoError(t, err)
		require.Equal(t, workflow, queued.Workflow)
	}
}

// TestTaskDTOSetsUpstreamModelToOrigin 确认公开响应的 upstream_model_name 与 origin_model_name 一致。
func TestTaskDTOSetsUpstreamModelToOrigin(t *testing.T) {
	task := &model.Task{
		Platform:   constant.TaskPlatform("54"),
		TaskID:     "task_local",
		Properties: model.Properties{OriginModelName: "Seedance 2.0", UpstreamModelName: "dreamina-seedance-2-0-260128-normal"},
		Data:       []byte(`{}`),
	}
	item := TaskModel2Dto(task)
	properties, ok := item.Properties.(model.Properties)
	require.True(t, ok)
	require.Equal(t, "Seedance 2.0", properties.OriginModelName)
	require.Equal(t, "Seedance 2.0", properties.UpstreamModelName)
	require.Equal(t, "dreamina-seedance-2-0-260128-normal", task.Properties.UpstreamModelName, "stored task stays unchanged")
}

// TestNewAPIVideoFailedHistory 确认失败任务的公开历史不带上游地址和映射名，派发失败时尺寸回退到 768P。
func TestNewAPIVideoFailedHistory(t *testing.T) {
	for _, action := range []string{constant.TaskActionGenerate, constant.TaskActionMiniMaxH3Generate} {
		task := &model.Task{
			Platform: constant.TaskPlatformNewAPIVideo, TaskID: "task_local", Action: action,
			Status: model.TaskStatusFailure, FailReason: "video generation failed", Progress: "100%",
			Properties: model.Properties{OriginModelName: "movie", UpstreamModelName: "mapped"},
			Data:       []byte(`{"status":"failed","error":{"message":"video generation failed"}}`),
		}
		item := TaskModel2Dto(task)
		require.Empty(t, item.ResultURL)
		require.Equal(t, task.FailReason, item.FailReason)
		require.Equal(t, "mapped", task.Properties.UpstreamModelName)
		var video dto.OpenAIVideo
		require.NoError(t, common.Unmarshal(item.Data, &video))
		require.Equal(t, dto.VideoStatusFailed, video.Status)
		require.NotNil(t, video.Error)
		require.Equal(t, task.FailReason, video.Error.Message)
		require.Empty(t, video.Metadata["url"])
		if action == constant.TaskActionMiniMaxH3Generate {
			require.Equal(t, "768P", video.Size, "a dispatch failure receipt has no size")
		}
	}
}

// TestNewAPIVideoMappedH3Billing 确认公开名不是 H3 但映射到 H3 时，1536P 仍要求本站有对应价格。
func TestNewAPIVideoMappedH3Billing(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("channel_type", constant.ChannelTypeNewAPIVideo)
	c.Set("minimax_h3_output_short_edge", 768)
	require.Nil(t, validateMiniMaxH3OutputBilling(c, "clip"))
	c.Set("minimax_h3_output_short_edge", 1536)
	require.NotNil(t, validateMiniMaxH3OutputBilling(c, "clip"))
	settings := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
	previous := *settings
	t.Cleanup(func() { *settings = previous })
	settings.BillingMode = map[string]string{"clip": billing_setting.BillingModePerSecond}
	settings.VideoResolutionPrices = map[string]billing_setting.VideoResolutionPricing{
		"clip": {DefaultResolution: "768P", Prices: map[string]float64{"768P": 1, "1536P": 2}},
	}
	require.Nil(t, validateMiniMaxH3OutputBilling(c, "clip"))
}
