package controller

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// 问卷附件上传限制：问题截图仅图片 5MB、合作申请文档资料 10MB
const (
	questionnaireImageMaxSize = 5 << 20
	questionnaireFileMaxSize  = 10 << 20
)

// 两个上传接口各自的请求体大小上限（文件上限 + multipart 边界开销余量）。
// 供路由层在 multipart 解析前直接拒绝超大 body——gin 的 FormFile 会先读完整个请求体
// （超 32MB 溢写临时文件）才轮到控制器的大小检查，提前截断可避免白白消耗带宽/磁盘。
const (
	QuestionnaireScreenshotBodyLimit = questionnaireImageMaxSize + 1<<20
	QuestionnaireAttachmentBodyLimit = questionnaireFileMaxSize + 1<<20
)

// questionnaireUploadSpec 单一扩展名的校验规则：大小上限 + 首块魔数嗅探。
// 白名单不含 SVG/HTML：匿名可传的此类文件经 /static 同源直出构成存储型 XSS 通道。
type questionnaireUploadSpec struct {
	maxSize int64
	sniff   func(head []byte) bool
}

// sniffMime 用 http.DetectContentType 精确匹配（图片类）
func sniffMime(mimeType string) func([]byte) bool {
	return func(head []byte) bool {
		return http.DetectContentType(head) == mimeType
	}
}

// sniffPrefix 二进制签名前缀匹配
func sniffPrefix(prefix string) func([]byte) bool {
	return func(head []byte) bool {
		return bytes.HasPrefix(head, []byte(prefix))
	}
}

var (
	// questionnaireSniffOLE OLE2 复合文档签名（老版 Office：doc/xls/ppt）
	questionnaireSniffOLE = sniffPrefix("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")
	// questionnaireSniffZIP ZIP 容器签名（docx/xlsx/pptx/zip）
	questionnaireSniffZIP = sniffPrefix("PK\x03\x04")
	// questionnaireSniffText 文本类（txt/md/csv/json）：首块不含 NUL 字节视为文本
	questionnaireSniffText = func(head []byte) bool {
		return bytes.IndexByte(head, 0) < 0
	}
)

// 扩展名白名单。multipart 头 Content-Type 可伪造，一律以文件名扩展名路由，
// 再嗅探首块内容确保与声明的格式相符，防止任意文件伪装落盘。
//
// questionnaireScreenshotSpecs 问题截图（/userQuestion）专用：仅图片，单张 5MB
var questionnaireScreenshotSpecs = map[string]questionnaireUploadSpec{
	".jpg":  {questionnaireImageMaxSize, sniffMime("image/jpeg")},
	".jpeg": {questionnaireImageMaxSize, sniffMime("image/jpeg")},
	".png":  {questionnaireImageMaxSize, sniffMime("image/png")},
	".gif":  {questionnaireImageMaxSize, sniffMime("image/gif")},
	".webp": {questionnaireImageMaxSize, sniffMime("image/webp")},
}

// questionnaireAttachmentSpecs 合作申请资料专用：文档宽白名单（含图片，统一 10MB）
var questionnaireAttachmentSpecs = map[string]questionnaireUploadSpec{
	".jpg":  {questionnaireFileMaxSize, sniffMime("image/jpeg")},
	".jpeg": {questionnaireFileMaxSize, sniffMime("image/jpeg")},
	".png":  {questionnaireFileMaxSize, sniffMime("image/png")},
	".gif":  {questionnaireFileMaxSize, sniffMime("image/gif")},
	".webp": {questionnaireFileMaxSize, sniffMime("image/webp")},
	".pdf":  {questionnaireFileMaxSize, sniffPrefix("%PDF-")},
	".doc":  {questionnaireFileMaxSize, questionnaireSniffOLE},
	".xls":  {questionnaireFileMaxSize, questionnaireSniffOLE},
	".ppt":  {questionnaireFileMaxSize, questionnaireSniffOLE},
	".docx": {questionnaireFileMaxSize, questionnaireSniffZIP},
	".xlsx": {questionnaireFileMaxSize, questionnaireSniffZIP},
	".pptx": {questionnaireFileMaxSize, questionnaireSniffZIP},
	".zip":  {questionnaireFileMaxSize, questionnaireSniffZIP},
	".txt":  {questionnaireFileMaxSize, questionnaireSniffText},
	".md":   {questionnaireFileMaxSize, questionnaireSniffText},
	".csv":  {questionnaireFileMaxSize, questionnaireSniffText},
	".json": {questionnaireFileMaxSize, questionnaireSniffText},
}

// questionnaireUploadRoute 描述一次上传接口的表单字段与提示文案。
type questionnaireUploadRoute struct {
	field          string                             // multipart 表单字段名：image / file
	missingMsg     string                             // 没有上传文件时的提示
	unsupportedMsg string                             // 扩展名不在白名单时的提示
	sniffFailMsg   string                             // 文件内容与扩展名不符时的提示
	sizeLabel      string                             // 大小超限提示里的类型名（图片/文件）
	specs          map[string]questionnaireUploadSpec // 该接口使用的扩展名白名单
}

var (
	// 问题截图接口：只认 image 字段，只收图片。
	questionnaireScreenshotRoute = questionnaireUploadRoute{
		field:          "image",
		missingMsg:     "请选择图片",
		unsupportedMsg: "问题截图仅支持 JPG/PNG/GIF/WebP 图片",
		sniffFailMsg:   "图片内容与格式不符",
		sizeLabel:      "图片",
		specs:          questionnaireScreenshotSpecs,
	}
	// 合作申请资料接口：只认 file 字段，文档宽白名单。
	questionnaireAttachmentRoute = questionnaireUploadRoute{
		field:          "file",
		missingMsg:     "请选择文件",
		unsupportedMsg: "不支持的文件类型",
		sniffFailMsg:   "文件内容与格式不符",
		sizeLabel:      "文件",
		specs:          questionnaireAttachmentSpecs,
	}
)

// UploadQuestionnaireScreenshot 上传问题截图（/userQuestion）
// 接口：POST /api/user/questionnaire/screenshot（公开，登录可选）
// 表单字段：image；仅接受图片，单张不超过 5MB
// 存储路径：static/questionnaire/{provider_id}/{user_id}/{sha256}{ext}
// 站点归属与问卷提交一致（域名优先，主站未登录归 0）；匿名用户 user_id=0；
// 文件名用内容哈希：天然去重、无命名冲突。URL 由前端写入 survey_data.screenshots。
func UploadQuestionnaireScreenshot(c *gin.Context) {
	uploadQuestionnaireFile(c, questionnaireScreenshotRoute)
}

// UploadQuestionnaireAttachment 上传合作申请资料
// 接口：POST /api/user/questionnaire/attachment（公开，登录可选）
// 表单字段：file；文档宽白名单（含图片），单个不超过 10MB
// 存储路径与归属逻辑同上；URL 由前端写入 survey_data.files。
func UploadQuestionnaireAttachment(c *gin.Context) {
	uploadQuestionnaireFile(c, questionnaireAttachmentRoute)
}

// uploadQuestionnaireFile 两个上传接口的公共实现：字段名、白名单与提示文案由路由配置决定，
// 保证 /userQuestion 截图接口在服务端也只收图片，不复用合作申请的文档白名单。
func uploadQuestionnaireFile(c *gin.Context, route questionnaireUploadRoute) {
	// 未登录用户 userId 为 0，仍然允许匿名上传。
	userId := c.GetInt("id")

	// 按路由配置读取对应字段；字段名不匹配时返回该接口的缺文件提示。
	file, err := c.FormFile(route.field)
	if err != nil {
		common.ApiErrorMsg(c, route.missingMsg)
		return
	}
	// 只按扩展名路由白名单，multipart 头里的 Content-Type 不作为信任依据。
	spec, ok := route.specs[strings.ToLower(filepath.Ext(file.Filename))]
	if !ok {
		common.ApiErrorMsg(c, route.unsupportedMsg)
		return
	}
	// 先做文件大小上限检查，避免读入超大文件。
	if file.Size > spec.maxSize {
		common.ApiErrorMsg(c, fmt.Sprintf("%s大小不能超过 %dMB", route.sizeLabel, spec.maxSize>>20))
		return
	}

	// 站点归属：与 SubmitUserQuestionnaire 同一解析逻辑，前端传 domain 保持一致
	providerId, err := resolveQuestionnaireProviderId(c, c.PostForm("domain"))
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}

	// 路径: static/questionnaire/站点ID/用户ID
	baseDir := filepath.Join("static", "questionnaire",
		strconv.Itoa(providerId), strconv.Itoa(userId))
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		questionnaireUploadInternalError(c, err)
		return
	}

	// 打开上传流，后续读取首块做魔数校验并写入临时文件。
	src, err := file.Open()
	if err != nil {
		questionnaireUploadInternalError(c, err)
		return
	}
	defer src.Close()

	// 魔数校验：multipart 头由客户端声明、可伪造，嗅探首块内容确保确实是声明的格式，
	// 防止任意文件伪装成图片/文档落盘
	head := make([]byte, 512)
	headLen, err := io.ReadFull(src, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		questionnaireUploadInternalError(c, err)
		return
	}
	if !spec.sniff(head[:headLen]) {
		common.ApiErrorMsg(c, route.sniffFailMsg)
		return
	}

	// 临时文件落盘 + 同步计算内容哈希（与客服二维码上传同一模式）。
	hasher := sha256.New()
	tmpDir := filepath.Join(baseDir, "tmp")
	_ = os.MkdirAll(tmpDir, 0755) // 可能已存在
	// 临时文件名只用 UUID + 扩展名，不使用客户端原始文件名，避免路径注入。
	tmpPath := filepath.Join(tmpDir, uuid.New().String()+filepath.Ext(file.Filename))
	dst, err := os.Create(tmpPath)
	if err != nil {
		questionnaireUploadInternalError(c, err)
		return
	}
	sink := io.MultiWriter(dst, hasher)
	if _, err := sink.Write(head[:headLen]); err != nil {
		cleanupTmpFile(dst, tmpPath)
		questionnaireUploadInternalError(c, err)
		return
	}
	if _, err := io.Copy(sink, src); err != nil {
		cleanupTmpFile(dst, tmpPath)
		questionnaireUploadInternalError(c, err)
		return
	}
	if err := dst.Close(); err != nil {
		cleanupTmpFile(nil, tmpPath)
		questionnaireUploadInternalError(c, err)
		return
	}

	// 哈希命名 + 原子重命名到最终位置
	hash := hex.EncodeToString(hasher.Sum(nil))
	finalPath := filepath.Join(baseDir, hash+strings.ToLower(filepath.Ext(file.Filename)))
	// 内容哈希相同即同一文件。重复上传（例如用户移除后又选回同一文件）
	// 应幂等复用已有文件；Windows 上 os.Rename 不能覆盖已有目标，必须显式判断。
	if _, statErr := os.Stat(finalPath); statErr == nil {
		cleanupTmpFile(nil, tmpPath)
	} else if errors.Is(statErr, os.ErrNotExist) {
		if err := os.Rename(tmpPath, finalPath); err != nil {
			cleanupTmpFile(nil, tmpPath)
			questionnaireUploadInternalError(c, err)
			return
		}
	} else {
		cleanupTmpFile(nil, tmpPath)
		questionnaireUploadInternalError(c, statErr)
		return
	}

	// 返回静态 URL；路径包含站点/用户/内容哈希，前端随后写入 survey_data。
	fileURL := "/static/questionnaire/" + strconv.Itoa(providerId) + "/" +
		strconv.Itoa(userId) + "/" + hash + strings.ToLower(filepath.Ext(file.Filename))
	common.ApiSuccess(c, gin.H{"url": fileURL})
}

// questionnaireUploadInternalError 记录详细错误，只向客户端返回通用文案，
// 避免把服务器路径、文件系统或存储细节暴露给匿名调用方。
func questionnaireUploadInternalError(c *gin.Context, err error) {
	common.SysLog("questionnaire upload failed: " + err.Error())
	common.ApiErrorMsg(c, "上传失败，请稍后重试")
}

// cleanupTmpFile 落盘/重命名失败时关闭并移除临时文件，避免 tmp 目录被失败残留填满
func cleanupTmpFile(dst *os.File, tmpPath string) {
	if dst != nil {
		_ = dst.Close()
	}
	_ = os.Remove(tmpPath)
}
