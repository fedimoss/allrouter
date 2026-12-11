package gemini

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGeminiGAImageModelsUseExistingImageConversion(t *testing.T) {
	settings := model_setting.GetGeminiSettings()
	originalModels := settings.SupportedImagineModels
	t.Cleanup(func() { settings.SupportedImagineModels = originalModels })
	// GA names use the existing administrator-controlled image model allowlist.
	settings.SupportedImagineModels = append(append([]string{}, originalModels...),
		"gemini-3-pro-image", "gemini-3.1-flash-image")
	for _, name := range []string{"gemini-3-pro-image", "gemini-3.1-flash-image",
		"gemini-3-pro-image-preview", "gemini-3.1-flash-image-preview", "gemini-2.5-flash-image"} {
		t.Run(name, func(t *testing.T) {
			require.Contains(t, ModelList, name)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeGemini, UpstreamModelName: name,
			}}
			req, err := CovertOpenAI2Gemini(c, dto.GeneralOpenAIRequest{
				Model: name, Messages: []dto.Message{{Role: "user", Content: "draw a tree"}},
			}, info)
			require.NoError(t, err)
			require.Equal(t, []string{"TEXT", "IMAGE"}, req.GenerationConfig.ResponseModalities)
			require.Len(t, req.Contents, 1)
			require.Equal(t, "draw a tree", req.Contents[0].Parts[0].Text)
		})
	}
}

func TestGeminiGAImageModelsRespectConfiguredAllowlist(t *testing.T) {
	settings := model_setting.GetGeminiSettings()
	originalModels := settings.SupportedImagineModels
	t.Cleanup(func() { settings.SupportedImagineModels = originalModels })
	settings.SupportedImagineModels = []string{"custom-image-model"}
	for _, name := range []string{"gemini-3-pro-image", "gemini-3.1-flash-image"} {
		require.False(t, model_setting.IsGeminiModelSupportImagine(name))
	}
	require.True(t, model_setting.IsGeminiModelSupportImagine("custom-image-model"))
}
