package newapivideo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// validateH3 归一化任务类型并写入入队所需的上下文，不在本站检查超分服务。
func validateH3(c *gin.Context, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) *dto.TaskError {
	switch strings.ToLower(strings.TrimSpace(req.Task)) { // 接受常见别名，统一成三个正式值
	case "t2va", "t2v", "text2video", "text-to-video":
		req.Task = "t2va"
	case "fl2va", "fl2v", "firsttail", "first_tail", "first-tail":
		req.Task = "fl2va"
	case "ref2va", "ref2v", "reference", "reference_video":
		req.Task = "ref2va"
	default: // 缺 task 或值不在范围内
		return invalidRequest(errors.New("task must be one of t2va, fl2va, ref2va"))
	}
	if len(req.Target) != 0 && string(req.Target) != "null" { // target 是厂商内部字段，公开接口只用 short_edge
		return invalidRequest(errors.New("target is not supported; use short_edge"))
	}
	edge, err := service.MiniMaxH3RequestedShortEdge(req.ShortEdge) // 只允许 768 和 1536
	if err != nil {
		return invalidRequest(err)
	}
	req.Seed = strings.TrimSpace(req.Seed)
	if req.Seed != "" { // 种子必须是整数，空值留给后面按用户或令牌补
		if _, err := strconv.ParseInt(req.Seed, 10, 64); err != nil {
			return invalidRequest(errors.New("seed must be an integer"))
		}
	}
	// 超分由最终生成的站点执行，转发站不需要本地超分服务。
	c.Set("task_request", req)                         // 归一化后的请求供后续读取
	c.Set("minimax_h3_task_type", req.Task)            // 入队时写入任务私有数据
	c.Set("minimax_h3_output_short_edge", edge)        // 计费和完成判定都看这个值
	info.Action = constant.TaskActionMiniMaxH3Generate // 改走 H3 队列，而不是直接提交
	return nil
}

// buildPendingRequest 只保存公开表单字段。素材本身由已有的帧和参考视频编号跨重启携带。
func buildPendingRequest(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, err
	}
	fields := map[string]string{ // 派发时原样作为表单字段发给上游
		"model": info.UpstreamModelName, "prompt": req.Prompt, "task": req.Task,
		"short_edge": strconv.Itoa(c.GetInt("minimax_h3_output_short_edge")),
	}
	if req.Size != "" { // 尺寸是可选项，空值不写入
		fields["size"] = req.Size
	}
	if req.AspectRatio != "" {
		fields["aspect_ratio"] = req.AspectRatio
	}
	if req.Seed != "" {
		fields["seed"] = req.Seed
	} else if req.Task == "ref2va" {
		// 转发前就定好种子：下一站的渠道令牌被很多调用方共用，不能到那边再按令牌取。
		var seed int64
		if info.IsPlayground { // 操练场按登录用户取稳定种子
			seed, err = model.GetOrCreateUserMiniMaxH3Seed(info.UserId)
		} else { // 外部 API 按令牌取稳定种子
			seed, err = model.GetOrCreateTokenMiniMaxH3Seed(info.TokenId)
		}
		if err != nil {
			return nil, errors.New("could not resolve MiniMax-H3 seed")
		}
		fields["seed"] = strconv.FormatInt(seed, 10)
	}
	if req.Task != "t2va" { // 文生视频没有素材；另外两种要把文件先存到本站
		if err := saveInputs(c, info.UserId, req, fields); err != nil {
			return nil, err
		}
	}
	data, err := common.Marshal(fields) // 待派发请求只含这些短字段，不含文件内容
	return bytes.NewReader(data), err
}

// saveInputs 从 multipart 或 JSON 里取出素材，按顺序存到当前用户目录并记下编号。
func saveInputs(c *gin.Context, userID int, req relaycommon.TaskSubmitReq, fields map[string]string) error {
	var inputs struct { // 只取素材和起始时间，其他字段已经在 req 里
		First    string      `json:"first_frame"`
		Last     string      `json:"last_frame"`
		Video    string      `json:"reference_video"`
		RefVideo string      `json:"ref_video"`
		RefAudio string      `json:"ref_audio_0"`
		Start    json.Number `json:"start_time_seconds"` // 用 Number 保留调用方写出的精度
	}
	var files map[string][]*multipart.FileHeader
	if form := c.Request.MultipartForm; form != nil {
		// 公共校验已经解析过表单，这里不再复制或暂存大视频，只读标量字段。
		files = form.File
		values := c.Request.PostForm
		inputs.First, inputs.Last = values.Get("first_frame"), values.Get("last_frame")
		inputs.Video, inputs.RefVideo = values.Get("reference_video"), values.Get("ref_video")
		inputs.RefAudio = values.Get("ref_audio_0")
		if start := strings.TrimSpace(values.Get("start_time_seconds")); start != "" {
			if err := common.UnmarshalJsonStr(start, &inputs.Start); err != nil { // 必须是 JSON 数字
				return errors.New("invalid start_time_seconds")
			}
		}
	} else if err := common.UnmarshalBodyReusable(c, &inputs); err != nil { // JSON 体里的素材字段
		return errors.New("invalid MiniMax-H3 media or start_time_seconds")
	}
	video := req.Task == "ref2va" // true 时只收一个参考视频，否则收首尾两帧
	names := []string{"first_frame", "last_frame"}
	values := []string{inputs.First, inputs.Last}
	contextKey := service.MiniMaxH3FrameIDsContextKey
	if video {
		names = []string{"reference_video"}
		values = []string{firstValue(req.InputReference, inputs.Video, inputs.RefVideo, inputs.RefAudio)} // 几个别名取第一个非空值
		contextKey = service.MiniMaxH3ReferenceVideoIDsContextKey
		if inputs.Start != "" { // 只有参考视频任务才传递起始秒数
			fields["start_time_seconds"] = inputs.Start.String()
		}
	}
	if len(files["images"]) > len(names) { // images 按位置对应，多出来的没有落点
		return errors.New("too many MiniMax-H3 reference files")
	}
	for i, name := range names {
		parts := files[name] // 正式字段名上的文件
		if video {           // 参考视频还接受这几个历史字段名
			for _, alias := range []string{"input_reference", "ref_video", "ref_audio_0"} {
				parts = append(parts, files[alias]...)
			}
		}
		if len(files["images"]) > i { // OpenAI 风格的 images 按顺序补到对应位置
			parts = append(parts, files["images"][i])
		}
		value := values[i]
		if value == "" { // 表单没给时再看 metadata 里的同名字段
			value, _ = req.Metadata[name].(string)
		}
		if value == "" && len(req.Images) > i { // 最后看 images 数组里的 URL 或 base64
			value = req.Images[i]
		}
		id, err := saveInput(c.Request.Context(), userID, video, parts, strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err) // 带上字段名，便于定位是哪一张
		}
		// 每存一个就立刻登记，这样中途失败时 RelayTask 也能清掉已写入的文件。
		c.Set(contextKey, append(c.GetStringSlice(contextKey), id))
	}
	return nil
}

// firstValue 返回第一个非空白字符串。
func firstValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// saveInput 要求文件和文本值二选一，存入用户目录后核对扩展名是否与任务类型一致。
func saveInput(ctx context.Context, userID int, video bool, parts []*multipart.FileHeader, value string) (string, error) {
	if len(parts) > 1 || (len(parts) == 1) == (value != "") { // 多个文件，或文件和文本同时给、同时不给
		return "", errors.New("provide exactly one file or media value")
	}
	if len(parts) == 1 { // 上传文件交给既有的帧或参考视频保存
		if video {
			return service.SaveMiniMaxH3ReferenceVideo(userID, parts[0])
		}
		return service.SaveMiniMaxH3Frame(userID, parts[0])
	}
	var id string
	var err error
	if strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "http://") { // 远程地址先过 SSRF 校验再下载
		if err := validateMediaURL(value); err != nil {
			return "", errors.New("reference URL not allowed")
		}
		kind := "image/jpeg" // 帧默认按图片保存
		if video {
			kind = "video/mp4"
		}
		id, err = service.SaveMiniMaxH3MediaURL(ctx, userID, value, "reference", kind)
	} else { // 其余按 base64 或 data URL 解码
		if strings.HasPrefix(value, "data:") {
			header, payload, ok := strings.Cut(value, ",")
			if !ok || !strings.HasSuffix(header, ";base64") { // 只接受 base64 的 data URL
				return "", errors.New("invalid media data URL")
			}
			value = payload
		}
		data, decodeErr := base64.StdEncoding.DecodeString(value)
		if decodeErr != nil {
			return "", errors.New("invalid base64 media")
		}
		id, err = service.SaveMiniMaxH3MediaBytes(userID, data, "reference", "")
	}
	if err != nil { // 不把底层路径或地址回给调用方
		return "", errors.New("could not store MiniMax-H3 reference media")
	}
	if strings.HasSuffix(id, ".mp4") != video { // 帧任务存成了视频，或视频任务存成了图片
		if video {
			_ = service.DeleteMiniMaxH3Frame(userID, id) // 类型不对的帧文件立刻删掉
		} else {
			_ = service.DeleteMiniMaxH3ReferenceVideo(userID, id)
		}
		return "", errors.New("incorrect reference media type")
	}
	return id, nil
}

// SubmitQueuedTask 在本站有并发名额时，用入库时绑定的地址和 Key 重新上传并提交。
func SubmitQueuedTask(ctx context.Context, task *model.Task, ch *model.Channel) (*service.MiniMaxH3SubmitResult, error) {
	// 渠道类型、渠道编号或任务平台在排队期间变了，就不再派发。
	if ch.Type != constant.ChannelTypeNewAPIVideo || task.ChannelId != ch.Id || task.Platform != constant.TaskPlatformNewAPIVideo {
		return nil, errors.New("video task channel changed before dispatch")
	}
	endpoint, err := videosURL(task.PrivateData.NewAPIVideoBaseURL) // 用提交时钉住的根地址，不读渠道当前地址
	if err != nil {
		return nil, err
	}
	var fields map[string]string
	// 待派发请求必须能解析，且模型名非空、任务类型与入库时一致。
	if common.Unmarshal(task.PrivateData.PendingRequest, &fields) != nil || fields["model"] == "" || fields["task"] != task.PrivateData.MiniMaxH3TaskType {
		return nil, errors.New("invalid pending video request")
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, value := range fields { // 先写保存下来的标量字段
		if err := w.WriteField(name, value); err != nil {
			return nil, err
		}
	}
	switch fields["task"] {
	case "fl2va": // 首尾帧必须正好两张，按保存顺序上传
		if len(task.PrivateData.MiniMaxH3FrameIDs) != 2 {
			return nil, errors.New("queued first or last frame missing")
		}
		for i, name := range []string{"first_frame", "last_frame"} {
			if err := writeSavedMedia(w, task.UserId, task.PrivateData.MiniMaxH3FrameIDs[i], name); err != nil {
				return nil, errors.New("cannot read queued MiniMax-H3 frame")
			}
		}
	case "ref2va": // 参考视频必须正好一个
		ids := task.PrivateData.MiniMaxH3ReferenceVideoIDs
		if len(ids) != 1 || writeSavedMedia(w, task.UserId, ids[0], "reference_video") != nil {
			return nil, errors.New("cannot read queued MiniMax-H3 video")
		}
	case "t2va": // 文生视频没有文件
	default:
		return nil, errors.New("invalid queued MiniMax-H3 task type")
	}
	if err := w.Close(); err != nil { // 补上 multipart 结束边界
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return nil, errors.New("invalid video endpoint")
	}
	if err := setHeaders(req, task.PrivateData.Key, w.FormDataContentType()); err != nil { // 用提交时钉住的 Key
		return nil, err
	}
	settings := ch.GetSetting()
	client, err := service.GetHttpClientWithProxySettings(settings.Proxy, settings) // 代理仍取渠道当前设置
	if err != nil {
		return nil, errors.New("cannot initialize video channel client")
	}
	resp, err := client.Do(req)
	if err != nil { // 网络失败留给队列按原规则重试或退款，这里不重发
		return nil, errors.New("video submission failed")
	}
	id, err := readSubmission(resp, task.PrivateData.NewAPIVideoBaseURL) // 只有拿到合法上游任务号才算派发成功
	if err != nil {
		return nil, err
	}
	return &service.MiniMaxH3SubmitResult{UpstreamTaskID: id, TaskData: task.Data}, nil // 受理回执保持本站原文
}

// writeSavedMedia 先按用户核对素材编号，再从该用户目录读出文件并写入分片。
func writeSavedMedia(w *multipart.Writer, userID int, id, field string) error {
	var err error
	if field == "reference_video" { // 编号必须属于这个用户的参考视频
		_, err = service.ResolveMiniMaxH3ReferenceVideoURI(userID, id)
	} else { // 帧同理
		_, err = service.ResolveMiniMaxH3FrameURI(userID, id)
	}
	if err != nil {
		return err
	}
	root := filepath.Join(strings.TrimSpace(constant.MiniMaxH3FrameUploadDir), strconv.Itoa(userID)) // 只打开该用户的目录
	file, err := os.OpenInRoot(root, id)                                                             // 编号里的路径分隔符打不开上级目录
	if err != nil {
		return err
	}
	defer file.Close()
	ext := filepath.Ext(id)                                                     // 扩展名决定上游看到的文件名和类型
	return writeMediaPart(w, field, field+ext, mime.TypeByExtension(ext), file) // 内容从磁盘流式写出
}
