package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	taskautodl "github.com/QuantumNous/new-api/relay/channel/task/autodl"
	"github.com/QuantumNous/new-api/relay/channel/task/newapivideo"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type TaskSubmitResult struct {
	UpstreamTaskID string
	TaskData       []byte
	PendingRequest []byte
	Platform       constant.TaskPlatform
	Quota          int
	Queued         bool
	//PerCallPrice   types.PriceData
}

type miniMaxH3QueuedRequest struct {
	Model               string           `json:"model"`
	Prompt              string           `json:"prompt"`
	Seconds             string           `json:"seconds"`
	Task                string           `json:"task"`
	Conditions          []map[string]any `json:"conditions"`
	Target              map[string]any   `json:"target"`
	NumOutputsPerPrompt int              `json:"num_outputs_per_prompt"`
	NumInferenceSteps   int              `json:"num_inference_steps"`
	FlowShift           float64          `json:"flow_shift"`
	AudioFlowShift      float64          `json:"audio_flow_shift"`
	Seed                int64            `json:"seed"`
	OutputShortEdge     int              `json:"output_short_edge,omitempty"`
}

func encodeMiniMaxH3MultipartRequest(pendingRequest []byte) ([]byte, string, error) {
	var pending miniMaxH3QueuedRequest
	if err := common.Unmarshal(pendingRequest, &pending); err != nil {
		return nil, "", fmt.Errorf("parse MiniMax-H3 pending request: %w", err)
	}
	for i := range pending.Conditions {
		conditionType, _ := pending.Conditions[i]["type"].(string)
		if conditionType == "video" || conditionType == "video_audio" {
			continue
		}
		uri, _ := pending.Conditions[i]["uri"].(string)
		embeddedURI, err := service.EmbedMiniMaxH3FrameURI(uri)
		if err != nil {
			return nil, "", fmt.Errorf("embed MiniMax-H3 condition %d: %w", i, err)
		}
		pending.Conditions[i]["uri"] = embeddedURI
	}

	extraBody, err := common.Marshal(map[string]any{
		"task":             pending.Task,
		"conditions":       pending.Conditions,
		"target":           pending.Target,
		"audio_flow_shift": pending.AudioFlowShift,
	})
	if err != nil {
		return nil, "", fmt.Errorf("marshal MiniMax-H3 extra body: %w", err)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	fields := map[string]string{
		"model":                  pending.Model,
		"prompt":                 pending.Prompt,
		"seconds":                pending.Seconds,
		"num_outputs_per_prompt": strconv.Itoa(pending.NumOutputsPerPrompt),
		"num_inference_steps":    strconv.Itoa(pending.NumInferenceSteps),
		"flow_shift":             strconv.FormatFloat(pending.FlowShift, 'f', -1, 64),
		"seed":                   strconv.FormatInt(pending.Seed, 10),
		"extra_body":             string(extraBody),
	}
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			return nil, "", fmt.Errorf("write MiniMax-H3 multipart field %s: %w", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", fmt.Errorf("close MiniMax-H3 multipart request: %w", err)
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}

func cleanupMiniMaxH3PendingFrames(pendingRequest []byte) {
	var pending miniMaxH3QueuedRequest
	if err := common.Unmarshal(pendingRequest, &pending); err != nil {
		return
	}
	for _, condition := range pending.Conditions {
		frameURI, _ := condition["uri"].(string)
		_ = service.DeleteMiniMaxH3FrameURI(frameURI)
	}
}

// miniMaxH3ResponseSize 计算 MiniMax-H3 统一契约的展示分辨率：
// 1536P 请求固定返回 "1536P"，768P 请求按宽高比返回像素尺寸
// （与 autodl 适配器 resolutionFor 的横竖判定保持一致：先看 size，再看 aspect_ratio）。
func miniMaxH3ResponseSize(c *gin.Context) string {
	outputShortEdge := c.GetInt("minimax_h3_output_short_edge")
	if outputShortEdge <= 0 {
		if req, err := relaycommon.GetTaskRequest(c); err == nil {
			outputShortEdge, _ = service.MiniMaxH3RequestedShortEdge(req.ShortEdge)
		}
	}
	if outputShortEdge == service.MiniMaxH3UpscaleShortEdge {
		return "1536P"
	}
	if miniMaxH3RequestIsLandscape(c) {
		return "1344x768"
	}
	return "768x1344"
}

func miniMaxH3RequestIsLandscape(c *gin.Context) bool {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return false
	}
	value := strings.ToLower(strings.TrimSpace(req.Size))
	if value == "" {
		value = strings.ToLower(strings.TrimSpace(req.AspectRatio))
	}
	if strings.Contains(value, "16:9") {
		return true
	}
	if strings.Contains(value, "x") {
		parts := strings.SplitN(value, "x", 2)
		if len(parts) == 2 {
			width, widthErr := strconv.Atoi(strings.TrimSpace(parts[0]))
			height, heightErr := strconv.Atoi(strings.TrimSpace(parts[1]))
			if widthErr == nil && heightErr == nil && width > height {
				return true
			}
		}
	}
	return false
}

// marshalMiniMaxH3SubmitResponse keeps the POST /v1/videos response separate
// from the richer status-query contract. The task is queued locally, so this
// is the response the client receives before an upstream task exists.
func marshalMiniMaxH3SubmitResponse(taskID, modelName, seconds, size string, createdAt int64) ([]byte, error) {
	return common.Marshal(map[string]any{
		"id":         taskID,
		"task_id":    taskID,
		"object":     "video",
		"model":      modelName,
		"status":     dto.VideoStatusQueued,
		"progress":   0,
		"created_at": createdAt,
		"seconds":    seconds,
		"size":       size,
	})
}

// marshalAutoDLMiniMaxH3SubmitResponse mirrors the AutoDL adaptor's direct
// submit response. Both MiniMax-H3 channels expose the public task ID through
// both id and task_id in the create response.
func marshalAutoDLMiniMaxH3SubmitResponse(taskID, modelName, seconds, size string, createdAt int64) ([]byte, error) {
	video := dto.NewOpenAIVideo()
	video.ID = taskID
	video.TaskID = taskID
	video.Model = modelName
	video.CreatedAt = createdAt
	video.Seconds = seconds
	video.Size = size
	return common.Marshal(video)
}

// withMiniMaxH3Prompt adds the original request prompt to the queued create
// response. This response is persisted as task.Data and is also returned to
// the playground before the asynchronous upstream task starts.
func withMiniMaxH3Prompt(data []byte, prompt string) ([]byte, error) {
	var response map[string]any
	if err := common.Unmarshal(data, &response); err != nil {
		return nil, err
	}
	if strings.TrimSpace(prompt) != "" {
		response["prompt"] = prompt
	}
	return common.Marshal(response)
}

func SubmitQueuedMiniMaxH3Task(ctx context.Context, task *model.Task) (*service.MiniMaxH3SubmitResult, error) {
	if task == nil {
		return nil, errors.New("task is required")
	}
	if len(task.PrivateData.PendingRequest) == 0 {
		return nil, errors.New("MiniMax-H3 pending request is empty")
	}
	ch, err := model.GetChannelById(task.ChannelId, true)
	if err != nil {
		return nil, fmt.Errorf("get MiniMax-H3 channel: %w", err)
	}
	if task.Platform == constant.TaskPlatformNewAPIVideo {
		return newapivideo.SubmitQueuedTask(ctx, task, ch) // 入库时就是平台 60，按公开视频 API 派发
	}
	if ch.Type == constant.ChannelTypeNewAPIVideo {
		return nil, errors.New("video task channel changed before dispatch") // 渠道后来被改成 60，不能用新协议派发旧任务
	}
	if ch.Type == constant.ChannelTypeAutodl {
		return submitQueuedAutoDLMiniMaxH3Task(ctx, task, ch)
	}
	return submitQueuedSoraMiniMaxH3Task(ctx, task, ch)
}

// submitQueuedAutoDLMiniMaxH3Task 派发排队的 AutoDL MiniMax-H3 任务：
// PendingRequest 中保存了 workflow 与提交时构建好的请求体，直接提交到
// ComfyUI 工作流接口。
func submitQueuedAutoDLMiniMaxH3Task(ctx context.Context, task *model.Task, ch *model.Channel) (*service.MiniMaxH3SubmitResult, error) {
	var queued taskautodl.AutoDLQueuedRequest
	if err := common.Unmarshal(task.PrivateData.PendingRequest, &queued); err != nil {
		return nil, fmt.Errorf("parse AutoDL pending request: %w", err)
	}
	baseURL := constant.ChannelBaseURLs[ch.Type]
	if ch.GetBaseURL() != "" {
		baseURL = ch.GetBaseURL()
	}
	key := task.PrivateData.Key
	if key == "" {
		key = ch.Key
	}
	channelSetting := ch.GetSetting()
	upstreamTaskID, err := taskautodl.SubmitQueuedTaskWithSettings(ctx, baseURL, key, channelSetting, &queued)
	if err != nil {
		return nil, err
	}
	taskData, err := common.Marshal(service.BuildMiniMaxH3QueuedVideoResponse(
		task.TaskID, task.Properties.OriginModelName, queued.Size, task.CreatedAt))
	if err != nil {
		return nil, fmt.Errorf("marshal AutoDL queued response: %w", err)
	}
	return &service.MiniMaxH3SubmitResult{
		UpstreamTaskID: upstreamTaskID,
		TaskData:       taskData,
	}, nil
}

func submitQueuedSoraMiniMaxH3Task(ctx context.Context, task *model.Task, ch *model.Channel) (*service.MiniMaxH3SubmitResult, error) {
	baseURL := constant.ChannelBaseURLs[ch.Type]
	if ch.GetBaseURL() != "" {
		baseURL = ch.GetBaseURL()
	}
	var pending miniMaxH3QueuedRequest
	if err := common.Unmarshal(task.PrivateData.PendingRequest, &pending); err != nil {
		return nil, fmt.Errorf("parse MiniMax-H3 pending request: %w", err)
	}
	for i := range pending.Conditions {
		conditionType, _ := pending.Conditions[i]["type"].(string)
		if conditionType != "video" && conditionType != "video_audio" {
			continue
		}
		uri, _ := pending.Conditions[i]["uri"].(string)
		parsed, parseErr := url.Parse(uri)
		if parseErr != nil {
			return nil, fmt.Errorf("parse MiniMax-H3 reference video URI: %w", parseErr)
		}
		if parsed.Scheme == "file" {
			filename := filepath.Base(parsed.Path)
			if _, err := service.ResolveMiniMaxH3ReferenceVideoURI(task.UserId, filename); err != nil {
				return nil, err
			}
			publicURI, err := service.MiniMaxH3MediaPublicURL(task.PrivateData.PublicBaseURL, task.UserId, filename)
			if err != nil {
				return nil, err
			}
			pending.Conditions[i]["uri"] = publicURI
		}
	}
	encodedPending, err := common.Marshal(pending)
	if err != nil {
		return nil, fmt.Errorf("marshal MiniMax-H3 pending request: %w", err)
	}
	requestBody, contentType, err := encodeMiniMaxH3MultipartRequest(encodedPending)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/v1/videos", bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("build MiniMax-H3 request: %w", err)
	}
	key := task.PrivateData.Key
	if key == "" {
		key = ch.Key
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", contentType)

	channelSetting := ch.GetSetting()
	client, err := service.GetHttpClientWithProxySettings(channelSetting.Proxy, channelSetting)
	if err != nil {
		return nil, fmt.Errorf("build MiniMax-H3 HTTP client: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("submit MiniMax-H3 request: %w", err)
	}
	defer service.CloseResponseBodyGracefully(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("read MiniMax-H3 submit response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("MiniMax-H3 submit status %d: %s", resp.StatusCode, string(body))
	}

	var response map[string]any
	if err := common.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("parse MiniMax-H3 submit response: %w", err)
	}
	upstreamTaskID, _ := response["id"].(string)
	if upstreamTaskID == "" {
		upstreamTaskID, _ = response["task_id"].(string)
	}
	if upstreamTaskID == "" {
		return nil, errors.New("MiniMax-H3 submit response has no task id")
	}
	return &service.MiniMaxH3SubmitResult{
		UpstreamTaskID: upstreamTaskID,
		TaskData:       body,
	}, nil
}

// ResolveOriginTask 处理基于已有任务的提交（remix / continuation）：
// 查找原始任务、从中提取模型名称、将渠道锁定到原始任务的渠道
// （通过 info.LockedChannel，重试时复用同一渠道并轮换 key），
// 以及提取 OtherRatios（时长、分辨率）。
// 该函数在控制器的重试循环之前调用一次，其结果通过 info 字段和上下文持久化。
func ResolveOriginTask(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	// 检测 remix action
	path := c.Request.URL.Path
	if strings.Contains(path, "/v1/videos/") && strings.HasSuffix(path, "/remix") {
		info.Action = constant.TaskActionRemix
	}

	// 提取 remix 任务的 video_id
	if info.Action == constant.TaskActionRemix {
		videoID := c.Param("video_id")
		if strings.TrimSpace(videoID) == "" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("video_id is required"), "invalid_request", http.StatusBadRequest)
		}
		info.OriginTaskID = videoID
	}

	if info.OriginTaskID == "" {
		return nil
	}

	// 查找原始任务
	originTask, exist, err := model.GetByTaskId(info.UserId, info.OriginTaskID)
	if err != nil {
		return service.TaskErrorWrapper(err, "get_origin_task_failed", http.StatusInternalServerError)
	}
	if !exist {
		return service.TaskErrorWrapperLocal(errors.New("task_origin_not_exist"), "task_not_exist", http.StatusBadRequest)
	}

	// 从原始任务推导模型名称
	if info.OriginModelName == "" {
		if originTask.Properties.OriginModelName != "" {
			info.OriginModelName = originTask.Properties.OriginModelName
		} else if originTask.Properties.UpstreamModelName != "" {
			info.OriginModelName = originTask.Properties.UpstreamModelName
		} else {
			var taskData map[string]interface{}
			_ = common.Unmarshal(originTask.Data, &taskData)
			if m, ok := taskData["model"].(string); ok && m != "" {
				info.OriginModelName = m
			}
		}
	}

	// 锁定到原始任务的渠道（重试时复用同一渠道，轮换 key）
	ch, err := model.GetChannelById(originTask.ChannelId, true)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "channel_not_found", http.StatusBadRequest)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return service.TaskErrorWrapperLocal(errors.New("the channel of the origin task is disabled"), "task_channel_disable", http.StatusBadRequest)
	}
	info.LockedChannel = ch

	if originTask.ChannelId != info.ChannelId {
		key, _, newAPIError := ch.GetNextEnabledKey()
		if newAPIError != nil {
			return service.TaskErrorWrapper(newAPIError, "channel_no_available_key", newAPIError.StatusCode)
		}
		common.SetContextKey(c, constant.ContextKeyChannelKey, key)
		common.SetContextKey(c, constant.ContextKeyChannelType, ch.Type)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, ch.GetBaseURL())
		common.SetContextKey(c, constant.ContextKeyChannelId, originTask.ChannelId)

		info.ChannelBaseUrl = ch.GetBaseURL()
		info.ChannelId = originTask.ChannelId
		info.ChannelType = ch.Type
		info.ApiKey = key
	}

	// 提取 remix 参数（时长、分辨率 → OtherRatios）
	if info.Action == constant.TaskActionRemix {
		if originTask.PrivateData.BillingContext != nil {
			// 新的 remix 逻辑：直接从原始任务的 BillingContext 中提取 OtherRatios（如果存在）
			for s, f := range originTask.PrivateData.BillingContext.OtherRatios {
				info.PriceData.AddOtherRatio(s, f)
			}
		} else {
			// 旧的 remix 逻辑：直接从 task data 解析 seconds 和 size（如果存在）
			var taskData map[string]interface{}
			_ = common.Unmarshal(originTask.Data, &taskData)
			secondsStr, _ := taskData["seconds"].(string)
			seconds, _ := strconv.Atoi(secondsStr)
			if seconds <= 0 {
				seconds = 4
			}
			sizeStr, _ := taskData["size"].(string)
			if info.PriceData.OtherRatios == nil {
				info.PriceData.OtherRatios = map[string]float64{}
			}
			info.PriceData.OtherRatios["seconds"] = float64(seconds)
			info.PriceData.OtherRatios["size"] = 1
			if sizeStr == "1792x1024" || sizeStr == "1024x1792" {
				info.PriceData.OtherRatios["size"] = 1.666667
			}
		}
	}

	return nil
}

// RelayTaskSubmit 完成 task 提交的全部流程（每次尝试调用一次）：
// 刷新渠道元数据 → 确定 platform/adaptor → 验证请求 →
// 估算计费(EstimateBilling) → 计算价格 → 预扣费（仅首次）→
// 构建/发送/解析上游请求 → 提交后计费调整(AdjustBillingOnSubmit)。
// 控制器负责 defer Refund 和成功后 Settle。
func resolveTaskSubmissionPlatform(c *gin.Context, info *relaycommon.RelayInfo) constant.TaskPlatform {
	// MiniMax-H3 uses the OpenAI video protocol and the local database queue,
	// not MiniMax's Hailuo video protocol. Select its adaptor by model so a
	// MiniMax-type channel works the same as a Sora/OpenAI-type channel.
	channelType := c.GetInt("channel_type")
	if info != nil && info.ChannelMeta != nil && info.ChannelType != 0 {
		channelType = info.ChannelType
	}
	if channelType == constant.ChannelTypeNewAPIVideo {
		return constant.TaskPlatformNewAPIVideo // 类型 60 固定走自己的平台，不能被 H3 模型名改成 Sora
	}
	if info != nil && constant.IsMiniMaxH3Model(info.OriginModelName) && channelType != constant.ChannelTypeAutodl {
		return constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora))
	}

	platform := constant.TaskPlatform(c.GetString("platform"))
	if platform == "" {
		platform = GetTaskPlatform(c)
	}
	return platform
}

func validateMiniMaxH3OutputBilling(c *gin.Context, modelName string) *dto.TaskError {
	if c == nil {
		return nil
	}
	outputShortEdge := c.GetInt("minimax_h3_output_short_edge")
	// 公开名被映射成 H3 时，模型名本身不是 H3，但已经解析出短边，仍要校验 1536P 价格。
	mappedH3 := c.GetInt("channel_type") == constant.ChannelTypeNewAPIVideo && outputShortEdge > 0
	if !constant.IsMiniMaxH3Model(modelName) && !mappedH3 { // 既不是 H3 也不是映射过来的 H3
		return nil
	}
	if outputShortEdge <= 0 {
		if req, err := relaycommon.GetTaskRequest(c); err == nil {
			outputShortEdge, _ = service.MiniMaxH3RequestedShortEdge(req.ShortEdge)
		}
	}
	if outputShortEdge != service.MiniMaxH3UpscaleShortEdge {
		return nil
	}
	if billing_setting.SupportsPerSecondResolution(modelName, "1536P") {
		return nil
	}
	return service.TaskErrorWrapperLocal(
		fmt.Errorf("1536P output is not supported for model %s because its 1536P per-second billing price is not configured", modelName),
		"minimax_h3_1536p_not_supported",
		http.StatusBadRequest,
	)
}

func RelayTaskSubmit(c *gin.Context, info *relaycommon.RelayInfo) (*TaskSubmitResult, *dto.TaskError) {
	info.InitChannelMeta(c)
	if !service.IsChannelTypeCompatibleWithModel(info.OriginModelName, info.ChannelType) {
		return nil, service.TaskErrorWrapperLocal(
			fmt.Errorf("channel type %d does not support model %s", info.ChannelType, info.OriginModelName),
			"incompatible_channel_type",
			http.StatusBadRequest,
		)
	}

	// 1. 确定 platform → 创建适配器 → 验证请求
	platform := resolveTaskSubmissionPlatform(c, info)
	adaptor := GetTaskAdaptor(platform)
	if adaptor == nil {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("invalid api platform: %s", platform), "invalid_api_platform", http.StatusBadRequest)
	}
	adaptor.Init(info)
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 2. 确定模型名称
	modelName := info.OriginModelName
	if modelName == "" {
		modelName = service.CoverTaskActionToModelName(platform, info.Action)
	}

	// 2.5 应用渠道的模型映射（与同步任务对齐）
	info.OriginModelName = modelName
	info.UpstreamModelName = modelName
	if err := helper.ModelMappedHelper(c, info, nil); err != nil {
		return nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
	}
	if taskErr := validateMiniMaxH3OutputBilling(c, modelName); taskErr != nil {
		return nil, taskErr
	}

	// 3. 预生成公开 task ID（仅首次）
	if info.PublicTaskID == "" {
		info.PublicTaskID = model.GenerateTaskID()
	}

	// 4. 价格计算：基础模型价格
	info.OriginModelName = modelName
	priceData, err := helper.ModelPriceHelperPerCall(c, info)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest)
	}
	info.PriceData = priceData
	if info.PriceData.BillingMode == billing_setting.BillingModePerSecond {
		estimator, ok := adaptor.(channel.PerSecondBillingEstimator)
		if !ok {
			return nil, service.TaskErrorWrapperLocal(fmt.Errorf("task adaptor %s does not support per-second billing", adaptor.GetChannelName()), "per_second_billing_unsupported", http.StatusBadRequest)
		}
		resolution, seconds, outputCount, estimateErr := estimator.EstimatePerSecondBilling(c, info)
		if estimateErr != nil {
			return nil, service.TaskErrorWrapperLocal(estimateErr, "invalid_per_second_billing_parameters", http.StatusBadRequest)
		}
		if seconds <= 0 || outputCount <= 0 {
			return nil, service.TaskErrorWrapperLocal(fmt.Errorf("duration and output count must be positive"), "invalid_per_second_billing_parameters", http.StatusBadRequest)
		}
		resolution, unitPrice, resolveErr := billing_setting.ResolvePerSecondPrice(modelName, resolution)
		if resolveErr != nil {
			return nil, service.TaskErrorWrapperLocal(resolveErr, "resolution_price_not_configured", http.StatusBadRequest)
		}
		unitCount := decimal.NewFromFloat(seconds).Mul(decimal.NewFromInt(int64(outputCount)))
		quota, quotaErr := helper.CalculatePerSecondQuota(unitPrice, seconds, outputCount, info.PriceData.GroupRatioInfo.GroupRatio)
		if quotaErr != nil {
			return nil, service.TaskErrorWrapperLocal(quotaErr, "per_second_quota_overflow", http.StatusBadRequest)
		}
		info.PriceData.Resolution = resolution
		info.PriceData.UnitPrice = unitPrice
		info.PriceData.ModelPrice = unitPrice
		info.PriceData.UnitCount = unitCount.InexactFloat64()
		info.PriceData.OutputCount = outputCount
		info.PriceData.Quota = quota
		info.PriceData.BaseQuota = quota
	}

	// 5. 计费估算：让适配器根据用户请求提供 OtherRatios（时长、分辨率等）
	//    必须在 ModelPriceHelperPerCall 之后调用（它会重建 PriceData）。
	//    ResolveOriginTask 可能已在 remix 路径中预设了 OtherRatios，此处合并。
	if info.PriceData.BillingMode != billing_setting.BillingModePerSecond {
		if estimatedRatios := adaptor.EstimateBilling(c, info); len(estimatedRatios) > 0 {
			for k, v := range estimatedRatios {
				info.PriceData.AddOtherRatio(k, v)
			}
		}
	}

	// 6. 将 OtherRatios 应用到基础额度
	if !common.StringsContains(constant.TaskPricePatches, modelName) {
		for _, ra := range info.PriceData.OtherRatios {
			if ra != 1.0 {
				info.PriceData.Quota = int(float64(info.PriceData.Quota) * ra)
			}
		}
	}
	if info.PriceData.BaseQuota == 0 {
		info.PriceData.BaseQuota = info.PriceData.Quota
	}
	info.PriceData.Quota = info.PriceData.MainSiteDiscount.ApplyNonCacheQuota(info.PriceData.Quota)
	providerUnitCount := decimal.NewFromInt(int64(info.GetEstimatePromptTokens()))
	if info.PriceData.BillingMode == billing_setting.BillingModePerSecond {
		providerUnitCount = decimal.NewFromFloat(info.PriceData.UnitCount)
	}
	providerQuota, importCostQuota, applied := 0, 0, false
	if info.PriceData.BillingMode == billing_setting.BillingModePerSecond {
		providerQuota, importCostQuota, applied = service.ApplyProviderPerUnitPricingQuota(c, info.PriceData.Quota, decimal.Zero, info.PriceData.GroupRatioInfo.GroupRatio, providerUnitCount)
	} else {
		providerQuota, importCostQuota, applied = service.ApplyProviderPricingQuota(c, info.PriceData.Quota, decimal.Zero, info.PriceData.UsePrice, info.PriceData.GroupRatioInfo.GroupRatio, int(providerUnitCount.IntPart()), int(providerUnitCount.IntPart()))
	}
	if applied {
		info.PriceData.ProviderBaseQuota = importCostQuota
		info.PriceData.Quota = providerQuota
		common.SetContextKey(c, constant.ContextKeyProviderBaseQuota, importCostQuota)
		common.SetContextKey(c, constant.ContextKeyProviderUserQuota, providerQuota)
		if ownerUserID := common.GetContextKeyInt(c, constant.ContextKeyProviderOwnerUserId); ownerUserID > 0 {
			if importCostQuota > 0 {
				rewardReserved, reserveErr := model.ReserveProviderCost(info.ProviderId, ownerUserID, importCostQuota)
				if reserveErr != nil {
					return nil, service.TaskErrorWrapperLocal(reserveErr, "provider_quota_not_enough", http.StatusForbidden)
				}
				info.ProviderOwnerReservedQuota = importCostQuota
				info.ProviderOwnerReservedRewardQuota = rewardReserved
			}
		}
	}

	// 7. 预扣费（仅首次 — 重试时 info.Billing 已存在，跳过）
	if info.Billing == nil && !info.PriceData.FreeModel {
		info.ForcePreConsume = true
		if apiErr := service.PreConsumeBilling(c, info.PriceData.Quota, info); apiErr != nil {
			return nil, service.TaskErrorFromAPIError(apiErr)
		}
	}

	// 8. 构建请求体
	requestBody, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		if platform == constant.TaskPlatformNewAPIVideo {
			var pathErr *fs.PathError     // 路径类错误单独处理，避免把本地路径回给调用方
			if errors.As(err, &pathErr) { // 素材目录打不开属于服务端故障
				common.SysLog("video media storage failed: " + err.Error())
				return nil, service.TaskErrorWrapperLocal(errors.New("video media storage unavailable"), "video_media_storage_failed", http.StatusInternalServerError) // 只记日志，对外用固定句子
			}
			return nil, service.TaskErrorWrapperLocal(err, "invalid_video_request", http.StatusBadRequest) // 其余构建失败视为请求不合法
		}
		return nil, service.TaskErrorWrapper(err, "build_request_failed", http.StatusInternalServerError)
	}

	// 9. 发送请求
	if info.Action == constant.TaskActionMiniMaxH3Generate {
		pendingRequest, err := io.ReadAll(requestBody)
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "read_minimax_h3_request_failed", http.StatusInternalServerError)
		}
		if platform == constant.TaskPlatformNewAPIVideo {
			req, _ := relaycommon.GetTaskRequest(c)
			video := service.BuildMiniMaxH3QueuedVideoResponse(info.PublicTaskID, modelName, miniMaxH3ResponseSize(c), time.Now().Unix())
			video["prompt"] = req.Prompt // 受理回执带上调用方的提示词
			data, err := common.Marshal(video)
			if err != nil {
				return nil, service.TaskErrorWrapperLocal(err, "marshal_minimax_h3_queued_response_failed", http.StatusInternalServerError)
			}
			return &TaskSubmitResult{
				TaskData: data, PendingRequest: pendingRequest, Platform: platform, // 待派发字段随任务入库
				Quota: info.PriceData.Quota, Queued: true, // 标记入队，控制器据此唤醒派发
			}, nil
		}
		if info.ChannelType == constant.ChannelTypeAutodl {
			// AutoDL 渠道：请求体（媒体上传已完成）与 workflow 一并持久化，
			// 由本地 MiniMax-H3 并发队列派发提交，与 sora 渠道共用同一套
			// 并发统计、排队与超时清理逻辑。
			var body map[string]any
			if err := common.Unmarshal(pendingRequest, &body); err != nil {
				return nil, service.TaskErrorWrapper(err, "parse_minimax_h3_request_failed", http.StatusInternalServerError)
			}
			size := miniMaxH3ResponseSize(c)
			queued, err := taskautodl.BuildQueuedRequest(c.GetString("minimax_h3_task_type"), size, body)
			if err != nil {
				return nil, service.TaskErrorWrapper(err, "invalid_minimax_h3_task_type", http.StatusBadRequest)
			}
			pendingJSON, err := common.Marshal(queued)
			if err != nil {
				return nil, service.TaskErrorWrapper(err, "marshal_minimax_h3_pending_request_failed", http.StatusInternalServerError)
			}
			queuedData, err := marshalAutoDLMiniMaxH3SubmitResponse(
				info.PublicTaskID, info.OriginModelName, service.MiniMaxH3VideoSeconds, size, time.Now().Unix())
			if err != nil {
				return nil, service.TaskErrorWrapper(err, "marshal_minimax_h3_queued_response_failed", http.StatusInternalServerError)
			}
			prompt, _ := queued.Body["prompt"].(string)
			queuedData, err = withMiniMaxH3Prompt(queuedData, prompt)
			if err != nil {
				return nil, service.TaskErrorWrapper(err, "marshal_minimax_h3_prompt_response_failed", http.StatusInternalServerError)
			}
			return &TaskSubmitResult{
				TaskData:       queuedData,
				PendingRequest: pendingJSON,
				Platform:       platform,
				Quota:          info.PriceData.Quota,
				Queued:         true,
			}, nil
		}
		var pending miniMaxH3QueuedRequest
		if err := common.Unmarshal(pendingRequest, &pending); err != nil {
			return nil, service.TaskErrorWrapper(err, "parse_minimax_h3_request_failed", http.StatusInternalServerError)
		}
		if outputShortEdge, ok := c.Get("minimax_h3_output_short_edge"); ok {
			if value, ok := outputShortEdge.(int); ok {
				pending.OutputShortEdge = value
				pendingRequest, _ = common.Marshal(pending)
			}
		}
		size := "768x1344"
		if pending.Target["aspect_ratio"] == "16:9" {
			size = "1344x768"
		}
		if pending.OutputShortEdge == service.MiniMaxH3UpscaleShortEdge {
			size = "1536P"
		}
		queuedData, err := marshalMiniMaxH3SubmitResponse(
			info.PublicTaskID, info.OriginModelName, pending.Seconds, size, time.Now().Unix())
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "marshal_minimax_h3_queued_response_failed", http.StatusInternalServerError)
		}
		queuedData, err = withMiniMaxH3Prompt(queuedData, pending.Prompt)
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "marshal_minimax_h3_prompt_response_failed", http.StatusInternalServerError)
		}
		return &TaskSubmitResult{
			TaskData:       queuedData,
			PendingRequest: pendingRequest,
			Platform:       platform,
			Quota:          info.PriceData.Quota,
			Queued:         true,
		}, nil
	}

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "do_request_failed", http.StatusInternalServerError)
	}
	if resp != nil && resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		service.CloseResponseBodyGracefully(resp)
		if normalizer, ok := adaptor.(channel.TaskHTTPErrorNormalizer); ok {
			if normalized := normalizer.NormalizeHTTPError(responseBody, resp.StatusCode); normalized != nil {
				if info.ChannelType == constant.ChannelTypeNewAPIVideo {
					normalized.Message = newapivideo.StripUpstreamBaseURL(normalized.Message, info.ChannelBaseUrl)
				}
				return nil, normalized
			}
		}
		return nil, service.TaskErrorWrapper(fmt.Errorf("%s", string(responseBody)), "fail_to_fetch_task", resp.StatusCode)
	}

	// 10. 返回 OtherRatios 给下游（header 必须在 DoResponse 写 body 之前设置）
	otherRatios := info.PriceData.OtherRatios
	if otherRatios == nil {
		otherRatios = map[string]float64{}
	}
	ratiosJSON, _ := common.Marshal(otherRatios)
	c.Header("X-New-Api-Other-Ratios", string(ratiosJSON))

	// 11. 解析响应
	upstreamTaskID, taskData, taskErr := adaptor.DoResponse(c, resp, info)
	if taskErr != nil {
		return nil, taskErr
	}

	// 11. 提交后计费调整：让适配器根据上游实际返回调整 OtherRatios
	finalQuota := info.PriceData.Quota
	if adjustedRatios := adaptor.AdjustBillingOnSubmit(info, taskData); len(adjustedRatios) > 0 {
		// 基于调整后的 ratios 重新计算 quota
		finalQuota = recalcQuotaFromRatios(c, info, adjustedRatios)
		info.PriceData.OtherRatios = adjustedRatios
		info.PriceData.Quota = finalQuota
	}

	return &TaskSubmitResult{
		UpstreamTaskID: upstreamTaskID,
		TaskData:       taskData,
		Platform:       platform,
		Quota:          finalQuota,
	}, nil
}

// recalcQuotaFromRatios 根据 adjustedRatios 重新计算 quota。
// 公式: baseQuota × ∏(ratio) — 其中 baseQuota 是不含 OtherRatios 的基础额度。
func recalcQuotaFromRatios(c *gin.Context, info *relaycommon.RelayInfo, ratios map[string]float64) int {
	// 从 PriceData 获取不含 OtherRatios 的基础价格
	baseQuota := info.PriceData.BaseQuota
	if baseQuota == 0 {
		baseQuota = info.PriceData.Quota
	}
	// 先除掉原有的 OtherRatios 恢复基础额度
	for _, ra := range info.PriceData.OtherRatios {
		if ra != 1.0 && ra > 0 {
			baseQuota = int(float64(baseQuota) / ra)
		}
	}
	// 应用新的 ratios
	result := float64(baseQuota)
	for _, ra := range ratios {
		if ra != 1.0 {
			result *= ra
		}
	}
	mainSiteQuota := int(result)
	info.PriceData.BaseQuota = mainSiteQuota
	if providerQuota, importCostQuota, applied := service.ApplyProviderPricingQuota(c, mainSiteQuota, decimal.Zero, info.PriceData.UsePrice, info.PriceData.GroupRatioInfo.GroupRatio, info.GetEstimatePromptTokens(), info.GetEstimatePromptTokens()); applied {
		info.PriceData.ProviderBaseQuota = importCostQuota
		common.SetContextKey(c, constant.ContextKeyProviderBaseQuota, importCostQuota)
		common.SetContextKey(c, constant.ContextKeyProviderUserQuota, providerQuota)
		return providerQuota
	}
	return info.PriceData.MainSiteDiscount.ApplyNonCacheQuota(mainSiteQuota)
}

var fetchRespBuilders = map[int]func(c *gin.Context) (respBody []byte, taskResp *dto.TaskError){
	relayconstant.RelayModeSunoFetchByID:  sunoFetchByIDRespBodyBuilder,
	relayconstant.RelayModeSunoFetch:      sunoFetchRespBodyBuilder,
	relayconstant.RelayModeVideoFetchByID: videoFetchByIDRespBodyBuilder,
}

func RelayTaskFetch(c *gin.Context, relayMode int) (taskResp *dto.TaskError) {
	relayMode = resolveTaskFetchRelayMode(c, relayMode)
	respBuilder, ok := fetchRespBuilders[relayMode]
	if !ok {
		return service.TaskErrorWrapperLocal(errors.New("invalid_relay_mode"), "invalid_relay_mode", http.StatusBadRequest)
	}

	respBody, taskErr := respBuilder(c)
	if taskErr != nil {
		return taskErr
	}
	if len(respBody) == 0 {
		respBody = []byte("{\"code\":\"success\",\"data\":null}")
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	_, err := io.Copy(c.Writer, bytes.NewBuffer(respBody))
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "copy_response_body_failed", http.StatusInternalServerError)
		return
	}
	return
}

func resolveTaskFetchRelayMode(c *gin.Context, relayMode int) int {
	if relayMode != relayconstant.RelayModeUnknown || c == nil || c.Request == nil {
		return relayMode
	}
	if c.Request.Method == http.MethodGet && strings.HasPrefix(c.Request.URL.Path, "/v1/videos/") {
		return relayconstant.RelayModeVideoFetchByID
	}
	return relayMode
}

func sunoFetchRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	userId := c.GetInt("id")
	var condition = struct {
		IDs    []any  `json:"ids"`
		Action string `json:"action"`
	}{}
	err := c.BindJSON(&condition)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "invalid_request", http.StatusBadRequest)
		return
	}
	var tasks []any
	if len(condition.IDs) > 0 {
		taskModels, err := model.GetByTaskIds(userId, condition.IDs)
		if err != nil {
			taskResp = service.TaskErrorWrapper(err, "get_tasks_failed", http.StatusInternalServerError)
			return
		}
		for _, task := range taskModels {
			tasks = append(tasks, TaskModel2Dto(task))
		}
	} else {
		tasks = make([]any, 0)
	}
	respBody, err = common.Marshal(dto.TaskResponse[[]any]{
		Code: "success",
		Data: tasks,
	})
	return
}

func sunoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("id")
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask),
	})
	return
}

func videoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("task_id")
	if taskId == "" {
		taskId = c.GetString("task_id")
	}
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	isOpenAIVideoAPI := strings.HasPrefix(c.Request.RequestURI, "/v1/videos/")

	// Gemini/Vertex 支持实时查询：用户 fetch 时直接从上游拉取最新状态
	if realtimeResp := tryRealtimeFetch(originTask, isOpenAIVideoAPI); len(realtimeResp) > 0 {
		respBody = realtimeResp
		return
	}

	// OpenAI Video API 格式: 走各 adaptor 的 ConvertToOpenAIVideo
	if isOpenAIVideoAPI {
		adaptor := GetTaskAdaptor(originTask.Platform)
		if adaptor == nil {
			taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("invalid channel id: %d", originTask.ChannelId), "invalid_channel_id", http.StatusBadRequest)
			return
		}
		if converter, ok := adaptor.(channel.OpenAIVideoConverter); ok {
			openAIVideoData, err := converter.ConvertToOpenAIVideo(originTask)
			if err != nil {
				taskResp = service.TaskErrorWrapper(err, "convert_to_openai_video_failed", http.StatusInternalServerError)
				return
			}
			if c.Query("include") == "usage" { // 只有显式要求时才补 Seedance 用量
				openAIVideoData, err = newapivideo.WithSeedanceUsage(originTask, openAIVideoData) // 归属已在前面核对过
				if err != nil {
					taskResp = service.TaskErrorWrapper(err, "video_usage_failed", http.StatusInternalServerError)
					return
				}
			}
			respBody, err = rewriteVideoFileResponse(c, openAIVideoData)
			if err != nil {
				taskResp = service.TaskErrorWrapper(err, "rewrite_video_file_response_failed", http.StatusInternalServerError)
				return
			}
			return
		}
		taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("not_implemented:%s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
		return
	}

	// 通用 TaskDto 格式
	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask),
	})
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "marshal_response_failed", http.StatusInternalServerError)
	}
	return
}

// rewriteVideoFileResponse exposes an upstream file path through the public SGLang route.
func rewriteVideoFileResponse(c *gin.Context, data []byte) ([]byte, error) {
	var response map[string]any
	if err := common.Unmarshal(data, &response); err != nil {
		return nil, err
	}

	filePath, ok := response["file_path"].(string)
	filePath = service.NormalizeSGLangFilePath(filePath)
	if !ok || filePath == "" {
		return data, nil
	}

	baseURLCandidates := common.GetRequestBaseURLCandidates(c)
	if len(baseURLCandidates) == 0 {
		return data, nil
	}

	// The forwarded host is the last candidate when present and represents the
	// public reverse-proxy origin rather than an internal upstream host.
	baseURL := baseURLCandidates[len(baseURLCandidates)-1]
	delete(response, "file_path")
	delete(response, "file_paths")
	response["content"] = map[string]any{
		"url": strings.TrimRight(baseURL, "/") + "/sglang/" + strings.TrimLeft(filePath, "/"),
	}

	return common.Marshal(response)
}

// tryRealtimeFetch 尝试从上游实时拉取 Gemini/Vertex 任务状态。
// 仅当渠道类型为 Gemini 或 Vertex 时触发；其他渠道或出错时返回 nil。
// 当非 OpenAI Video API 时，还会构建自定义格式的响应体。
func tryRealtimeFetch(task *model.Task, isOpenAIVideoAPI bool) []byte {
	if task.Platform == constant.TaskPlatformNewAPIVideo { // 平台 60 不走 Gemini/Vertex 的实时查询
		return nil // 直接交给本地任务状态
	}
	channelModel, err := model.GetChannelById(task.ChannelId, true)
	if err != nil {
		return nil
	}
	if channelModel.Type != constant.ChannelTypeVertexAi && channelModel.Type != constant.ChannelTypeGemini {
		return nil
	}

	baseURL := constant.ChannelBaseURLs[channelModel.Type]
	if channelModel.GetBaseURL() != "" {
		baseURL = channelModel.GetBaseURL()
	}
	proxy := channelModel.GetSetting().Proxy
	adaptor := GetTaskAdaptor(constant.TaskPlatform(strconv.Itoa(channelModel.Type)))
	if adaptor == nil {
		return nil
	}

	resp, err := adaptor.FetchTask(baseURL, channelModel.Key, map[string]any{
		"task_id": task.GetUpstreamTaskID(),
		"action":  task.Action,
	}, proxy)
	if err != nil || resp == nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	ti, err := adaptor.ParseTaskResult(body)
	if err != nil || ti == nil {
		return nil
	}

	snap := task.Snapshot()

	// 将上游最新状态更新到 task
	if ti.Status != "" {
		task.Status = model.TaskStatus(ti.Status)
	}
	if ti.Progress != "" {
		task.Progress = ti.Progress
	}
	if strings.HasPrefix(ti.Url, "data:") {
		// data: URI — kept in Data, not ResultURL
	} else if ti.Url != "" {
		task.PrivateData.ResultURL = ti.Url
	} else if task.Status == model.TaskStatusSuccess {
		// No URL from adaptor — construct proxy URL using public task ID
		task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
	}

	if !snap.Equal(task.Snapshot()) {
		_, _ = task.UpdateWithStatus(snap.Status)
	}

	// OpenAI Video API 由调用者的 ConvertToOpenAIVideo 分支处理
	if isOpenAIVideoAPI {
		return nil
	}

	// 非 OpenAI Video API: 构建自定义格式响应
	format := detectVideoFormat(body)
	out := map[string]any{
		"error":    nil,
		"format":   format,
		"metadata": nil,
		"status":   mapTaskStatusToSimple(task.Status),
		"task_id":  task.TaskID,
		"url":      task.GetResultURL(),
	}
	respBody, _ := common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: out,
	})
	return respBody
}

// detectVideoFormat 从 Gemini/Vertex 原始响应中探测视频格式
func detectVideoFormat(rawBody []byte) string {
	var raw map[string]any
	if err := common.Unmarshal(rawBody, &raw); err != nil {
		return "mp4"
	}
	respObj, ok := raw["response"].(map[string]any)
	if !ok {
		return "mp4"
	}
	vids, ok := respObj["videos"].([]any)
	if !ok || len(vids) == 0 {
		return "mp4"
	}
	v0, ok := vids[0].(map[string]any)
	if !ok {
		return "mp4"
	}
	mt, ok := v0["mimeType"].(string)
	if !ok || mt == "" || strings.Contains(mt, "mp4") {
		return "mp4"
	}
	return mt
}

// mapTaskStatusToSimple 将内部 TaskStatus 映射为简化状态字符串
func mapTaskStatusToSimple(status model.TaskStatus) string {
	switch status {
	case model.TaskStatusSuccess:
		return "succeeded"
	case model.TaskStatusFailure:
		return "failed"
	case model.TaskStatusQueued, model.TaskStatusSubmitted:
		return "queued"
	default:
		return "processing"
	}
}

func TaskModel2Dto(task *model.Task) *dto.TaskDto {
	properties, resultURL, data := task.Properties, task.GetResultURL(), task.Data
	if task.Platform == constant.TaskPlatformNewAPIVideo {
		// 库存 Data 只是受理回执，不是当前状态。历史和两条查询都用同一份公开视图，
		// 失败时也一样。
		properties.UpstreamModelName = ""      // 不把映射后的上游模型名暴露出去
		resultURL = task.PrivateData.ResultURL // 只用本站成品地址
		var err error
		data, err = (&newapivideo.TaskAdaptor{}).ConvertToOpenAIVideo(task) // 按本站当前状态重建公开对象
		if err != nil {
			// 重建失败时不退回未校验的受理回执。
			common.SysLog(fmt.Sprintf("cannot rebuild video history for %s: %v", task.TaskID, err))
			data = nil // 公开历史里留空，不输出上游原文
		}
	} else if properties.OriginModelName != "" {
		properties.UpstreamModelName = properties.OriginModelName // 对外不让映射后的上游模型名出现
	}
	// 旧查询和历史仍带库存原文。按本站公开信息替换响应副本里的映射模型名和厂商临时地址。
	data = localizePublicTaskData(data, resultURL, properties.OriginModelName)
	return &dto.TaskDto{
		ID:         task.ID,
		CreatedAt:  task.CreatedAt,
		UpdatedAt:  task.UpdatedAt,
		TaskID:     task.TaskID,
		Platform:   string(task.Platform),
		UserId:     task.UserId,
		Group:      task.Group,
		ChannelId:  task.ChannelId,
		Quota:      task.Quota,
		Action:     task.Action,
		Status:     string(task.Status),
		FailReason: task.FailReason,
		ResultURL:  resultURL, // 平台 60 时已换成本站地址
		SubmitTime: task.SubmitTime,
		StartTime:  task.StartTime,
		FinishTime: task.FinishTime,
		Progress:   task.Progress,
		Properties: properties, // 平台 60 时已去掉上游模型名
		Username:   task.Username,
		Data:       data, // 平台 60 时是重建后的公开视频对象；有本站成品时已换掉 content.video_url
	}
}

// localizePublicTaskData 把响应副本里的映射模型名换成本站公开模型名，把 content.video_url 换成本站成品地址。
// 本站成品还没落盘时清空厂商视频地址。结算仍读取库存 task.Data，所以这里只返回副本，不改原切片。
func localizePublicTaskData(data json.RawMessage, resultURL, originModelName string) json.RawMessage {
	resultURL = strings.TrimSpace(resultURL)
	originModelName = strings.TrimSpace(originModelName)
	if len(data) == 0 {
		return data
	}
	var payload map[string]json.RawMessage
	if err := common.Unmarshal(data, &payload); err != nil || len(payload) == 0 {
		return data
	}
	changed := false
	if originModelName != "" {
		if rawModel, ok := payload["model"]; ok {
			var modelName string
			if err := common.Unmarshal(rawModel, &modelName); err == nil && modelName != originModelName {
				if replaced, err := common.Marshal(originModelName); err == nil {
					payload["model"] = replaced
					changed = true
				}
			}
		}
	}
	if contentRaw, ok := payload["content"]; ok && len(bytes.TrimSpace(contentRaw)) > 0 {
		var content map[string]json.RawMessage
		if err := common.Unmarshal(contentRaw, &content); err == nil && len(content) > 0 {
			if rawURL, ok := content["video_url"]; ok {
				var videoURL string
				if err := common.Unmarshal(rawURL, &videoURL); err == nil {
					videoURL = strings.TrimSpace(videoURL)
					targetURL := ""
					if isHTTPResultURL(resultURL) {
						targetURL = resultURL
					}
					if videoURL != "" && videoURL != targetURL && (targetURL != "" || isHTTPResultURL(videoURL)) {
						if replaced, err := common.Marshal(targetURL); err == nil {
							content["video_url"] = replaced
							if rewrittenContent, err := common.Marshal(content); err == nil {
								payload["content"] = rewrittenContent
								changed = true
							}
						}
					}
				}
			}
		}
	}
	if !changed {
		return data
	}
	out, err := common.Marshal(payload)
	if err != nil {
		return data
	}
	return out
}

func isHTTPResultURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return false // FailReason 里的错误文本不能写进视频地址
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}
