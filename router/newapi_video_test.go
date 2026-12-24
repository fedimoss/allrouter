package router_test

// 本文件用同一个临时 SQLite 库里的不同用户和分组模拟两站，端到端验证类型 60 的提交、查询、落盘和内容接口。

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// videoVendors 只模拟厂商接口；上游网关运行真实的豆包视频和 AutoDL 适配器，走各自的原生协议路径。
func videoVendors(t *testing.T) *httptest.Server {
	t.Helper()
	vendor := gin.New()
	vendor.GET("/result", func(c *gin.Context) {
		assert.Empty(t, c.GetHeader("Authorization"))
		c.Data(http.StatusOK, "video/mp4", []byte("playable video"))
	})
	vendor.Use(func(c *gin.Context) {
		assert.Equal(t, "Bearer vendor-test-key", c.GetHeader("Authorization"))
		assert.Empty(t, c.GetHeader("Cookie"))
	})
	const ark = "/api/v3/contents/generations/tasks"
	var seedanceIDs atomic.Int32
	vendor.POST(ark, func(c *gin.Context) {
		var body struct {
			Model        string `json:"model"`
			OutputFormat string `json:"output_format"`
		}
		assert.NoError(t, common.DecodeJson(c.Request.Body, &body))
		assert.Equal(t, "doubao-seedance-2-5-260628", body.Model)
		if seedanceIDs.Add(1) == 1 {
			assert.Equal(t, "mov", body.OutputFormat)
		}
		c.JSON(200, gin.H{"id": fmt.Sprintf("private_vendor_id_%d", seedanceIDs.Load()), "output_format": body.OutputFormat})
	})
	vendor.GET(ark+"/:id", func(c *gin.Context) {
		assert.Equal(t, "private_vendor_id_1", c.Param("id"))
		c.JSON(200, gin.H{
			"id": c.Param("id"), "status": "succeeded", "duration": 7, "output_format": "mov",
			"content": gin.H{"video_url": "http://" + c.Request.Host + "/result"},
			"usage":   gin.H{"total_tokens": 81, "completion_tokens": 71, "cost": 4},
		})
	})
	const workflow = "/api/v1/comfyui/comfyui_workflow"
	vendor.POST(workflow+"/minimax_h3_lightx2v_no_pic", func(c *gin.Context) {
		var body map[string]any
		assert.NoError(t, common.DecodeJson(c.Request.Body, &body))
		assert.Equal(t, "a local prompt", body["prompt"])
		assert.Equal(t, float64(10), body["duration"])
		c.JSON(200, gin.H{"code": "success", "data": gin.H{"task_id": "private_vendor_id_h3"}})
	})
	vendor.GET(workflow+"/result/private_vendor_id_h3", func(c *gin.Context) {
		c.JSON(200, gin.H{"code": "success", "data": gin.H{
			"status": "SUCCESS", "results": []gin.H{{"url": "http://" + c.Request.Host + "/result"}},
		}})
	})
	return httptest.NewServer(vendor)
}

// TestNewAPIVideoMixedChannel 跑真实的提交、查询、落盘和内容处理器。两个模拟站点在独立的内存库里使用不同的属主。
func TestNewAPIVideoMixedChannel(t *testing.T) {
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldSQLite, oldRedis, oldCache := common.UsingSQLite, common.RedisEnabled, common.MemoryCacheEnabled
	oldPathDB, oldMaster := common.SQLitePath, common.IsMasterNode
	// 初始化鉴权和选路用到的数据库特定列名；数据库和账号都只存在于测试中。
	t.Setenv("SQL_DSN", "local")
	common.SQLitePath, common.IsMasterNode = ":memory:", false
	t.Cleanup(func() {
		common.SQLitePath, common.IsMasterNode = oldPathDB, oldMaster
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.UsingSQLite, common.RedisEnabled, common.MemoryCacheEnabled = oldSQLite, oldRedis, oldCache
	})
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldLogs, oldBatch := common.LogConsumeEnabled, common.BatchUpdateEnabled
	common.UsingSQLite, common.RedisEnabled, common.MemoryCacheEnabled = true, false, false
	common.LogConsumeEnabled, common.BatchUpdateEnabled = false, false
	quota := operation_setting.GetQuotaSetting()
	oldPreconsume := quota.EnableFreeModelPreConsume
	quota.EnableFreeModelPreConsume = false
	t.Cleanup(func() { quota.EnableFreeModelPreConsume = oldPreconsume })
	oldPrices := ratio_setting.ModelPrice2JSONString()
	oldAdaptor := service.GetTaskAdaptorFunc
	service.GetTaskAdaptorFunc = func(p constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(p) }
	oldDir, oldPath := constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath
	oldFrames, oldLimit := constant.MiniMaxH3FrameUploadDir, constant.MiniMaxH3ReferenceVideoMaxBytes
	constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath = t.TempDir(), "/local-results"
	constant.MiniMaxH3FrameUploadDir, constant.MiniMaxH3ReferenceVideoMaxBytes = t.TempDir(), 1<<20
	fetch := system_setting.GetFetchSetting()
	oldProtection := fetch.EnableSSRFProtection
	fetch.EnableSSRFProtection = false
	t.Cleanup(func() {
		common.LogConsumeEnabled, common.BatchUpdateEnabled = oldLogs, oldBatch
		constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath = oldDir, oldPath
		constant.MiniMaxH3FrameUploadDir, constant.MiniMaxH3ReferenceVideoMaxBytes = oldFrames, oldLimit
		fetch.EnableSSRFProtection = oldProtection
		service.GetTaskAdaptorFunc = oldAdaptor
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrices))
		_ = sqlDB.Close()
	})
	service.InitHttpClient()
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Ability{}, &model.Token{}, &model.Task{}, &model.Log{}, &model.Option{}, &model.ModelPaidQuotaRule{}))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"film":0,"clip":0,"reference":0,"MiniMax-H3":0,"MiniMax-H3-Ref2va":0,"doubao-seedance-2-5-260628":0}`))
	userSeed, tokenSeed := int64(101), int64(202)
	for _, id := range []int{1, 3, 22} {
		group := "default"
		if id == 22 {
			group = "vip"
		}
		require.NoError(t, db.Create(&model.User{
			Id: id, Username: fmt.Sprintf("viewer%d", id), AffCode: fmt.Sprintf("v%d", id), Group: group,
			Status: common.UserStatusEnabled, Role: common.RoleCommonUser, MiniMaxH3Seed: &userSeed,
		}).Error)
		require.NoError(t, db.Create(&model.Token{
			Id: id + 1, UserId: id, Key: fmt.Sprintf("testclient%d", id), Status: common.TokenStatusEnabled,
			UnlimitedQuota: true, ExpiredTime: -1, MiniMaxH3Seed: &tokenSeed,
		}).Error)
	}

	vendor := videoVendors(t)
	defer vendor.Close()
	priority := int64(1)
	for kind, names := range map[int]string{
		constant.ChannelTypeDoubaoVideo: "doubao-seedance-2-5-260628",
		constant.ChannelTypeAutodl:      "MiniMax-H3,MiniMax-H3-Ref2va",
	} {
		native := &model.Channel{
			Id: kind, Type: kind, Group: "vip", Models: names, Priority: &priority,
			BaseURL: &vendor.URL, Key: "vendor-test-key", Status: common.ChannelStatusEnabled,
		}
		require.NoError(t, db.Create(native).Error)
		require.NoError(t, native.AddAbilities(db))
	}
	var submissions atomic.Int32
	nativeDir := t.TempDir()
	upstream := gin.New()
	upstream.GET("/source/:name", func(c *gin.Context) {
		assert.Empty(t, c.GetHeader("Authorization"))
		c.File(filepath.Join(nativeDir, filepath.Base(c.Param("name"))))
	})
	upstream.Use(middleware.TokenAuth(), func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		assert.Equal(t, "Bearer sk-testclient22", c.GetHeader("Authorization"))
		assert.Empty(t, c.GetHeader("Cookie"))
		if !assert.Equal(t, 22, c.GetInt("id")) || !assert.Equal(t, "vip", common.GetContextKeyString(c, constant.ContextKeyUsingGroup)) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Next()
	})
	upstream.GET("/v1/videos/:task_id", controller.RelayTaskFetch)
	upstream.POST("/v1/videos", middleware.Distribute(), func(c *gin.Context) {
		submissions.Add(1)
		if !assert.Contains(t, []int{54, 59}, c.GetInt("channel_type")) {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		var fields map[string]any
		assert.NoError(t, common.UnmarshalBodyReusable(c, &fields))
		assert.NotContains(t, fields, "group")
		if c.GetInt("channel_type") == constant.ChannelTypeAutodl {
			assert.Equal(t, "768", fields["short_edge"])
			assert.NotContains(t, fields, "conditions")
		}
	}, controller.RelayTask)
	server := httptest.NewServer(upstream)
	defer server.Close()
	mapping := `{"film":"doubao-seedance-2-5-260628","clip":"MiniMax-H3","reference":"MiniMax-H3-Ref2va"}`
	ch := &model.Channel{
		Id: 7, Type: constant.ChannelTypeNewAPIVideo, BaseURL: common.GetPointer(server.URL), Key: "sk-testclient22",
		Status: common.ChannelStatusEnabled, Group: "default", Priority: &priority, ModelMapping: &mapping,
		Models: "film,clip,reference,MiniMax-H3,MiniMax-H3-Ref2va,doubao-seedance-2-5-260628",
	}
	require.NoError(t, db.Create(ch).Error)
	require.NoError(t, ch.AddAbilities(db))

	local := gin.New()
	local.Use(sessions.Sessions("session", cookie.NewStore([]byte("local-video-test-session-key"))))
	local.Use(func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		c.Next()
	})
	router.SetVideoRouter(local)
	playgroundSession := func(c *gin.Context) {
		// 只有操练场使用浏览器会话；下面的所有 API 请求都走正常的令牌和渠道选择中间件。
		s := sessions.Default(c)
		s.Set("username", "viewer1")
		s.Set("id", 1)
		s.Set("group", "default")
		s.Set("status", common.UserStatusEnabled)
		s.Set("role", common.RoleCommonUser)
	}
	local.POST("/pg/videos", playgroundSession, middleware.UserAuth(), middleware.Distribute(), controller.PlaygroundVideo)
	local.GET("/api/task/self", playgroundSession, middleware.UserAuth(), controller.GetUserTask)
	request := func(method, path, name, taskType string, userID int) *httptest.ResponseRecorder {
		var body bytes.Buffer
		contentType := "application/json"
		if path == "/pg/videos" || taskType == "ref2va" {
			writer := multipart.NewWriter(&body)
			for key, value := range map[string]string{"prompt": "a local prompt", "model": name, "group": "default", "task": taskType} {
				require.NoError(t, writer.WriteField(key, value))
			}
			if taskType == "generate" {
				require.NoError(t, writer.WriteField("output_format", "mov"))
				require.NoError(t, writer.WriteField("duration", "-1"))
			}
			if taskType == "ref2va" {
				part, err := writer.CreateFormFile("reference_video", "clip.mp4")
				require.NoError(t, err)
				_, err = io.WriteString(part, "sample mp4")
				require.NoError(t, err)
			}
			require.NoError(t, writer.Close())
			contentType = writer.FormDataContentType()
		} else if method == http.MethodPost {
			fmt.Fprintf(&body, `{"model":%q,"task":%q,"prompt":"a local prompt","group":"local"}`, name, taskType)
		}
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, &body)
		req.Host = "local.example"
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-Forwarded-Proto", "https")
		if path == "/pg/videos" || strings.HasPrefix(path, "/api/task/self") {
			req.Header.Set("Cookie", "test=local-session")
			req.Header.Set("New-Api-User", "1")
		} else {
			req.Header.Set("Authorization", fmt.Sprintf("Bearer sk-testclient%d", userID))
		}
		if strings.Contains(path, "/content") {
			req.Header.Set("Range", "bytes=0-3")
		}
		local.ServeHTTP(recorder, req)
		return recorder
	}
	load := func(id string) *model.Task {
		task, found, err := model.GetByTaskId(1, id)
		require.NoError(t, err)
		require.True(t, found, id)
		return task
	}
	submit := func(path, name, taskType string) *model.Task {
		w := request(http.MethodPost, path, name, taskType, 1)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var response dto.OpenAIVideo
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
		require.NotEmpty(t, response.ID, w.Body.String())
		require.Equal(t, response.ID, response.TaskID)
		require.NotContains(t, w.Body.String(), "task_remote_")
		task := load(response.ID)
		require.Equal(t, constant.TaskPlatformNewAPIVideo, task.Platform)
		require.Equal(t, ch.Id, task.ChannelId)
		require.Equal(t, "sk-testclient22", task.PrivateData.Key)
		require.Equal(t, "a local prompt", task.Properties.Input)
		return task
	}

	// 本地存储出错不能暴露路径，也不能派发任何生成请求。
	frames := constant.MiniMaxH3FrameUploadDir
	blockedPath := filepath.Join(frames, "private-upload-location")
	require.NoError(t, os.WriteFile(blockedPath, []byte("not a directory"), 0o600))
	constant.MiniMaxH3FrameUploadDir = blockedPath
	failed := request(http.MethodPost, "/pg/videos", "reference", "ref2va", 1)
	constant.MiniMaxH3FrameUploadDir = frames
	require.Equal(t, http.StatusInternalServerError, failed.Code, failed.Body.String())
	require.Contains(t, failed.Body.String(), "video_media_storage_failed")
	require.NotContains(t, failed.Body.String(), "private-upload-location")
	require.Zero(t, submissions.Load())

	first := submit("/v1/videos", "clip", "t2va")
	second := submit("/v1/video/generations", "clip", "t2va")
	require.Equal(t, model.TaskStatusNotStart, second.Status)
	require.Zero(t, submissions.Load())
	claimed, err := model.ClaimMiniMaxH3Tasks(1)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, first.TaskID, claimed[0].TaskID)
	blocked, err := model.ClaimMiniMaxH3Tasks(1)
	require.NoError(t, err)
	require.Empty(t, blocked)
	film := submit("/pg/videos", "film", "generate")
	require.Equal(t, int32(1), submissions.Load())
	require.Equal(t, constant.TaskActionGenerate, film.Action)
	for _, path := range []string{"/v1/videos", "/v1/video/generations"} {
		submit(path, "film", "generate")
	}
	submit("/v1/videos", "doubao-seedance-2-5-260628", "generate")
	submit("/v1/videos", constant.ModelMiniMaxH3, "t2va")
	submit("/pg/videos", constant.ModelMiniMaxH3Ref2va, "ref2va")
	for path, seed := range map[string]string{"/pg/videos": "101", "/v1/videos": "202"} {
		ref := submit(path, "reference", "ref2va")
		require.Contains(t, string(ref.PrivateData.PendingRequest), `"seed":"`+seed+`"`)
		require.Len(t, ref.PrivateData.MiniMaxH3ReferenceVideoIDs, 1)
	}
	// 渠道被编辑后，旧任务仍然使用原来的站点和 Key。
	require.Equal(t, server.URL, film.PrivateData.NewAPIVideoBaseURL)
	replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a pending task contacted the replacement site")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer replacement.Close()
	require.NoError(t, db.Model(ch).Updates(map[string]any{"key": "rotated-key", "base_url": replacement.URL}).Error)
	dispatch := func(task *model.Task) {
		t.Helper()
		result, err := relay.SubmitQueuedMiniMaxH3Task(context.Background(), task)
		require.NoError(t, err)
		task.PrivateData.UpstreamTaskID, task.PrivateData.PendingRequest = result.UpstreamTaskID, nil
		task.Status, task.Progress, task.Data = model.TaskStatusSubmitted, "10%", result.TaskData
		won, err := task.UpdateWithStatus(model.TaskStatusDispatching)
		require.NoError(t, err)
		require.True(t, won)
	}
	poll := func(task *model.Task) *model.Task {
		t.Helper()
		require.NoError(t, service.UpdateVideoTasks(context.Background(), task.Platform,
			map[int][]string{task.ChannelId: {task.TaskID}}, map[string]*model.Task{task.TaskID: task}))
		stored, found, err := model.GetByTaskId(task.UserId, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		return stored
	}
	nativeTask := func(local *model.Task, platform constant.TaskPlatform) *model.Task {
		t.Helper()
		native, found, err := model.GetByTaskId(22, local.PrivateData.UpstreamTaskID)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, platform, native.Platform)
		require.NotEqual(t, local.TaskID, native.TaskID)
		return native
	}
	first = claimed[0]
	dispatch(first)
	nativeH3, nativeFilm := nativeTask(first, "59"), nativeTask(film, "54")
	require.Equal(t, model.TaskStatusNotStart, nativeH3.Status)
	require.Contains(t, string(nativeH3.PrivateData.PendingRequest), "minimax_h3_lightx2v_no_pic")
	first = poll(first)
	require.EqualValues(t, model.TaskStatusQueued, first.Status)
	require.Empty(t, first.PrivateData.ResultURL)
	blocked, err = model.ClaimMiniMaxH3Tasks(1)
	require.NoError(t, err)
	require.Empty(t, blocked, "an upstream wait must still occupy the local H3 slot")

	// 测试里两站共用一个库，所以只显式认领上游那一行；两个站各自在独立的轮询阶段写入自己的目录。
	nativeH3.Status = model.TaskStatusDispatching
	won, err := nativeH3.UpdateWithStatus(model.TaskStatusNotStart)
	require.NoError(t, err)
	require.True(t, won)
	dispatch(nativeH3)
	localDir, localPath := constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath
	constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath = nativeDir, "/source"
	for _, native := range []*model.Task{nativeH3, nativeFilm} {
		native = poll(native)
		require.EqualValues(t, model.TaskStatusSuccess, native.Status)
		require.Contains(t, native.PrivateData.ResultURL, server.URL+"/source/")
		require.FileExists(t, filepath.Join(nativeDir, filepath.Base(native.PrivateData.ResultURL)))
	}
	vendor.Close()
	constant.MiniMaxH3ResultDir, constant.MiniMaxH3ResultURLPath = localDir, localPath
	for _, task := range []*model.Task{first, film} {
		task = poll(task)
		require.EqualValues(t, model.TaskStatusSuccess, task.Status)
		require.Contains(t, task.PrivateData.ResultURL, "https://local.example/local-results/")
		getPublic := func(path string) []byte {
			t.Helper()
			w := request(http.MethodGet, path, "", "", 1)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			for _, private := range []string{nativeH3.TaskID, nativeFilm.TaskID, "private_vendor_id", "sk-testclient22", server.URL, vendor.URL, `"upstream_model_name"`, `"usage"`, `"cost"`} {
				require.NotContains(t, w.Body.String(), private)
			}
			return w.Body.Bytes()
		}
		// 通用接口和历史列表都要显示当前的视频，而不是创建任务时保存的入队回执。
		public := getPublic("/v1/videos/" + task.TaskID)
		var video struct {
			dto.OpenAIVideo
			URL string `json:"url"`
		}
		require.NoError(t, common.Unmarshal(public, &video))
		require.Equal(t, task.TaskID, video.ID)
		require.Equal(t, task.TaskID, video.TaskID)
		require.Equal(t, task.Properties.OriginModelName, video.Model)
		require.Equal(t, dto.VideoStatusCompleted, video.Status)
		require.Equal(t, 100, video.Progress)
		if task.Action == constant.TaskActionGenerate {
			require.Equal(t, "film", video.Model)
			require.Equal(t, "7", video.Seconds)
			require.Equal(t, task.PrivateData.ResultURL, video.Metadata["url"])
		} else {
			require.Equal(t, "clip", video.Model)
			require.Equal(t, task.PrivateData.ResultURL, video.URL)
		}
		checkItem := func(item dto.TaskDto) {
			t.Helper()
			require.Equal(t, task.TaskID, item.TaskID)
			require.Equal(t, "60", item.Platform)
			require.Equal(t, model.TaskStatusSuccess, item.Status)
			require.Equal(t, task.PrivateData.ResultURL, item.ResultURL)
			require.Equal(t, map[string]any{"input": "a local prompt", "origin_model_name": video.Model}, item.Properties)
			require.JSONEq(t, string(public), string(item.Data))
		}
		var generic dto.TaskResponse[dto.TaskDto]
		require.NoError(t, common.Unmarshal(getPublic("/v1/video/generations/"+task.TaskID), &generic))
		require.True(t, generic.IsSuccess())
		checkItem(generic.Data)
		var history struct {
			Data struct {
				Items []dto.TaskDto `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(getPublic("/api/task/self?p=1&page_size=20&action="+task.Action), &history))
		found := false
		for _, item := range history.Data.Items {
			require.Equal(t, task.Action, item.Action)
			if item.TaskID == task.TaskID {
				checkItem(item)
				found = true
			}
		}
		require.True(t, found, "missing task %s in playground history", task.TaskID)
	}
	require.Equal(t, 81, load(film.TaskID).PrivateData.NewAPIVideoTotalTokens)
	for _, suffix := range []string{"", "?include=no_usage", "?include=usage"} {
		w := request(http.MethodGet, "/v1/videos/"+film.TaskID+suffix, film.TaskID, "", 1)
		require.Equal(t, suffix == "?include=usage", strings.Contains(w.Body.String(), `"total_tokens":81`))
	}
	claimed, err = model.ClaimMiniMaxH3Tasks(1)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, second.TaskID, claimed[0].TaskID)
	server.Close()
	require.NoError(t, db.Delete(ch).Error)
	for _, task := range []*model.Task{first, film} {
		path := "/v1/videos/" + task.TaskID
		require.NotEqual(t, 200, request(http.MethodGet, path, task.TaskID, "", 3).Code)
		require.Equal(t, 404, request(http.MethodGet, path+"/content", task.TaskID, "", 3).Code)
		w := request(http.MethodGet, path+"/content?download=1", task.TaskID, "", 1)
		require.Equal(t, http.StatusPartialContent, w.Code, w.Body.String())
		require.Equal(t, "play", w.Body.String())
		ext := ".mp4"
		if task == film {
			ext = ".mov"
		}
		require.Contains(t, w.Header().Get("Content-Disposition"), task.TaskID+ext)
	}
}
