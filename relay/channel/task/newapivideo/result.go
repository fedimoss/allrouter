package newapivideo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// quotaMessage 是没有可读句子时额度不足的固定短句，内部另用标识触发故障转移。
const quotaMessage = "Insufficient quota."

// publicError 返回上游错误原文。没有可读句子时才用固定短句。
func publicError(body []byte) string {
	message, quota := unwrapVideoError(body)
	if message == "" {
		if quota { // 只有错误码、没有句子时，额度不足仍用原来的固定短句
			return quotaMessage
		}
		return "video request failed"
	}
	return message
}

// unwrapVideoError 剥开网关套住的 JSON，并认出额度不足，供故障转移使用。
func unwrapVideoError(body []byte) (string, bool) {
	message := ""
	quota := false
	for depth := 0; depth < 3; depth++ { // 最多剥三层，避免异常响应死循环
		var e struct {
			Code         string               `json:"code"`
			Message      string               `json:"message"`
			ErrorMessage string               `json:"errorMessage"`
			Error        dto.OpenAIVideoError `json:"error"`
		}
		if common.Unmarshal(body, &e) != nil { // 不是 JSON 时停在已取出的句子
			break
		}
		for _, code := range []string{e.Code, e.Error.Code} { // 顶层和 error 里的错误码都认
			switch strings.ToLower(code) {
			case "insufficient_quota", "insufficient_user_quota", "pre_consume_token_quota_failed", "provider_quota_not_enough":
				quota = true
			}
		}
		message = firstValue(e.Error.Message, e.ErrorMessage, e.Message) // 按这个顺序取第一条非空说明
		lower := strings.ToLower(message)
		if strings.Contains(lower, "insufficient quota") || strings.Contains(lower, "insufficient_quota") ||
			strings.Contains(lower, "insufficient balance") || strings.Contains(message, "额度不足") || strings.Contains(message, "余额不足") {
			quota = true
		}
		if !strings.HasPrefix(strings.TrimSpace(message), "{") { // 不是嵌套 JSON 就可以停
			break
		}
		body = []byte(message) // 再解析内层
	}
	return strings.TrimSpace(message), quota
}

// StripUpstreamBaseURL 只从错误原文里去掉渠道根地址，其余句子保持不变。
func StripUpstreamBaseURL(message, baseURL string) string {
	message = strings.TrimSpace(message)
	baseURL = strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	if message == "" || baseURL == "" {
		return message
	}
	lowerMessage := strings.ToLower(message)
	lowerBase := strings.ToLower(baseURL)
	if len(message) != len(lowerMessage) || len(baseURL) != len(lowerBase) {
		return strings.TrimSpace(strings.ReplaceAll(message, baseURL, ""))
	}
	var b strings.Builder
	for {
		i := strings.Index(lowerMessage, lowerBase)
		if i < 0 {
			b.WriteString(message)
			break
		}
		b.WriteString(message[:i])
		message = message[i+len(baseURL):]
		lowerMessage = lowerMessage[i+len(lowerBase):]
	}
	return strings.TrimSpace(b.String())
}

// NormalizeHTTPError 保留上游错误原文；额度不足时只改写内部原因供故障转移识别。
func (*TaskAdaptor) NormalizeHTTPError(body []byte, statusCode int) *dto.TaskError {
	message, quota := unwrapVideoError(body)
	if message == "" {
		if quota {
			message = quotaMessage
		} else {
			message = "video request failed"
		}
	}
	taskErr := service.TaskErrorWrapper(errors.New(message), "video_request_failed", statusCode)
	if quota {
		// 对外仍是上游原文。内部原因只用来触发原来的额度故障转移。
		taskErr.Error = errors.New("insufficient_quota")
	}
	return taskErr
}

// responseTaskID 核对 id 与旧的 task_id 指向同一个本站公开任务，并拒绝路径字符。
func responseTaskID(id, legacyID string) string {
	if id != "" && legacyID != "" && id != legacyID { // 两个字段都有但不一致，不能采用
		return ""
	}
	id = firstValue(id, legacyID)
	if id == "." || id == ".." || strings.ContainsAny(id, "/\\?#\r\n") { // 防止被当成路径或换行注入
		return ""
	}
	return id
}

// readSubmission 读取提交回执，只在成功且任务号合法时返回上游任务号。
func readSubmission(resp *http.Response, baseURL string) (string, error) {
	if resp == nil || resp.Body == nil {
		return "", errors.New("empty video submission response")
	}
	defer service.CloseResponseBodyGracefully(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // 回执最多读 1MB
	if err != nil {
		return "", errors.New("cannot read video submission response")
	}
	var video dto.OpenAIVideo
	// 非 200、不是视频对象、已失败或带 error 都返回上游错误原文。
	if resp.StatusCode != http.StatusOK || common.Unmarshal(body, &video) != nil || video.Status == dto.VideoStatusFailed || video.Error != nil {
		return "", errors.New(StripUpstreamBaseURL(publicError(body), baseURL))
	}
	id := responseTaskID(video.ID, video.TaskID)
	if id == "" { // 没有可用任务号时返回上游原文
		return "", errors.New(StripUpstreamBaseURL(publicError(body), baseURL))
	}
	return id, nil
}

// FetchTask 用钉住的根地址查询上游任务；Seedance 才附带用量参数。
func (a *TaskAdaptor) FetchTask(baseURL, key string, body map[string]any, proxy string) (*http.Response, error) {
	endpoint, err := videosURL(baseURL)
	if err != nil {
		return nil, err
	}
	id, _ := body["task_id"].(string)
	if id == "" { // 没有上游任务号就不能查询
		return nil, errors.New("missing video task id")
	}
	endpoint += "/" + url.PathEscape(id)               // 任务号放进路径，不拼进查询串
	if body["action"] == constant.TaskActionGenerate { // 只有 Seedance 需要用量，H3 不带这个参数
		endpoint += "?include=usage"
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if err := setHeaders(req, key, ""); err != nil { // 查询没有请求体
		return nil, err
	}
	client, err := service.GetHttpClientWithProxySettings(proxy, a.HTTPSettings(proxy))
	if err != nil {
		return nil, err
	}
	// 轮询是串行的。状态接口卡住时不能拖住后面所有任务，全局超时关闭时也要有上限。
	pollClient := *client // 复制一份，避免改到共享客户端的超时
	if pollClient.Timeout <= 0 || pollClient.Timeout > 30*time.Second {
		pollClient.Timeout = 30 * time.Second
	}
	resp, err := pollClient.Do(req)
	if err != nil { // 网络错误不是生成失败
		return nil, errors.New("video status request failed")
	}
	// HTTP 错误同样不是生成失败。关掉响应后返回错误，任务留待下次轮询和既有超时处理。
	if resp.StatusCode != http.StatusOK {
		service.CloseResponseBodyGracefully(resp)
		return nil, fmt.Errorf("video status request returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// tokenUsage 只保留结算需要的两个用量字段。
type tokenUsage struct {
	Total      int `json:"total_tokens"`
	Completion int `json:"completion_tokens"`
}

// seedanceMetadata 是查询响应里本渠道会读取的元数据。
type seedanceMetadata struct {
	Usage        tokenUsage `json:"usage"`
	OutputFormat string     `json:"output_format"`
	URL          string     `json:"url"`
}

// ParseTaskResult 把上游视频对象转成内部任务状态，不接受对不上的编号或未知状态。
func (*TaskAdaptor) ParseTaskResult(body []byte) (*relaycommon.TaskInfo, error) {
	var v struct {
		ID       string                `json:"id"`
		TaskID   string                `json:"task_id"`
		Status   string                `json:"status"`
		Progress int                   `json:"progress"`
		URL      string                `json:"url"`
		Seconds  string                `json:"seconds"`
		Size     string                `json:"size"`
		Quality  string                `json:"quality"`
		Metadata seedanceMetadata      `json:"metadata"`
		Error    *dto.OpenAIVideoError `json:"error"`
	}
	if err := common.Unmarshal(body, &v); err != nil {
		return nil, errors.New("invalid video status response")
	}
	id := responseTaskID(v.ID, v.TaskID)
	if id == "" || (v.Error != nil && v.Status != dto.VideoStatusFailed) { // 带 error 却不是失败状态，视为不一致
		return nil, errors.New("inconsistent video status response")
	}
	result := &relaycommon.TaskInfo{TaskID: id}
	// 未结束却报 100% 会让任务从“未完成”查询里消失，所以这里封顶 99。
	result.Progress = strconv.Itoa(max(0, min(v.Progress, 99))) + "%"
	switch v.Status {
	case dto.VideoStatusQueued:
		result.Status = model.TaskStatusQueued
	case dto.VideoStatusInProgress:
		result.Status = model.TaskStatusInProgress
	case dto.VideoStatusCompleted:
		result.Status, result.Progress = model.TaskStatusSuccess, "100%"
		result.Url = firstValue(v.Metadata.URL, v.URL)            // Seedance 地址在 metadata，H3 在顶层
		result.VideoSize, result.VideoQuality = v.Size, v.Quality // H3 用这两个判断是不是最终 1536P
		result.VideoSeconds = v.Seconds                           // 实际秒数，供回执补全
		result.OutputFormat = v.Metadata.OutputFormat             // 为空时落盘再按地址后缀判断
		result.TotalTokens = max(0, v.Metadata.Usage.Total)       // 负数用量不当成有效值
		result.CompletionTokens = max(0, v.Metadata.Usage.Completion)
	case dto.VideoStatusFailed:
		result.Status, result.Progress = model.TaskStatusFailure, "100%"
		result.Reason = publicError(body) // 失败原因沿用上游原文
	default:
		return nil, errors.New("unrecognized video status response")
	}
	return result, nil
}

// validateMediaURL 要求素材和成品地址是不带用户信息的 http(s)，并套用本站拉取限制。
func validateMediaURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return errors.New("invalid media URL")
	}
	s := system_setting.GetFetchSetting() // 端口、内网和域名过滤都用系统设置里的值
	return common.ValidateURLWithFetchSetting(raw, s.EnableSSRFProtection, s.AllowPrivateIp, s.DomainFilterMode,
		s.IpFilterMode, s.DomainList, s.IpList, s.AllowedPorts, s.ApplyIPFilterForDomain)
}

// videoFormat 优先认显式格式，没有时再看地址路径是不是 .mov，其余都当 mp4。
func videoFormat(format, rawURL string) string {
	if strings.EqualFold(strings.TrimSpace(format), "mov") {
		return "mov"
	}
	if format == "" { // 只有完全没给格式时才看后缀，避免把任意字符串都当成格式
		if u, err := url.Parse(rawURL); err == nil && strings.EqualFold(path.Ext(u.Path), ".mov") {
			return "mov"
		}
	}
	return "mp4"
}

// PreserveTaskDataOnPoll 让轮询保留受理回执，不用上游原文覆盖 task.Data。
func (*TaskAdaptor) PreserveTaskDataOnPoll() bool { return true }

// ProcessTaskResultBeforePersist 核对任务归属，成功后把成品下载到本站，落盘失败按次数重试。
func (*TaskAdaptor) ProcessTaskResultBeforePersist(ctx context.Context, task *model.Task, result *relaycommon.TaskInfo) error {
	if result.TaskID == "" || result.TaskID != task.PrivateData.UpstreamTaskID { // 不属于这条任务的结果不能落盘或退款
		return errors.New("unexpected video task id")
	}
	result.Reason = StripUpstreamBaseURL(result.Reason, task.PrivateData.NewAPIVideoBaseURL) // 只去掉渠道根地址
	if result.Status != model.TaskStatusSuccess {                                            // 排队、进行中和失败都不下载
		return nil
	}
	h3 := task.Action == constant.TaskActionMiniMaxH3Generate
	if h3 {
		result.TotalTokens, result.CompletionTokens = 0, 0 // H3 不按 token 结算，清掉上游带回来的用量
		if task.MiniMaxH3RequestedShortEdge() == service.MiniMaxH3UpscaleShortEdge &&
			(!strings.EqualFold(result.VideoSize, "1536P") || !strings.EqualFold(result.VideoQuality, "high")) {
			// 768P 源视频不是最终高清成品。这里不再超分，等生成端完成或任务超时。
			result.Status, result.Progress, result.Url = model.TaskStatusInProgress, "90%", ""
			return nil
		}
	}
	format := videoFormat(result.OutputFormat, result.Url)
	err := validateMediaURL(result.Url) // 成品地址同样过拉取限制
	if err == nil {
		result.Url, err = service.PersistPublicVideoResult(ctx, result.Url, task.PrivateData.PublicBaseURL, task.TaskID, "video."+format)
	}
	failures, limit := &task.PrivateData.SeedanceResultPersistFailures, 3 // Seedance 最多重试 3 次
	if h3 {
		failures, limit = &task.PrivateData.MiniMaxH3PersistFailures, 5 // H3 沿用原来的 5 次
	}
	if err != nil {
		*failures++
		logger.LogWarn(ctx, fmt.Sprintf("video persistence failed: task=%s attempt=%d/%d: %v", task.TaskID, *failures, limit, service.SanitizeURLError(err)))
		result.Url = "" // 失败时不保留上游地址
		if *failures >= limit {
			result.Status, result.Progress = model.TaskStatusFailure, "100%" // 到上限才算失败并走原有退款
			result.Reason = "failed to save video result"
		} else {
			result.Status, result.Progress = model.TaskStatusInProgress, "95%" // 没到上限就留在进行中，下次再下
		}
		return nil
	}
	*failures = 0                                     // 成功后清掉重试计数
	task.PrivateData.NewAPIVideoOutputFormat = format // 播放和下载按这个扩展名找本地文件
	if !h3 {
		task.PrivateData.NewAPIVideoTotalTokens = result.TotalTokens // 用量记在私有字段，查询时按需返回
		task.PrivateData.NewAPIVideoCompletionTokens = result.CompletionTokens
		if result.TotalTokens == 0 { // 上游没给用量时保留预扣，只记一条警告
			logger.LogWarn(ctx, fmt.Sprintf("Seedance task %s returned no usage; keeping pre-charge", task.TaskID))
		}
		if seconds, err := strconv.Atoi(result.VideoSeconds); err == nil && seconds > 0 { // 把实际秒数写回受理回执
			var video dto.OpenAIVideo
			if err := common.Unmarshal(task.Data, &video); err != nil {
				return err
			}
			video.Seconds = strconv.Itoa(seconds)
			task.SetData(video)
		}
	}
	return nil
}

// ConvertToOpenAIVideo 按本站当前状态重建公开响应，不输出映射名和上游地址。
func (*TaskAdaptor) ConvertToOpenAIVideo(task *model.Task) ([]byte, error) {
	var stored struct { // 受理回执里只取这两个展示字段
		Size    string `json:"size"`
		Seconds string `json:"seconds"`
	}
	if len(task.Data) > 0 {
		if err := common.Unmarshal(task.Data, &stored); err != nil {
			return nil, err
		}
	}
	if task.Action == constant.TaskActionMiniMaxH3Generate {
		// 派发失败时没有尺寸。留空让公共的 H3 归一化按请求分辨率补，而不是写入空字符串。
		var fields map[string]any
		if stored.Size != "" {
			fields = map[string]any{"size": stored.Size}
		}
		return common.Marshal(service.NormalizeMiniMaxH3VideoResponse(task, fields))
	}
	video := dto.NewOpenAIVideo()
	video.ID, video.TaskID = task.TaskID, task.TaskID // 对外编号始终是本站任务号
	video.Model, video.Status = task.Properties.OriginModelName, task.Status.ToVideoStatus()
	video.SetProgressStr(task.Progress)
	video.CreatedAt, video.CompletedAt = task.CreatedAt, task.FinishTime
	video.Seconds = stored.Seconds
	video.SetMetadata("prompt", task.Properties.Input)   // 提示词来自提交时保存的原文
	video.SetMetadata("url", task.PrivateData.ResultURL) // 只放本站成品地址
	if task.Status == model.TaskStatusFailure {
		video.Error = &dto.OpenAIVideoError{Code: "video_generation_failed", Message: task.FailReason}
	}
	return common.Marshal(video)
}

// WithSeedanceUsage 只在任务归属已核对、且调用方显式要用量时补字段，不合并厂商的任意元数据。
func WithSeedanceUsage(task *model.Task, data []byte) ([]byte, error) {
	if task.Status != model.TaskStatusSuccess || task.Action != constant.TaskActionGenerate { // 未成功或不是 Seedance 时原样返回
		return data, nil
	}
	var metadata seedanceMetadata
	switch task.Platform {
	case constant.TaskPlatformNewAPIVideo: // 转发任务的用量存在私有字段里
		metadata.Usage.Total = task.PrivateData.NewAPIVideoTotalTokens
		metadata.Usage.Completion = task.PrivateData.NewAPIVideoCompletionTokens
		metadata.OutputFormat = task.PrivateData.NewAPIVideoOutputFormat
	case constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeDoubaoVideo)), constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeVolcEngine)):
		if !service.IsSeedanceModelName(task.Properties.OriginModelName) && !service.IsSeedanceModelName(task.Properties.UpstreamModelName) {
			return data, nil // 这两个平台上的非 Seedance 任务不补用量
		}
		if err := common.Unmarshal(task.Data, &metadata); err != nil { // 原生渠道的用量就在已保存的响应里
			return nil, err
		}
	default:
		return data, nil
	}
	var video dto.OpenAIVideo
	if err := common.Unmarshal(data, &video); err != nil {
		return nil, err
	}
	if metadata.Usage.Total > 0 || metadata.Usage.Completion > 0 { // 两个都是 0 时不编造用量
		video.SetMetadata("usage", metadata.Usage)
	}
	video.SetMetadata("output_format", videoFormat(metadata.OutputFormat, task.PrivateData.ResultURL))
	return common.Marshal(video)
}
