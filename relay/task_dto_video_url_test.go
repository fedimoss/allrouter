package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestTaskDTOReplacesVendorVideoURL(t *testing.T) {
	const local = "http://203.0.113.10:2026/data/video-results/local.mp4"
	const vendor = "https://download.cloudwise.ai/video.mp4"
	stored := []byte(`{"id":"cgt-1","status":"succeeded","model":"dreamina-seedance-2-0-260128-normal","content":{"video_url":"` + vendor + `","last_frame_url":"https://download.cloudwise.ai/frame.jpg"},"usage":{"total_tokens":50638,"completion_tokens":50638},"duration":5}`)
	task := &model.Task{
		Platform:    constant.TaskPlatform("54"),
		TaskID:      "task_local",
		Status:      model.TaskStatusSuccess,
		Properties:  model.Properties{OriginModelName: "Seedance 2.0", UpstreamModelName: "dreamina-seedance-2-0-260128-normal"},
		PrivateData: model.TaskPrivateData{ResultURL: local},
		Data:        append([]byte(nil), stored...),
	}

	item := TaskModel2Dto(task)

	require.Equal(t, local, item.ResultURL)
	require.Equal(t, stored, []byte(task.Data))
	var payload struct {
		Model   string `json:"model"`
		Content struct {
			VideoURL     string `json:"video_url"`
			LastFrameURL string `json:"last_frame_url"`
		} `json:"content"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
		Duration int `json:"duration"`
	}
	require.NoError(t, common.Unmarshal(item.Data, &payload))
	require.Equal(t, "Seedance 2.0", payload.Model)
	require.Equal(t, local, payload.Content.VideoURL)
	require.Equal(t, "https://download.cloudwise.ai/frame.jpg", payload.Content.LastFrameURL)
	require.Equal(t, 50638, payload.Usage.TotalTokens)
	require.Equal(t, 5, payload.Duration)
	require.NotContains(t, string(item.Data), vendor)
	require.NotContains(t, string(item.Data), "dreamina-seedance")
	require.Contains(t, string(item.Data), `"total_tokens":50638`)
}

func TestTaskDTOReplacesMappedModelNameInProgress(t *testing.T) {
	stored := []byte(`{"created_at":1798107655,"draft":false,"id":"MTU4NTcyMzk2Njc0ODgyMzU1Mjo6MjAyNi0xMi0yNCAxODoyMDo1NQ==","model":"dreamina-seedance-2-0-260128-normal","status":"running"}`)
	task := &model.Task{
		Platform:   constant.TaskPlatform("54"),
		TaskID:     "task_local",
		Status:     model.TaskStatusInProgress,
		Properties: model.Properties{OriginModelName: "Seedance 2.0", UpstreamModelName: "dreamina-seedance-2-0-260128-normal"},
		Data:       append([]byte(nil), stored...),
	}

	item := TaskModel2Dto(task)

	require.Equal(t, stored, []byte(task.Data))
	var payload struct {
		Model  string `json:"model"`
		Status string `json:"status"`
	}
	require.NoError(t, common.Unmarshal(item.Data, &payload))
	require.Equal(t, "Seedance 2.0", payload.Model)
	require.Equal(t, "running", payload.Status)
	require.NotContains(t, string(item.Data), "dreamina-seedance")
}

func TestTaskDTOClearsVendorVideoURLWithoutLocalResult(t *testing.T) {
	stored := []byte(`{"content":{"video_url":"https://download.cloudwise.ai/video.mp4"},"usage":{"total_tokens":1}}`)
	task := &model.Task{
		Platform:   constant.TaskPlatform("54"),
		FailReason: "still rendering",
		Data:       append([]byte(nil), stored...),
	}

	item := TaskModel2Dto(task)

	var payload struct {
		Content struct {
			VideoURL string `json:"video_url"`
		} `json:"content"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	require.NoError(t, common.Unmarshal(item.Data, &payload))
	require.Empty(t, payload.Content.VideoURL)
	require.Equal(t, 1, payload.Usage.TotalTokens)
	require.NotContains(t, string(item.Data), "download.cloudwise.ai")
	require.Equal(t, stored, []byte(task.Data))
}

func TestTaskDTOIgnoresObjectVideoURL(t *testing.T) {
	stored := []byte(`{"content":{"video_url":{"url":"https://media.example/v.mp4"}}}`)
	task := &model.Task{
		Platform:    constant.TaskPlatform("54"),
		PrivateData: model.TaskPrivateData{ResultURL: "http://203.0.113.10/data/video-results/a.mp4"},
		Data:        append([]byte(nil), stored...),
	}

	item := TaskModel2Dto(task)

	require.JSONEq(t, string(stored), string(item.Data))
}
