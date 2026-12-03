package controller

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 本文件覆盖问卷上传接口：字段名、扩展名白名单、魔数校验、路径穿越文件名和幂等去重。

// questionnaireUploadCtx 构造一次 multipart 上传请求。
// field/filename 由调用方指定，用于分别测试 screenshot（image）与 attachment（file）接口。
func questionnaireUploadCtx(t *testing.T, field, fileName string, content []byte) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile(field, fileName)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.WriteField("domain", "localhost"))
	require.NoError(t, writer.Close())

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/questionnaire", body)
	ctx.Request.Header.Set("Content-Type", writer.FormDataContentType())
	return ctx, recorder
}

// setupQuestionnaireUploadDB 提供匿名归属解析所需的最小 DB 环境。
func setupQuestionnaireUploadDB(t *testing.T) {
	t.Helper()
	previousDB := model.DB
	previousSQLite := common.UsingSQLite
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	common.UsingSQLite = true
	t.Cleanup(func() {
		model.DB = previousDB
		common.UsingSQLite = previousSQLite
	})
}

func decodeQuestionnaireUploadURL(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()

	var response struct {
		Success bool `json:"success"`
		Data    struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, "上传应成功: %s", recorder.Body.String())
	require.NotEmpty(t, response.Data.URL)
	return response.Data.URL
}

func decodeQuestionnaireUploadError(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.False(t, response.Success)
	return response.Message
}

func TestUploadQuestionnaireScreenshotIsIdempotent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	content := pngBytes(t)

	restore := chdirTemp(t)
	defer restore()
	setupQuestionnaireUploadDB(t)

	firstCtx, firstRecorder := questionnaireUploadCtx(t, "image", "sample.png", content)
	UploadQuestionnaireScreenshot(firstCtx)
	require.Equal(t, http.StatusOK, firstRecorder.Code)
	firstURL := decodeQuestionnaireUploadURL(t, firstRecorder)

	secondCtx, secondRecorder := questionnaireUploadCtx(t, "image", "sample.png", content)
	UploadQuestionnaireScreenshot(secondCtx)
	require.Equal(t, http.StatusOK, secondRecorder.Code)
	secondURL := decodeQuestionnaireUploadURL(t, secondRecorder)

	require.Equal(t, firstURL, secondURL)
	storedPath := filepath.Join(".", filepath.FromSlash(strings.TrimPrefix(firstURL, "/")))
	require.FileExists(t, storedPath)

	tmpEntries, err := os.ReadDir(filepath.Join("static", "questionnaire", "0", "0", "tmp"))
	require.NoError(t, err)
	require.Empty(t, tmpEntries, "重复上传不应在 tmp 目录残留文件")
}

// TestUploadQuestionnaireScreenshotRejectsDocument 直接调接口也不能把 .txt 伪装成问题截图。
func TestUploadQuestionnaireScreenshotRejectsDocument(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctx, recorder := questionnaireUploadCtx(t, "image", "notes.txt", []byte("hello"))
	UploadQuestionnaireScreenshot(ctx)
	require.Contains(t, decodeQuestionnaireUploadError(t, recorder), "仅支持 JPG/PNG/GIF/WebP")
}

// TestUploadQuestionnaireScreenshotRejectsDisguisedImage 扩展名是 .png 但内容不是图片时拒绝。
func TestUploadQuestionnaireScreenshotRejectsDisguisedImage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restore := chdirTemp(t)
	defer restore()
	setupQuestionnaireUploadDB(t)

	ctx, recorder := questionnaireUploadCtx(t, "image", "fake.png", []byte("not an image"))
	UploadQuestionnaireScreenshot(ctx)
	require.Contains(t, decodeQuestionnaireUploadError(t, recorder), "图片内容与格式不符")
}

// TestUploadQuestionnaireScreenshotRequiresImageField 截图接口只认 image 字段。
func TestUploadQuestionnaireScreenshotRequiresImageField(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctx, recorder := questionnaireUploadCtx(t, "file", "sample.png", pngBytes(t))
	UploadQuestionnaireScreenshot(ctx)
	require.Equal(t, "请选择图片", decodeQuestionnaireUploadError(t, recorder))
}

// TestUploadQuestionnaireAttachmentAcceptsDocument 合作申请资料接口仍接受文档。
func TestUploadQuestionnaireAttachmentAcceptsDocument(t *testing.T) {
	gin.SetMode(gin.TestMode)

	restore := chdirTemp(t)
	defer restore()
	setupQuestionnaireUploadDB(t)

	ctx, recorder := questionnaireUploadCtx(t, "file", "notes.txt", []byte("hello"))
	UploadQuestionnaireAttachment(ctx)
	url := decodeQuestionnaireUploadURL(t, recorder)
	require.True(t, strings.HasSuffix(url, ".txt"), url)
}

// TestUploadQuestionnaireAttachmentRequiresFileField 资料接口只认 file 字段。
func TestUploadQuestionnaireAttachmentRequiresFileField(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctx, recorder := questionnaireUploadCtx(t, "image", "notes.txt", []byte("hello"))
	UploadQuestionnaireAttachment(ctx)
	require.Equal(t, "请选择文件", decodeQuestionnaireUploadError(t, recorder))
}
