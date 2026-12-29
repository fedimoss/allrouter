package common

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newPassThroughInfo(channelType int, format types.RelayFormat, origin, upstream string) *RelayInfo {
	return &RelayInfo{
		OriginModelName: origin,
		RelayFormat:     format,
		ChannelMeta: &ChannelMeta{
			ChannelType:       channelType,
			UpstreamModelName: upstream,
		},
	}
}

func newBodyContext(t *testing.T, body string) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(body))
	return c
}

// TestPassThroughEnabled 核对 Keep 渠道恒透传，其他渠道跟随全局或渠道级开关。
func TestPassThroughEnabled(t *testing.T) {
	original := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	t.Cleanup(func() { model_setting.GetGlobalSettings().PassThroughRequestEnabled = original })
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false

	require.False(t, PassThroughEnabled(nil), "nil info")
	require.False(t, PassThroughEnabled(&RelayInfo{}), "nil ChannelMeta")

	require.True(t, PassThroughEnabled(newPassThroughInfo(constant.ChannelTypeKeep, types.RelayFormatOpenAI, "m", "m")), "Keep 渠道开关关着也透传")
	keepSwitchedOn := newPassThroughInfo(constant.ChannelTypeKeep, types.RelayFormatOpenAI, "m", "m")
	keepSwitchedOn.ChannelSetting.PassThroughBodyEnabled = true
	require.True(t, PassThroughEnabled(keepSwitchedOn))

	other := newPassThroughInfo(constant.ChannelTypeOpenAI, types.RelayFormatOpenAI, "m", "m")
	require.False(t, PassThroughEnabled(other), "其他渠道默认不透传")
	other.ChannelSetting.PassThroughBodyEnabled = true
	require.True(t, PassThroughEnabled(other), "其他渠道跟随渠道级开关")

	model_setting.GetGlobalSettings().PassThroughRequestEnabled = true
	require.True(t, PassThroughEnabled(newPassThroughInfo(constant.ChannelTypeOpenAI, types.RelayFormatOpenAI, "m", "m")), "其他渠道跟随全局开关")
}

// TestPassThroughRequestBody 核对透传字节只被模型映射和参数覆盖改动，其余逐字节不变。
func TestPassThroughRequestBody(t *testing.T) {
	t.Run("model mapping rewrites only the model field", func(t *testing.T) {
		c := newBodyContext(t, `{"model":"alias","reasoning_effort":"none","thinking":{"type":"enabled"},"messages":[{"role":"user","content":"hi"}]}`)
		info := newPassThroughInfo(constant.ChannelTypeKeep, types.RelayFormatClaude, "alias", "real-model")
		out, err := PassThroughRequestBody(c, info)
		require.NoError(t, err)
		require.JSONEq(t, `{"model":"real-model","reasoning_effort":"none","thinking":{"type":"enabled"},"messages":[{"role":"user","content":"hi"}]}`, string(out))
		require.Equal(t, int64(len(out)), info.UpstreamRequestBodySize)
	})

	t.Run("no mapping keeps bytes identical", func(t *testing.T) {
		raw := `{"model":"same",  "stream": true}`
		c := newBodyContext(t, raw)
		info := newPassThroughInfo(constant.ChannelTypeKeep, types.RelayFormatOpenAI, "same", "same")
		out, err := PassThroughRequestBody(c, info)
		require.NoError(t, err)
		require.Equal(t, raw, string(out), "没有映射和覆盖时必须逐字节一致，包括空白")
	})

	t.Run("gemini body never gains a model field", func(t *testing.T) {
		raw := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
		c := newBodyContext(t, raw)
		info := newPassThroughInfo(constant.ChannelTypeKeep, types.RelayFormatGemini, "alias", "real-model")
		out, err := PassThroughRequestBody(c, info)
		require.NoError(t, err)
		require.Equal(t, raw, string(out), "Gemini 的模型在 URL 里，body 不能被加上 model")
	})

	t.Run("param override applies after mapping", func(t *testing.T) {
		c := newBodyContext(t, `{"model":"alias","reasoning":{"effort":"high"},"keep":"x"}`)
		info := newPassThroughInfo(constant.ChannelTypeKeep, types.RelayFormatOpenAIResponses, "alias", "real-model")
		info.ParamOverride = map[string]interface{}{
			"operations": []interface{}{
				map[string]interface{}{"mode": "delete", "path": "reasoning"},
				map[string]interface{}{"mode": "set", "path": "model", "value": "override-model"},
			},
		}
		out, err := PassThroughRequestBody(c, info)
		require.NoError(t, err)
		require.JSONEq(t, `{"model":"override-model","keep":"x"}`, string(out), "显式配置的 set model 优先于模型映射")
	})

	t.Run("legacy override applies on raw bytes", func(t *testing.T) {
		c := newBodyContext(t, `{"model":"alias","temperature":0.1,"vendor_ext":{"a":1}}`)
		info := newPassThroughInfo(constant.ChannelTypeKeep, types.RelayFormatOpenAI, "alias", "real-model")
		info.ParamOverride = map[string]interface{}{"temperature": 0.7}
		out, err := PassThroughRequestBody(c, info)
		require.NoError(t, err)
		require.JSONEq(t, `{"model":"real-model","temperature":0.7,"vendor_ext":{"a":1}}`, string(out), "未知字段 vendor_ext 必须保留")
	})

	t.Run("nil info returns raw bytes", func(t *testing.T) {
		raw := `{"model":"alias"}`
		c := newBodyContext(t, raw)
		out, err := PassThroughRequestBody(c, nil)
		require.NoError(t, err)
		require.Equal(t, raw, string(out))
	})
}

// 编译期确认 ChannelSettings 字段存在，避免测试与 DTO 脱节。
var _ = dto.ChannelSettings{}
