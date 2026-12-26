package relay

import (
	stdbase64 "encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func captureGeminiRequest(t *testing.T, endpoint, input string, channelPass bool) ([]byte, *types.NewAPIError) {
	t.Helper()
	received := make(chan []byte, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if assert.NoError(t, err) {
			received <- data
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":{"message":"fixture upstream failure"}}`)
	}))
	t.Cleanup(upstream.Close)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/"+endpoint, strings.NewReader(input))
	c.Request.Header.Set("Content-Type", "application/json")
	model, _, _ := strings.Cut(endpoint, ":")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, model)
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: channelPass})
	req, err := helper.GetAndValidateRequest(c, types.RelayFormatGemini)
	require.NoError(t, err)
	req.SetModelName(model)
	info := &relaycommon.RelayInfo{
		Request: req, OriginModelName: model, RelayFormat: types.RelayFormatGemini,
		RelayMode: relayconstant.RelayModeGemini, RequestURLPath: c.Request.URL.Path,
	}
	before, err := common.Marshal(req)
	require.NoError(t, err)
	var apiErr *types.NewAPIError
	if _, ok := req.(*dto.GeminiChatRequest); ok {
		apiErr = GeminiHelper(c, info)
	} else {
		apiErr = GeminiEmbeddingHandler(c, info)
	}
	require.NotNil(t, apiErr)
	after, err := common.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, string(before), string(after), "retries must see the original input")
	select {
	case data := <-received:
		require.Equal(t, http.StatusBadGateway, apiErr.StatusCode, apiErr.Error())
		return data, apiErr
	default:
		return nil, apiErr
	}
}

func TestGeminiInlineDataForwarding(t *testing.T) {
	service.InitHttpClient()
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })

	const generate = "gemini-2.5-flash:generateContent"
	const webp = "UklGRj4AAABXRUJQVlA4TDEAAAAvRUARAP8nEEjx+8M3ARMw/xmfPgEQKW5/9SP6nz4QCZDY/H/TLSYKETEB6cf5P7gBAA=="
	imageBytes, err := stdbase64.StdEncoding.DecodeString(webp)
	require.NoError(t, err)
	urlSafe := stdbase64.RawURLEncoding.EncodeToString(imageBytes)
	body := `{"contents":[
		{"role":"user","parts":[{"text":"-_8"},{"inlineData":{"mimeType":"image/webp","data":"` + urlSafe + `"}}]},
		{"role":"model","parts":[{"inline_data":{"mime_type":"audio/wav","data":"-_8="},"thoughtSignature":"-_8"}]},
		{"role":"user","parts":[
			{"inlineData":{"mimeType":"application/pdf","data":"+/8"}},
			{"inlineData":{"mimeType":"image/webp","data":"` + webp + `"}},
			{"fileData":{"fileUri":"gs://bucket/-_8"}},
			{"functionResponse":{"name":"capture","response":{"data":"-_8"},"parts":[
				{"inlineData":{"mimeType":"image/webp","displayName":"capture","data":"` + urlSafe + `"}}
			]}}
		]}
	]}`
	t.Run("normalize each inline part", func(t *testing.T) {
		got, _ := captureGeminiRequest(t, generate, body, false)
		contents := ojson.GetBytes(got, "contents")
		assert.Equal(t, "-_8", contents.Get("0.parts.0.text").Str)
		assert.Equal(t, webp, contents.Get("0.parts.1.inlineData.data").Str)
		assert.Equal(t, "+/8=", contents.Get("1.parts.0.inlineData.data").Str)
		assert.Equal(t, "-_8", contents.Get("1.parts.0.thoughtSignature").Str)
		assert.Equal(t, "+/8=", contents.Get("2.parts.0.inlineData.data").Str)
		assert.Equal(t, webp, contents.Get("2.parts.1.inlineData.data").Str)
		assert.Equal(t, "gs://bucket/-_8", contents.Get("2.parts.2.fileData.fileUri").Str)
		response := contents.Get("2.parts.3.functionResponse")
		assert.Equal(t, "-_8", response.Get("response.data").Str)
		assert.Equal(t, webp, response.Get("parts.0.inlineData.data").Str)
		assert.Equal(t, "capture", response.Get("parts.0.inlineData.displayName").Str)
	})

	malformed := strings.Replace(body, "+/8", "a!b=", 1)
	t.Run("malformed media stays local", func(t *testing.T) {
		got, apiErr := captureGeminiRequest(t, generate, malformed, false)
		assert.Nil(t, got)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		assert.Equal(t, types.ErrorCodeConvertRequestFailed, apiErr.GetErrorCode())
		assert.True(t, types.IsSkipRetryError(apiErr))
	})

	t.Run("channel pass-through", func(t *testing.T) {
		got, _ := captureGeminiRequest(t, generate, body, true)
		assert.Equal(t, body, string(got))
	})

	t.Run("global pass-through", func(t *testing.T) {
		settings.PassThroughRequestEnabled = true
		t.Cleanup(func() { settings.PassThroughRequestEnabled = false })
		got, _ := captureGeminiRequest(t, generate, malformed, false)
		assert.Equal(t, malformed, string(got))
	})

	t.Run("batched contents and system instruction", func(t *testing.T) {
		input := `{"requests":[{
			"systemInstruction":{"parts":[{"text":"read this"},{"inlineData":{"mimeType":"text/plain","data":"YQ"}}]},
			"contents":[{"parts":[{"inlineData":{"mimeType":"text/plain","data":" YWJj\r\nZA== "}}]}]
		}]}`
		got, _ := captureGeminiRequest(t, generate, input, false)
		request := ojson.GetBytes(got, "requests.0")
		assert.Equal(t, "YQ==", request.Get("systemInstruction.parts.1.inlineData.data").Str)
		assert.Equal(t, "YWJjZA==", request.Get("contents.0.parts.0.inlineData.data").Str)
	})

	t.Run("embeddings", func(t *testing.T) {
		input := `{"content":{"parts":[{"inlineData":{"mimeType":"image/webp","data":"data:image/webp;base64,` + urlSafe + `"}}]}}`
		got, _ := captureGeminiRequest(t, "gemini-embedding-2:embedContent", input, false)
		assert.Equal(t, webp, ojson.GetBytes(got, "content.parts.0.inlineData.data").Str)
		got, _ = captureGeminiRequest(t, "gemini-embedding-2:batchEmbedContents", `{"requests":[`+input+`]}`, false)
		assert.Equal(t, webp, ojson.GetBytes(got, "requests.0.content.parts.0.inlineData.data").Str)
		got, _ = captureGeminiRequest(t, "gemini-embedding-2:embedContent", input, true)
		assert.Equal(t, "data:image/webp;base64,"+urlSafe, ojson.GetBytes(got, "content.parts.0.inlineData.data").Str)
	})
}

func TestMediaInputErrorsReturnNonRetryable400(t *testing.T) {
	corruptB64 := strings.Repeat("A", 75) + "!" + strings.Repeat("A", 20)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	_, _, loadErr := service.GetImageConfig(c, types.NewBase64FileSource(corruptB64, "image/webp"))
	require.Error(t, loadErr)
	convErr := newConvertRequestFailedError(loadErr)
	assert.Equal(t, http.StatusBadRequest, convErr.StatusCode)
	assert.Equal(t, types.ErrorCodeConvertRequestFailed, convErr.GetErrorCode())
	assert.True(t, types.IsSkipRetryError(convErr))
}
