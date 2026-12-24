package service

// 本文件检查类型 60 的轮询身份、超分恢复排除、按用量结算和只退一次款。

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

// TestNewAPIVideoPollingIdentity 确认没有上游任务号时不轮询，有任务号时用钉住的 Key，不同任务的轮询键互不冲突。
func TestNewAPIVideoPollingIdentity(t *testing.T) {
	ch := &model.Channel{Id: 5, Key: "new-key", Type: constant.ChannelTypeNewAPIVideo}
	task := &model.Task{ChannelId: 5, TaskID: "local-a", Platform: constant.TaskPlatformNewAPIVideo, Action: constant.TaskActionMiniMaxH3Generate, Status: model.TaskStatusNotStart}
	task.Properties.OriginModelName = "custom-video-name"
	require.True(t, isLocalMiniMaxH3Task(task))
	_, poll := upstreamTaskIDForPolling(task)
	require.False(t, poll)
	_, err := authorizationKeyForPolling(task, ch)
	require.Error(t, err)
	task.PrivateData.Key = "pinned-key"
	task.PrivateData.UpstreamTaskID = "remote"
	for _, action := range []string{constant.TaskActionGenerate, constant.TaskActionMiniMaxH3Generate} {
		task.Action = action
		id, poll := upstreamTaskIDForPolling(task)
		require.True(t, poll)
		require.Equal(t, "remote", id)
		key, err := authorizationKeyForPolling(task, ch)
		require.NoError(t, err)
		require.Equal(t, "pinned-key", key)
		other := *task
		other.ChannelId, other.TaskID = 6, "local-b"
		require.NotEqual(t, taskMapKeyForPolling(task, id), taskMapKeyForPolling(&other, id))
		_, err = authorizationKeyForPolling(&other, ch)
		require.Error(t, err)
	}
	ch.Type = constant.ChannelTypeGemini
	_, err = authorizationKeyForPolling(task, ch)
	require.Error(t, err)
	for _, typ := range []int{constant.ChannelTypeNewAPIVideo, constant.ChannelTypeAutodl, constant.ChannelTypeSora, constant.ChannelTypeOpenAI} {
		require.True(t, IsChannelTypeCompatibleWithModel(constant.ModelMiniMaxH3Ref2va, typ))
	}
	require.False(t, IsChannelTypeCompatibleWithModel(constant.ModelMiniMaxH3, constant.ChannelTypeDoubaoVideo))
}

// TestNewAPIVideoDoesNotRecoverUpscale 确认平台 60 的已完成 H3 不会被当成待恢复的超分任务。
func TestNewAPIVideoDoesNotRecoverUpscale(t *testing.T) {
	truncate(t)
	for _, platform := range []constant.TaskPlatform{"59", constant.TaskPlatformNewAPIVideo} {
		task := makeTask(1, 1, 0, 1, BillingSourceWallet, 0)
		task.TaskID = "test-" + string(platform)
		task.Properties.OriginModelName = constant.ModelMiniMaxH3
		task.Platform, task.Status, task.Action = platform, model.TaskStatusSuccess, constant.TaskActionMiniMaxH3Generate
		task.PrivateData.MiniMaxH3OutputShortEdge = 1536
		task.PrivateData.ResultURL = "https://local.example/final.mp4"
		require.NoError(t, task.Insert())
	}
	claimed, err := model.ClaimMiniMaxH3UpscaleRecoveryTask(0)
	require.NoError(t, err)
	require.NotNil(t, claimed)
	require.Equal(t, constant.TaskPlatform("59"), claimed.Platform)
	claimed, err = model.ClaimMiniMaxH3UpscaleRecoveryTask(0)
	require.NoError(t, err)
	require.Nil(t, claimed)
}

type videoPollStub struct {
	mockAdaptor
	transportError bool
}

func (a *videoPollStub) FetchTask(_ string, key string, data map[string]any, _ string) (*http.Response, error) {
	if key != "pinned-key" || data["task_id"] != "remote" {
		return nil, errors.New("incorrect polling identity")
	}
	if a.transportError {
		return nil, errors.New("temporarily unavailable")
	}
	// Even an unexpected successful generic task envelope must go through
	// the video parser instead of replacing the public task JSON.
	return &http.Response{Body: io.NopCloser(strings.NewReader(`{"code":"success","data":{"data":{"secret":true},"status":"SUCCESS"}}`))}, nil
}

func (*videoPollStub) PreserveTaskDataOnPoll() bool { return true }

func (*videoPollStub) ParseTaskResult([]byte) (*relaycommon.TaskInfo, error) {
	return &relaycommon.TaskInfo{Status: model.TaskStatusFailure, Reason: "generation failed"}, nil
}

// TestNewAPIVideoTokenSettlement 确认成功任务按本地模型倍率补扣或退差额，缺少用量时保留预扣。
func TestNewAPIVideoTokenSettlement(t *testing.T) {
	oldRatios := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldRatios)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"film":2}`))
	for _, tc := range []struct {
		name    string
		tokens  int
		perCall bool
		final   int
	}{
		{"refund_difference", 1000, false, 1000},
		{"charge_difference", 5000, false, 5000},
		{"no_usage_keeps_precharge", 0, false, 4000},
		{"fixed_price_keeps_precharge", 1000, true, 4000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			seedUser(t, 60, 10000)
			seedToken(t, 60, 60, "test-video", 6000)
			seedChannel(t, 60)
			task := makeTask(60, 60, 4000, 60, BillingSourceWallet, 0)
			task.Status, task.Action = model.TaskStatusSuccess, constant.TaskActionGenerate
			task.Platform = constant.TaskPlatformNewAPIVideo
			task.Properties.OriginModelName = "film"
			task.Properties.UpstreamModelName = "doubao-seedance-2-0-260128"
			bc := task.PrivateData.BillingContext
			bc.OriginModelName, bc.PerCallBilling = "film", tc.perCall
			bc.OtherRatios = map[string]float64{"video_input": 0.5}
			require.NoError(t, task.Insert())
			settleTaskBillingOnComplete(context.Background(), &mockAdaptor{}, task, &relaycommon.TaskInfo{TotalTokens: tc.tokens})
			require.Equal(t, tc.final, task.Quota)
			require.Equal(t, 10000+4000-tc.final, getUserQuota(t, 60))
			require.Equal(t, 6000+4000-tc.final, getTokenRemainQuota(t, 60))
		})
	}
}

// TestNewAPIVideoRefundOnce 确认轮询失败、派发失败和超时都只退一次款，重复更新不再退。
func TestNewAPIVideoRefundOnce(t *testing.T) {
	for _, phase := range []string{"poll", "dispatch", "timeout"} {
		t.Run(phase, func(t *testing.T) {
			truncate(t)
			seedUser(t, 60, 10000)
			seedToken(t, 60, 60, "test-video", 6000)
			seedChannel(t, 60)
			task := makeTask(60, 60, 4000, 60, BillingSourceWallet, 0)
			task.Platform = constant.TaskPlatformNewAPIVideo
			task.Action, task.Progress = constant.TaskActionMiniMaxH3Generate, "15%"
			task.PrivateData.Key, task.PrivateData.UpstreamTaskID = "pinned-key", "remote"
			task.SubmitTime = time.Now().Add(-time.Hour).Unix()
			if phase == "dispatch" {
				task.Status = model.TaskStatusDispatching
				task.PrivateData.UpstreamTaskID = ""
				task.PrivateData.PendingRequest = []byte(`{"task":"t2va"}`)
			}
			require.NoError(t, task.Insert())
			stale := *task
			ctx := context.Background()
			switch phase {
			case "poll":
				a := &videoPollStub{transportError: true}
				ch := &model.Channel{Id: 60, Type: constant.ChannelTypeNewAPIVideo, Key: "rotated-key"}
				poll := func(target *model.Task) error {
					return updateVideoSingleTask(ctx, a, ch, target.TaskID, map[string]*model.Task{target.TaskID: target})
				}
				require.ErrorContains(t, poll(task), "temporarily unavailable")
				require.Equal(t, 10000, getUserQuota(t, 60))
				require.EqualValues(t, model.TaskStatusInProgress, task.Status)
				a.transportError = false
				require.NoError(t, poll(task))
				require.NoError(t, poll(&stale))
				require.JSONEq(t, `{}`, string(task.Data))
			case "dispatch":
				failMiniMaxH3Dispatch(ctx, task, "not accepted")
				failMiniMaxH3Dispatch(ctx, &stale, "not accepted")
			case "timeout":
				previous := constant.TaskTimeoutMinutes
				constant.TaskTimeoutMinutes = 10
				t.Cleanup(func() { constant.TaskTimeoutMinutes = previous })
				sweepTimedOutTasks(ctx)
				sweepTimedOutTasks(ctx)
			}
			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			require.EqualValues(t, model.TaskStatusFailure, stored.Status)
			require.Empty(t, stored.PrivateData.PendingRequest)
			require.Equal(t, 14000, getUserQuota(t, 60))
			require.Equal(t, 10000, getTokenRemainQuota(t, 60))
			require.Equal(t, int64(1), countLogs(t))
		})
	}
}
