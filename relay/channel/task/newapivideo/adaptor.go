// Package newapivideo 把另一个同源站点的公开视频 API 当作普通上游。
package newapivideo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/autodl"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// TaskAdaptor 是类型 60 的异步视频适配器，计费逻辑复用公共基类。
type TaskAdaptor struct {
	taskcommon.BaseBilling        // 公共计费实现，本适配器不另写公式
	contentType            string // 本次出站请求的 Content-Type，multipart 时由构建过程填入
}

// Init 把渠道的代理等设置交给公共基类。
func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.SetChannelSettings(info.ChannelSetting) // 后续出站客户端按这个设置走代理
}

// GetModelList 返回这条渠道可选的模型：豆包视频列表加上两个 H3 模型。
func (*TaskAdaptor) GetModelList() []string {
	models := append([]string(nil), doubao.ModelList...)                          // 复制一份，避免改到豆包适配器自己的列表
	return append(models, constant.ModelMiniMaxH3, constant.ModelMiniMaxH3Ref2va) // 同一条渠道可以混配两个模型族
}

// GetChannelName 返回渠道类型的显示名。
func (*TaskAdaptor) GetChannelName() string {
	return constant.GetChannelTypeName(constant.ChannelTypeNewAPIVideo) // 与常量表里的名称保持一致
}

// ValidateBaseURL 只接受不带路径和参数的 http(s) 站点根地址。
func ValidateBaseURL(value string) error {
	u, err := url.Parse(strings.TrimSpace(value)) // 去掉首尾空白后再解析
	// 拒绝无法解析、非 http(s)、没有主机、带用户信息、带路径或带查询/片段的地址。
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.ContainsAny(value, "?#") {
		return errors.New("视频模型必须填写 HTTP(S) 站点根地址，不能包含 /v1、其他路径或参数")
	}
	return nil // 根地址合法
}

// videosURL 在校验过的根地址后拼出公开视频提交地址。
func videosURL(baseURL string) (string, error) {
	if err := ValidateBaseURL(baseURL); err != nil { // 出站前再次确认，避免渠道被改成带路径的地址
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSpace(baseURL), "/") + "/v1/videos", nil // 固定打公开的 /v1/videos
}

// BuildRequestURL 用渠道上保存的站点根地址生成提交地址。
func (*TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return videosURL(info.ChannelBaseUrl)
}

// setHeaders 写入渠道 Key 和内容类型，Key 里不能夹着换行。
func setHeaders(req *http.Request, key, contentType string) error {
	if strings.TrimSpace(key) == "" || strings.ContainsAny(key, "\r\n") { // 空 Key 或带换行的 Key 都不能发出去
		return errors.New("missing or invalid video channel key")
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(key)) // 只用渠道 Key，不带调用方的登录态
	req.Header.Set("Accept", "application/json")                      // 上游回执按 JSON 读取
	if contentType != "" {                                            // 查询请求没有请求体，不必强行设置
		req.Header.Set("Content-Type", contentType)
	}
	return nil
}

// BuildRequestHeader 把本次构建好的内容类型和渠道 Key 写到出站请求上。
func (a *TaskAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	return setHeaders(req, info.ApiKey, a.contentType)
}

// invalidRequest 把本地校验失败包成 400，不触发换渠道重试。
func invalidRequest(err error) *dto.TaskError {
	return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
}

// ValidateRequestAndSetAction 按映射后的模型族分流，并拒绝跨族映射和 remix。
func (*TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if info.Action == constant.TaskActionRemix || info.OriginTaskID != "" { // 这条渠道不支持基于旧视频再生成
		return invalidRequest(errors.New("video remix is not supported"))
	}
	if err := ValidateBaseURL(info.ChannelBaseUrl); err != nil { // 根地址不合法时直接拒绝，不回退到其他厂商
		return invalidRequest(err)
	}
	if taskErr := relaycommon.ValidateBasicTaskRequest(c, info, constant.TaskActionGenerate); taskErr != nil {
		return taskErr // 公共校验已经给出错误，原样返回
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil || strings.TrimSpace(req.Model) == "" { // 公开请求必须带模型名
		return invalidRequest(errors.New("model field is required"))
	}
	// 与 ModelMappedHelper 使用同一个基准模型名，包含服务商别名。
	origin := info.OriginModelName
	if origin == "" { // 还没解析过时，用请求里的模型名补上
		origin = req.Model
		info.OriginModelName = origin
	}
	mapped, _, err := model.ResolveMappedModelName(c.GetString("model_mapping"), origin) // 映射只决定上游模型名
	if err != nil {
		return invalidRequest(err)
	}
	switch {
	case constant.IsMiniMaxH3Model(mapped) && !service.IsSeedanceModelName(origin): // 映射到 H3，且公开名本身不是 Seedance
		return validateH3(c, info, req)
	case service.IsSeedanceModelName(mapped) && !constant.IsMiniMaxH3Model(origin): // 映射到 Seedance，且公开名本身不是 H3
		if err := validateSeedance(c, req, service.SeedanceCapabilitiesForModel(mapped)); err != nil {
			return invalidRequest(err) // 超出该版本能力就拒绝
		}
		return nil
	default: // 两个族互相映射，或两边都认不出来
		return invalidRequest(errors.New("only Seedance and MiniMax-H3 are supported; cannot map between video families"))
	}
}

// validateSeedance 只检查时长和参考素材数量，具体厂商参数原样转发。
func validateSeedance(c *gin.Context, req relaycommon.TaskSubmitReq, caps service.SeedanceCapabilities) error {
	duration := req.Duration // JSON 里的 duration 优先
	if duration == 0 {       // 没填时再看 OpenAI 风格的 seconds
		duration, _ = strconv.Atoi(strings.TrimSpace(req.Seconds))
	}
	// 0 表示没指定，-1 表示自动时长；其他值必须落在该版本的范围内。
	if duration != 0 && duration != -1 && (duration < caps.MinDuration || duration > caps.MaxDuration) {
		return fmt.Errorf("duration must be -1 or between %d and %d seconds", caps.MinDuration, caps.MaxDuration)
	}
	images, videos, audios := len(req.Images), 0, 0 // JSON 的 images 数组先按图片计数
	if form := c.Request.MultipartForm; form != nil {
		images = len(form.File["reference_images"]) // multipart 以实际上传的文件数为准
		videos = len(form.File["reference_videos"])
		audios = len(form.File["reference_audios"])
	} else if content, ok := req.Metadata["content"].([]any); ok { // Ark 风格的 content 数组按 type 分类
		images = 0
		for _, raw := range content {
			item, _ := raw.(map[string]any)
			switch item["type"] {
			case "image_url":
				images++
			case "video_url":
				videos++
			case "audio_url":
				audios++
			}
		}
	}
	if images > caps.MaxImages || videos > caps.MaxVideos || audios > caps.MaxAudios { // 超过该版本上限
		return errors.New("reference media exceeds the model capability limits")
	}
	if !caps.AllowAudioOnly && audios > 0 && images == 0 && videos == 0 { // 有的版本不允许只有音频
		return errors.New("audio-only requests are not supported by this model")
	}
	return nil
}

// EstimateBilling 按是否带参考视频给出 Seedance 的视频输入倍率，H3 不走这里。
func (*TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	if info.Action != constant.TaskActionGenerate { // 只有直接提交的 Seedance 需要这个倍率
		return nil
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil // 读不到请求就不额外加倍率
	}
	resolution, _ := req.Metadata["resolution"].(string) // JSON 的分辨率放在 metadata 里
	hasVideo := false
	if form := c.Request.MultipartForm; form != nil {
		resolution = c.Request.PostForm.Get("resolution") // multipart 的分辨率是普通表单字段
		hasVideo = len(form.File["reference_videos"]) > 0 // 有参考视频才使用视频输入倍率
	} else if content, ok := req.Metadata["content"].([]any); ok {
		for _, raw := range content {
			if item, ok := raw.(map[string]any); ok && (item["type"] == "video_url" || item["video_url"] != nil) {
				hasVideo = true // content 里出现视频即视为带参考视频
				break
			}
		}
	}
	ratio, ok := doubao.GetVideoInputRatio(info.OriginModelName, resolution, hasVideo) // 先按公开模型名查
	if !ok {
		ratio, ok = doubao.GetVideoInputRatio(info.UpstreamModelName, resolution, hasVideo) // 查不到再用映射后的上游名
	}
	if !ok || ratio == 1 { // 没有额外倍率时不返回，沿用默认定价
		return nil
	}
	return map[string]float64{"video_input": ratio}
}

// EstimatePerSecondBilling 把 H3 的按秒估算交给既有实现，时长和分辨率规则不变。
func (*TaskAdaptor) EstimatePerSecondBilling(c *gin.Context, info *relaycommon.RelayInfo) (string, float64, int, error) {
	if info.Action != constant.TaskActionMiniMaxH3Generate { // Seedance 不按秒计费
		return "", 0, 0, errors.New("per-second pricing is only supported for MiniMax-H3")
	}
	return (&autodl.TaskAdaptor{}).EstimatePerSecondBilling(c, info) // 复用原有 H3 定价，不另写公式
}

// BuildRequestBody 按模型构造出站体：H3 先存待派发请求，Seedance 直接转发。
func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	if info.Action == constant.TaskActionMiniMaxH3Generate { // H3 先入队，这里只生成待派发的字段
		return buildPendingRequest(c, info)
	}
	if form := c.Request.MultipartForm; form != nil { // Seedance 的 multipart 只保留允许的文件字段
		body, contentType, err := seedanceMultipart(form, info.UpstreamModelName)
		a.contentType = contentType // 带上 multipart 边界，供请求头使用
		return body, err
	}
	// 只替换路由字段，显式的 false、0 和大整数种子都原样保留。
	var fields map[string]json.RawMessage
	if err := common.UnmarshalBodyReusable(c, &fields); err != nil { // 用 RawMessage 避免数字被改写
		return nil, err
	}
	for name := range fields {
		if strings.EqualFold(name, "group") || strings.EqualFold(name, "model") { // 分组和模型名由本站决定，不透传
			delete(fields, name)
		}
	}
	name, err := common.Marshal(info.UpstreamModelName) // 换成映射后的上游模型名
	if err != nil {
		return nil, err
	}
	fields["model"] = name
	data, err := common.Marshal(fields) // 其余字段保持客户端原文
	a.contentType = "application/json"
	return bytes.NewReader(data), err
}

// seedanceMultipart 重建 multipart：表单值原样复制，文件只接受三类参考素材。
func seedanceMultipart(form *multipart.Form, modelName string) (io.Reader, string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("model", modelName); err != nil { // 模型名用映射后的上游名
		return nil, "", err
	}
	for name, values := range form.Value {
		if strings.EqualFold(name, "group") || strings.EqualFold(name, "model") { // 不把本站分组和原模型名带出去
			continue
		}
		for _, value := range values { // 同一字段的多个值按原顺序写入
			if err := w.WriteField(name, value); err != nil {
				return nil, "", err
			}
		}
	}
	// 每个字段内部保持原顺序，提示词按位置引用图片和视频。
	for name, files := range form.File {
		switch name {
		case "reference_images", "reference_videos", "reference_audios": // 只转发这三类
		default:
			return nil, "", errors.New("unsupported Seedance file field")
		}
		for _, file := range files {
			src, err := file.Open() // 打开上传文件，不把它整段放进内存结构
			if err != nil {
				return nil, "", err
			}
			err = writeMediaPart(w, name, file.Filename, file.Header.Get("Content-Type"), src)
			src.Close() // 写完立即关闭，即使写入失败也不泄漏句柄
			if err != nil {
				return nil, "", err
			}
		}
	}
	return &body, w.FormDataContentType(), w.Close() // Close 才会把结束边界写进 body
}

// writeMediaPart 按原文件名和媒体类型写一个文件分片。
func writeMediaPart(w *multipart.Writer, field, filename, contentType string, src io.Reader) error {
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": field, "filename": filename}))
	mediaType, _, err := mime.ParseMediaType(contentType) // 只保留类型本身，去掉参数
	if err != nil {                                       // 上游没给或给了非法类型时用通用二进制
		mediaType = "application/octet-stream"
	}
	header.Set("Content-Type", mediaType)
	part, err := w.CreatePart(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(part, src) // 按流复制，避免再读一遍整文件
	return err
}

// DoRequest 走任务渠道共用的出站发送。
func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, body io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, body)
}

// DoResponse 把上游回执换成只含本站任务号的受理响应，上游任务号单独返回。
func (*TaskAdaptor) DoResponse(_ *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (string, []byte, *dto.TaskError) {
	upstreamID, err := readSubmission(resp, info.ChannelBaseUrl) // 校验状态并取出上游公开任务号
	if err != nil {
		return "", nil, service.TaskErrorWrapperLocal(err, "invalid_video_response", http.StatusBadGateway)
	}
	video := dto.NewOpenAIVideo()
	video.ID, video.TaskID = info.PublicTaskID, info.PublicTaskID // 对外只暴露本站任务号
	video.Model = info.OriginModelName                            // 展示调用方使用的模型名，不是映射名
	video.CreatedAt = time.Now().Unix()
	data, err := common.Marshal(video)
	if err != nil {
		return "", nil, service.TaskErrorWrapperLocal(err, "marshal_video_response_failed", http.StatusInternalServerError)
	}
	// RelayTask 只有在本站任务写入成功后才会把这个响应交给调用方。
	return upstreamID, data, nil
}
