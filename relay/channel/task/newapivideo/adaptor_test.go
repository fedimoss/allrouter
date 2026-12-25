package newapivideo

// 本文件覆盖类型 60 适配器的本地校验、请求构建、排队派发、轮询解析与成品落盘。

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/autodl"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedanceModel 是测试里映射到的上游 Seedance 版本名。
const seedanceModel = "doubao-seedance-2-0-260128"

// videoRequest 构造带用户令牌和 Cookie 的提交上下文，验证出站只带渠道 Key。
func videoRequest(t *testing.T, body io.Reader, contentType, modelName, mapping string) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/pg/videos", body)
	c.Request.Header.Set("Content-Type", contentType)
	c.Request.Header.Set("Authorization", "Bearer user-key")
	c.Request.Header.Set("Cookie", "session=user-session")
	c.Set("model_mapping", mapping)
	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	c.Request.Body = io.NopCloser(storage)
	t.Cleanup(func() {
		if c.Request.MultipartForm != nil {
			_ = c.Request.MultipartForm.RemoveAll()
		}
		common.CleanupBodyStorage(c)
	})
	return c, &relaycommon.RelayInfo{
		OriginModelName: modelName,
		UserId:          7,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    "https://site.example/",
			ApiKey:            "selected-key",
			UpstreamModelName: modelName,
		},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_local"},
	}
}

// videoForm 构造 multipart 请求体，按字段名选择对应的文件名和类型。
func videoForm(t *testing.T, fields map[string]string, files map[string][]string) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for k, v := range fields {
		require.NoError(t, w.WriteField(k, v))
	}
	for name, contents := range files {
		for _, data := range contents {
			filename, contentType := "frame.jpg", "image/jpeg"
			if strings.Contains(name, "video") {
				filename, contentType = "clip.mp4", "video/mp4"
			}
			if strings.Contains(name, "audio") {
				filename, contentType = "music.mp3", "audio/mpeg"
			}
			require.NoError(t, writeMediaPart(w, name, filename, contentType, strings.NewReader(data)))
		}
	}
	require.NoError(t, w.Close())
	return &body, w.FormDataContentType()
}

// 根地址只接受不带路径参数的 http(s)；不支持的映射和跨族映射都要拒绝。
func TestNewAPIVideoValidation(t *testing.T) {
	// 逐个检查不合法的根地址。
	for _, invalid := range []string{
		"", "site.example", "https://site.example/v1", "https://site.example/v1/videos",
		"https://site.example?x=1", "https://site.example/#x", "https://name:password@site.example", "file:///etc",
	} {
		require.Error(t, ValidateBaseURL(invalid), invalid)
	}
	require.NoError(t, ValidateBaseURL("https://site.example:8080/"))
	for _, mapping := range []string{`{"local":"unrelated"}`, `{"local":"local2","local2":"local"}`} {
		c, info := videoRequest(t, strings.NewReader(`{"prompt":"test","model":"local"}`), "application/json", "local", mapping)
		require.NotNil(t, (&TaskAdaptor{}).ValidateRequestAndSetAction(c, info))
	}
	for _, pair := range [][2]string{{constant.ModelMiniMaxH3, seedanceModel}, {seedanceModel, constant.ModelMiniMaxH3}} {
		mapping, err := common.Marshal(map[string]string{pair[0]: pair[1]})
		require.NoError(t, err)
		body := strings.NewReader(`{"prompt":"test","model":"` + pair[0] + `","task":"t2va"}`)
		c, info := videoRequest(t, body, "application/json", pair[0], string(mapping))
		require.NotNil(t, (&TaskAdaptor{}).ValidateRequestAndSetAction(c, info))
	}
}

// JSON 转发只替换模型名并去掉分组，保留显式 false、0 和大整数种子，回执不泄露上游信息。
func TestNewAPIVideoSeedanceJSON(t *testing.T) {
	input := `{"model":"local","group":"private","prompt":"test","duration":-1,"seed":9223372036854775806,
		"metadata":{"resolution":"4k","watermark":false,"generate_audio":false,"zero":0,"float":0.0,
		"content":[{"type":"video_url","video_url":{"url":"https://media.example/video.mp4"}}]}}`
	c, info := videoRequest(t, strings.NewReader(input), "application/json", "local", `{"local":"doubao-seedance-2-0-260128"}`)
	a := &TaskAdaptor{}
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	require.NoError(t, helper.ModelMappedHelper(c, info, nil))
	require.Equal(t, constant.TaskActionGenerate, info.Action) // Seedance 直接提交，不进 H3 队列
	require.InDelta(t, 119.0/46, a.EstimateBilling(c, info)["video_input"], 0.00001)
	body, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	require.JSONEq(t, strings.Replace(input, `"model":"local","group":"private"`, `"model":"`+seedanceModel+`"`, 1), string(data))
	require.Contains(t, string(data), `"seed":9223372036854775806`)
	require.Contains(t, string(data), `"float":0.0`)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"id":"task_remote","task_id":"task_remote","url":"https://secret.example"}`)),
	}
	id, data, taskErr := a.DoResponse(c, resp, info)
	require.Nil(t, taskErr)
	require.False(t, c.Writer.Written())
	require.Equal(t, "task_remote", id)
	require.NotContains(t, string(data), "remote")
	require.NotContains(t, string(data), "secret")
	var video dto.OpenAIVideo
	require.NoError(t, common.Unmarshal(data, &video))
	require.Equal(t, "local", video.Model)
	require.Equal(t, "task_local", video.ID)
	require.Equal(t, video.ID, video.TaskID)
}

// multipart 转发保留文件顺序和内容，重复构建结果一致，且不带用户 Cookie 和本站分组。
func TestNewAPIVideoSeedanceMultipart(t *testing.T) {
	files := map[string][]string{
		"reference_images": {"first", "second"},
		"reference_videos": {"clip"},
		"reference_audios": {"music"},
	}
	body, contentType := videoForm(t, map[string]string{
		"group": "private", "model": "alias", "prompt": "test", "duration": "-1",
		"generate_audio": "false", "watermark": "false", "resolution": "720p",
	}, files)
	c, info := videoRequest(t, body, contentType, "alias", `{"alias":"doubao-seedance-2-0-260128"}`)
	a := &TaskAdaptor{}
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	require.NoError(t, helper.ModelMappedHelper(c, info, nil))
	require.InDelta(t, 28.0/46, a.EstimateBilling(c, info)["video_input"], 0.00001)
	for range 2 {
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		out := httptest.NewRequest(http.MethodPost, "/v1/videos", reader)
		require.NoError(t, a.BuildRequestHeader(c, out, info))
		require.NoError(t, out.ParseMultipartForm(1<<20))
		require.Equal(t, "Bearer selected-key", out.Header.Get("Authorization"))
		require.Empty(t, out.Header.Get("Cookie"))
		require.Equal(t, seedanceModel, out.FormValue("model"))
		require.Empty(t, out.FormValue("group"))
		require.Equal(t, "false", out.FormValue("generate_audio"))
		require.Equal(t, "-1", out.FormValue("duration"))
		for field, contents := range files {
			parts := out.MultipartForm.File[field]
			require.Len(t, parts, len(contents))
			for i, expected := range contents {
				h := parts[i]
				require.Equal(t, c.Request.MultipartForm.File[field][i].Header.Get("Content-Type"), h.Header.Get("Content-Type"))
				f, err := h.Open()
				require.NoError(t, err)
				data, err := io.ReadAll(f)
				_ = f.Close()
				require.NoError(t, err)
				require.Equal(t, expected, string(data))
			}
		}
		_ = out.MultipartForm.RemoveAll()
	}
}

// H3 三种任务都只保存公开字段，派发时用钉住的 Key 和地址重新上传素材。
func TestNewAPIVideoQueuedH3(t *testing.T) {
	service.InitHttpClient()
	oldDir, oldLimit := constant.MiniMaxH3FrameUploadDir, constant.MiniMaxH3ReferenceVideoMaxBytes
	constant.MiniMaxH3FrameUploadDir, constant.MiniMaxH3ReferenceVideoMaxBytes = t.TempDir(), 1<<20
	t.Cleanup(func() {
		constant.MiniMaxH3FrameUploadDir, constant.MiniMaxH3ReferenceVideoMaxBytes = oldDir, oldLimit
	})
	for _, tc := range []struct {
		task, alias, model string
		files              map[string][]string
	}{
		{"t2va", "t2v", constant.ModelMiniMaxH3, nil},
		{"fl2va", "first-tail", constant.ModelMiniMaxH3, map[string][]string{"first_frame": {"\xff\xd8\xfffirst"}, "last_frame": {"\xff\xd8\xfflast"}}},
		{"ref2va", "reference", constant.ModelMiniMaxH3Ref2va, map[string][]string{"reference_video": {"reference-video-bytes"}}},
	} {
		t.Run(tc.task, func(t *testing.T) {
			body, ct := videoForm(t, map[string]string{
				"model": "alias", "short_edge": "1536", "seed": "0", "aspect_ratio": "9:16",
				"task": tc.alias, "prompt": "describe", "start_time_seconds": "0", "group": "local-only",
			}, tc.files)
			c, info := videoRequest(t, body, ct, "alias", `{"alias":"`+tc.model+`"}`)
			a := &TaskAdaptor{}
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			require.NoError(t, helper.ModelMappedHelper(c, info, nil))
			require.Equal(t, constant.TaskActionMiniMaxH3Generate, info.Action)
			res, seconds, count, err := a.EstimatePerSecondBilling(c, info)
			require.NoError(t, err)
			require.Equal(t, "1536P", res)
			require.Equal(t, 10.0, seconds)
			require.Equal(t, 1, count)
			pending, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			data, err := io.ReadAll(pending)
			require.NoError(t, err)
			for _, marker := range []string{"file:", "conditions", "target", "local-only", "reference-video-bytes", "workflow"} {
				require.NotContains(t, string(data), marker)
			}
			private := model.TaskPrivateData{
				Key: "selected-key", PendingRequest: data, MiniMaxH3TaskType: tc.task,
				MiniMaxH3FrameIDs:          c.GetStringSlice(service.MiniMaxH3FrameIDsContextKey),
				MiniMaxH3ReferenceVideoIDs: c.GetStringSlice(service.MiniMaxH3ReferenceVideoIDsContextKey),
			}
			stored, err := private.Value()
			require.NoError(t, err)
			task := &model.Task{
				UserId: 7, TaskID: "task_local", ChannelId: 8, Platform: constant.TaskPlatformNewAPIVideo,
				Data: []byte(`{"id":"task_local"}`),
			}
			require.NoError(t, task.PrivateData.Scan(stored))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "POST", r.Method)
				assert.Equal(t, "/v1/videos", r.RequestURI)
				assert.Equal(t, "Bearer selected-key", r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("Cookie"))
				assert.NoError(t, r.ParseMultipartForm(1<<20))
				assert.Equal(t, tc.model, r.FormValue("model"))
				assert.Equal(t, tc.task, r.FormValue("task"))
				assert.Equal(t, "0", r.FormValue("seed"))
				assert.Equal(t, "1536", r.FormValue("short_edge"))
				assert.Empty(t, r.FormValue("group"))
				if tc.task == "ref2va" {
					assert.Equal(t, "0", r.FormValue("start_time_seconds"))
				}
				for name, values := range tc.files {
					f, h, err := r.FormFile(name)
					if !assert.NoError(t, err) {
						return
					}
					data, err := io.ReadAll(f)
					_ = f.Close()
					assert.NoError(t, err)
					assert.Equal(t, values[0], string(data))
					assert.True(t, strings.HasPrefix(h.Filename, name+"."))
				}
				_, _ = io.WriteString(w, `{"task_id":"task_remote"}`)
			}))
			defer server.Close()
			task.PrivateData.NewAPIVideoBaseURL = server.URL
			ch := &model.Channel{Id: 8, Type: constant.ChannelTypeNewAPIVideo, Key: "wrong-key"}
			result, err := SubmitQueuedTask(context.Background(), task, ch)
			require.NoError(t, err)
			require.Equal(t, "task_remote", result.UpstreamTaskID)
			require.Equal(t, []byte(task.Data), []byte(result.TaskData))
			if len(tc.files) > 0 {
				task.UserId = 9
				_, err = SubmitQueuedTask(context.Background(), task, ch)
				require.Error(t, err)
				task.UserId = 7
			}
			ch.Type = constant.ChannelTypeAutodl
			_, err = SubmitQueuedTask(context.Background(), task, ch)
			require.Error(t, err)
			service.CleanupMiniMaxH3TaskMedia(7, private.MiniMaxH3FrameIDs, private.MiniMaxH3ReferenceVideoIDs)
		})
	}
}

// useLocalVideoResults 把结果目录换成临时目录并关闭 SSRF 校验，便于本地回环测试。
func useLocalVideoResults(t *testing.T) {
	t.Helper()
	service.InitHttpClient()
	fetch := system_setting.GetFetchSetting()
	oldDir, oldPath, oldProtection := constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath, fetch.EnableSSRFProtection
	constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath, fetch.EnableSSRFProtection = t.TempDir(), "/local-results", false
	t.Cleanup(func() {
		constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath, fetch.EnableSSRFProtection = oldDir, oldPath, oldProtection
	})
}

// 用原生适配器的查询响应驱动新适配器，核对落盘后的地址、字节和对外字段。
func TestNewAPIVideoNativeQueryAndPersistence(t *testing.T) {
	useLocalVideoResults(t)
	for _, h3 := range []bool{false, true} {
		var query []byte
		format, queryPath, action := "mov", "/v1/videos/task_remote?include=usage", constant.TaskActionGenerate
		if h3 {
			format, queryPath, action = "mp4", "/v1/videos/task_remote", constant.TaskActionMiniMaxH3Generate
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			if r.URL.Path == "/final."+format {
				assert.Empty(t, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = io.WriteString(w, "final video contents")
				return
			}
			assert.Equal(t, queryPath, r.RequestURI)
			assert.Equal(t, "Bearer pinned-key", r.Header.Get("Authorization"))
			_, _ = w.Write(query)
		}))
		t.Cleanup(server.Close)
		native := &model.Task{
			TaskID: "task_remote", Platform: "54", Action: action, Status: model.TaskStatusSuccess, Progress: "100%",
			Properties: model.Properties{OriginModelName: seedanceModel},
			Data:       []byte(`{"id":"vendor-id","duration":8,"output_format":"mov","usage":{"total_tokens":32,"completion_tokens":28,"cost":999}}`),
		}
		native.PrivateData.ResultURL = server.URL + "/final." + format
		var err error
		if h3 {
			native.Platform = "59"
			native.Data = []byte(`{}`)
			native.Properties.OriginModelName = constant.ModelMiniMaxH3
			native.PrivateData.MiniMaxH3OutputShortEdge = 1536
			native.PrivateData.MiniMaxH3UpscaleTaskID = "vendor-upscale-id"
			native.PrivateData.MiniMaxH3UpscaleStatus = "completed"
			query, err = (&autodl.TaskAdaptor{}).ConvertToOpenAIVideo(native)
		} else {
			query, err = (&doubao.TaskAdaptor{}).ConvertToOpenAIVideo(native)
			require.NoError(t, err)
			require.NotContains(t, string(query), "usage")
			query, err = WithSeedanceUsage(native, query)
			require.NotContains(t, string(query), "cost")
		}
		require.NoError(t, err)
		a := &TaskAdaptor{}
		resp, err := a.FetchTask(server.URL, "pinned-key", map[string]any{"task_id": "task_remote", "action": action}, "")
		require.NoError(t, err)
		data, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.NoError(t, err)
		parsed, err := a.ParseTaskResult(data)
		require.NoError(t, err)
		local := &model.Task{
			Platform: constant.TaskPlatformNewAPIVideo, TaskID: "task_local_" + format, Action: action,
			Properties: model.Properties{OriginModelName: "local-model", Input: "user prompt"},
			Data:       []byte(`{"size":"1536P"}`),
		}
		local.PrivateData.UpstreamTaskID = native.TaskID
		local.PrivateData.PublicBaseURL = "https://local.example"
		if h3 {
			local.PrivateData.MiniMaxH3OutputShortEdge = 1536
		}
		require.NoError(t, a.ProcessTaskResultBeforePersist(context.Background(), local, parsed))
		require.Equal(t, model.TaskStatusSuccess, parsed.Status, string(query))
		server.Close()
		require.True(t, strings.HasPrefix(parsed.Url, "https://local.example/local-results/"), parsed.Url)
		require.True(t, strings.HasSuffix(parsed.Url, "."+format))
		contents, err := os.ReadFile(filepath.Join(constant.MiniMaxH3ResultDir, filepath.Base(parsed.Url)))
		require.NoError(t, err)
		require.Equal(t, "final video contents", string(contents))
		local.Status, local.Progress, local.PrivateData.ResultURL = model.TaskStatusSuccess, "100%", parsed.Url
		out, err := a.ConvertToOpenAIVideo(local)
		require.NoError(t, err)
		require.Contains(t, string(out), local.TaskID)
		require.Contains(t, string(out), parsed.Url)
		require.NotContains(t, string(out), "usage")
		for _, marker := range []string{native.TaskID, server.URL, "vendor-id", "pinned-key"} {
			require.NotContains(t, string(out)+string(local.Data), marker)
		}
		if h3 {
			require.Empty(t, local.PrivateData.MiniMaxH3UpscaleTaskID)
			require.Contains(t, string(out), `"quality":"high"`)
		} else {
			require.Equal(t, 32, parsed.TotalTokens)
			require.Contains(t, string(out), `"seconds":"8"`)
			extra, err := WithSeedanceUsage(local, out)
			require.NoError(t, err)
			require.Contains(t, string(extra), `"completion_tokens":28`)
			require.Contains(t, string(extra), `"output_format":"mov"`)
		}
	}
}

// 静态资源返回的 HTML 或 JSON 错误页不算成品，按落盘失败计数，正常视频才成功。
func TestNewAPIVideoRejectsStaticErrorPages(t *testing.T) {
	useLocalVideoResults(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fallback":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html>app</html>")
		case "/error":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"success":false}`)
		default:
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = io.WriteString(w, "video bytes")
		}
	}))
	defer server.Close()
	task := &model.Task{TaskID: "task_local", Action: constant.TaskActionGenerate}
	task.PrivateData.UpstreamTaskID = "task_remote"
	task.PrivateData.PublicBaseURL = "https://local.example"
	for i, path := range []string{"/fallback", "/error", "/ok"} {
		result := &relaycommon.TaskInfo{TaskID: "task_remote", Status: model.TaskStatusSuccess, Url: server.URL + path}
		require.NoError(t, (&TaskAdaptor{}).ProcessTaskResultBeforePersist(context.Background(), task, result))
		if path != "/ok" {
			require.Equal(t, model.TaskStatusInProgress, result.Status)
			require.Empty(t, result.Url)
			require.Equal(t, i+1, task.PrivateData.SeedanceResultPersistFailures)
			entries, err := os.ReadDir(constant.MiniMaxH3ResultDir)
			require.NoError(t, err)
			require.Empty(t, entries)
		} else {
			require.Equal(t, model.TaskStatusSuccess, result.Status)
			require.Zero(t, task.PrivateData.SeedanceResultPersistFailures)
			require.Contains(t, result.Url, "https://local.example/local-results/")
		}
	}
}

// 额度不足仍触发故障转移。对外文案保持上游原文，没有句子时才用固定短句。
func TestNewAPIVideoQuotaFailover(t *testing.T) {
	a := &TaskAdaptor{}
	for _, tc := range []struct {
		raw     string
		message string
	}{
		{`{"message":"{\"error\":{\"message\":\"Insufficient quota.\"}}"}`, "Insufficient quota."},
		{`{"code":"insufficient_user_quota","message":"private account detail"}`, "private account detail"},
		{`{"error":{"code":"insufficient_quota","message":"private account detail"}}`, "private account detail"},
		{`{"code":"pre_consume_token_quota_failed"}`, "Insufficient quota."},
		{`{"message":"余额不足"}`, "余额不足"},
	} {
		upstream := a.NormalizeHTTPError([]byte(tc.raw), http.StatusPaymentRequired)
		require.False(t, upstream.LocalError)
		require.Equal(t, tc.message, upstream.Message)
		require.NotContains(t, upstream.Error.Error(), "private")
		public := service.NormalizeUpstreamAccountBalanceTaskError(upstream)
		require.Equal(t, http.StatusServiceUnavailable, public.StatusCode)
		require.Equal(t, service.UpstreamServiceUnavailableMessage, public.Message)
	}
	other := a.NormalizeHTTPError([]byte(`{"message":"invalid parameter"}`), http.StatusBadRequest)
	require.Same(t, other, service.NormalizeUpstreamAccountBalanceTaskError(other))
}

// 失败原因保持上游原文，未完成状态进度封顶 99%，1536P 只接受最终高清成品。
func TestNewAPIVideoErrorsAndProgress(t *testing.T) {
	a := &TaskAdaptor{}
	// 编号矛盾、路径字符或失败回执都不能被接受。
	for _, raw := range []string{
		`{}`, `{"id":"a","task_id":"b"}`, `{"id":"../bad"}`,
		`{"id":"task_rejected","error":{"message":"private-key"}}`,
		`{"status":"failed","id":"task_rejected","error":{"message":"private-key"}}`,
	} {
		_, err := readSubmission(&http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, "")
		require.Error(t, err)
		if strings.Contains(raw, "private-key") {
			require.Contains(t, err.Error(), "private-key")
		} else {
			require.NotContains(t, err.Error(), "private-key")
		}
	}
	// 未结束却报 100% 时进度封顶 99%。
	for _, status := range []string{"in_progress", "queued"} {
		result, err := a.ParseTaskResult([]byte(`{"id":"task_remote","status":"` + status + `","progress":100}`))
		require.NoError(t, err)
		require.Equal(t, "99%", result.Progress)
	}
	for _, raw := range []string{
		`{"id":"task_remote","status":"unknown"}`,
		`{"status":"completed"}`,
		`{"id":"task_remote","task_id":"another","status":"failed"}`,
		`{"id":"task_remote","status":"completed","error":{"message":"not ready"}}`,
	} {
		_, err := a.ParseTaskResult([]byte(raw))
		require.Error(t, err, raw)
	}
	bad, err := a.ParseTaskResult([]byte(`{"id":"task_other","status":"failed","error":{"message":"/disk/private task_remote https://site.example"}}`))
	require.NoError(t, err)
	require.Equal(t, model.TaskStatusFailure, bad.Status)
	require.Equal(t, "/disk/private task_remote https://site.example", bad.Reason)
	service.InitHttpClient()
	for _, code := range []int{429, 503} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"message":"{\"error\":{\"message\":\"Insufficient quota.\"}}"}`)
		}))
		_, err := a.FetchTask(server.URL, "key", map[string]any{"task_id": "id"}, "")
		server.Close()
		require.Error(t, err)
	}
	task := &model.Task{TaskID: "task_local", Action: constant.TaskActionMiniMaxH3Generate}
	task.PrivateData.UpstreamTaskID = "task_remote"
	require.Error(t, a.ProcessTaskResultBeforePersist(context.Background(), task, bad))
	task.PrivateData.MiniMaxH3OutputShortEdge = 1536
	for _, size := range []string{"768P", "1536P"} {
		result := &relaycommon.TaskInfo{
			TaskID: "task_remote", Status: model.TaskStatusSuccess, Url: "https://example.invalid/intermediate",
			VideoSize: size, VideoQuality: "standard",
		}
		require.NoError(t, a.ProcessTaskResultBeforePersist(context.Background(), task, result))
		require.Equal(t, model.TaskStatusInProgress, result.Status)
		require.Empty(t, result.Url)
		require.Zero(t, task.PrivateData.MiniMaxH3PersistFailures)
	}
	for _, tc := range []struct {
		action string
		limit  int
	}{{constant.TaskActionGenerate, 3}, {constant.TaskActionMiniMaxH3Generate, 5}} {
		task.Action = tc.action
		for i := 1; i <= tc.limit; i++ {
			result := &relaycommon.TaskInfo{
				TaskID: "task_remote", Status: model.TaskStatusSuccess, VideoSize: "1536P", VideoQuality: "high", Url: "file:///invalid",
			}
			require.NoError(t, a.ProcessTaskResultBeforePersist(context.Background(), task, result))
			require.Empty(t, result.Url)
			if i < tc.limit {
				require.Equal(t, model.TaskStatusInProgress, result.Status)
			} else {
				require.Equal(t, model.TaskStatusFailure, result.Status)
			}
		}
	}
}

func TestNewAPIVideoPassesThroughFailureReason(t *testing.T) {
	a := &TaskAdaptor{}
	const vendor = "The request failed because the output audio may be related to copyright restrictions. Request id: 02179810512046800000000000000000000ffffc0a85bfda72127"
	result, err := a.ParseTaskResult([]byte(`{"id":"task_remote","status":"failed","error":{"message":"` + vendor + `"}}`))
	require.NoError(t, err)
	require.Equal(t, vendor, result.Reason)

	task := &model.Task{TaskID: "task_local", Action: constant.TaskActionGenerate}
	task.PrivateData.UpstreamTaskID = "task_remote"
	task.PrivateData.NewAPIVideoBaseURL = "http://203.0.113.10:2026"
	result.Reason = vendor + " at http://203.0.113.10:2026/v1/videos"
	result.Status = model.TaskStatusFailure
	require.NoError(t, a.ProcessTaskResultBeforePersist(context.Background(), task, result))
	require.Equal(t, vendor+" at /v1/videos", result.Reason)
	require.NotContains(t, result.Reason, "203.0.113.10")
}
