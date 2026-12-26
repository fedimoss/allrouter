package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stringPtr(value string) *string { return &value }

func TestChannelForReaderHidesSensitiveConfig(t *testing.T) {
	channel := &model.Channel{
		Id:     1,
		Key:    "sk-short\nanother-long-secret-key",
		Name:   "routing-only",
		Type:   1,
		Models: "gpt-4o",
		Group:  "default",
		OtherInfo: `{"error":{"message":"dial tcp backend.test:8080: i/o timeout",` +
			`"address":"10.0.0.8"}}`, ChannelInfo: model.ChannelInfo{
			IsMultiKey:             true,
			MultiKeySize:           2,
			MultiKeyDisabledReason: map[int]string{0: "disabled"},
			MultiKeyDisabledTime:   map[int]int64{0: 123},
		},
		Setting:        stringPtr(`{"force_format":true,"proxy":"http://hidden-proxy","system_prompt":"hidden-prompt","pass_through_body_enabled":true}`),
		OtherSettings:  `{"vertex_project_id":"hidden-project","upstream_model_update_last_detected_models":["pending-model"]}`,
		ParamOverride:  stringPtr(`{"k":"hidden-param"}`),
		HeaderOverride: stringPtr(`{"X-Key":"hidden-header"}`),
	}

	view := channelForReader(channel, false)
	assert.Empty(t, view.Key)
	assert.Nil(t, view.HeaderOverride)
	assert.Nil(t, view.ParamOverride)
	assert.Nil(t, view.ChannelInfo.MultiKeyDisabledReason)
	assert.Nil(t, view.ChannelInfo.MultiKeyDisabledTime)
	require.NotNil(t, view.Setting)
	assert.Contains(t, *view.Setting, `"pass_through_body_enabled":true`)
	assert.NotContains(t, *view.Setting, "hidden-proxy")
	assert.NotContains(t, *view.Setting, "hidden-prompt")
	assert.NotContains(t, view.OtherSettings, "hidden-project")
	assert.Contains(t, view.OtherSettings, "pending-model")
	assert.True(t, view.HasParamOverride)
	assert.NotContains(t, view.OtherInfo, "backend.test")
	assert.NotContains(t, view.OtherInfo, "10.0.0.8")
	assert.Contains(t, view.OtherInfo, "Network connection failed")

	// Root still receives full sensitive configuration, but never the key or
	// unmasked stored diagnostics.
	full := channelForReader(channel, true)
	assert.Contains(t, *full.Setting, "hidden-proxy")
	assert.Contains(t, *full.HeaderOverride, "hidden-header")
	assert.Empty(t, full.Key)
	assert.NotContains(t, full.OtherInfo, "backend.test")
}

func TestChannelForReaderInvalidSettingDoesNotMutateStorage(t *testing.T) {
	invalid := "{not-json"
	channel := &model.Channel{Id: 2, Setting: &invalid}
	view := channelForReader(channel, false)
	assert.Nil(t, view.Setting)
	assert.NotNil(t, channel.Setting)
	assert.Equal(t, invalid, *channel.Setting)
}

func TestChannelKeyPreviewNeverReturnsFullShortKey(t *testing.T) {
	assert.Equal(t, "****", channelKeyPreview("short-key"))
	assert.Equal(t, "****", channelKeyPreview("123456789012345"))
	assert.Equal(t, "1234****", channelKeyPreview("1234567890123456"))
	assert.Equal(t, "****", channelKeyPreview("密钥1234567890123456"))
}

func TestCanManageChannelSensitiveConfig(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("role", common.RoleAdminUser)
	assert.False(t, canManageChannelSensitiveConfig(ctx))
	ctx.Set("role", common.RoleRootUser)
	assert.True(t, canManageChannelSensitiveConfig(ctx))
}

func TestNonRootChannelUpdateCompatibilityAndProtection(t *testing.T) {
	origin := &model.Channel{
		Id:             1,
		Type:           1,
		Key:            "sk-origin-secret",
		BaseURL:        stringPtr("https://api.example.com"),
		Name:           "origin",
		Models:         "gpt-4o",
		Group:          "default",
		Setting:        stringPtr(`{"force_format":true,"thinking_to_content":true,"proxy":"http://hidden-proxy","tls_insecure_skip_verify":true,"pass_through_body_enabled":true,"system_prompt":"hidden-prompt","system_prompt_override":true}`),
		OtherSettings:  `{"aws_key_type":"ak_sk","vertex_key_type":"api_key","vertex_project_id":"hidden","upstream_model_update_check_enabled":true,"upstream_model_update_last_detected_models":["pending-model"]}`,
		ParamOverride:  stringPtr(`{"k":"hidden-param"}`),
		HeaderOverride: stringPtr(`{"X-Key":"hidden-header"}`),
	}

	// Payload produced by the legacy frontend after it loads the projected view:
	// hidden settings are blank/default, pass-through and routing fields stay.
	legacy := PatchChannel{Channel: *origin}
	legacy.Name = "renamed"
	legacy.Models = "gpt-4o,gpt-4o-mini"
	legacy.Key = ""
	legacy.Setting = stringPtr(`{"force_format":false,"thinking_to_content":false,"proxy":"","tls_insecure_skip_verify":false,"pass_through_body_enabled":true,"system_prompt":"","system_prompt_override":false}`)
	legacy.OtherSettings = modelUpdateSettings(origin.OtherSettings)
	legacy.HeaderOverride = stringPtr("")
	legacy.ParamOverride = nil

	require.NoError(t, validateNonRootChannelUpdate(&legacy, origin))
	restoreNonRootChannelSensitiveFields(&legacy, origin)
	assert.Equal(t, origin.Type, legacy.Type)
	assert.Equal(t, origin.Key, legacy.Key)
	assert.Equal(t, origin.BaseURL, legacy.BaseURL)
	assert.Equal(t, origin.HeaderOverride, legacy.HeaderOverride)
	assert.Equal(t, origin.ParamOverride, legacy.ParamOverride)
	assert.Equal(t, origin.OtherSettings, legacy.OtherSettings)
	assert.Equal(t, origin.Setting, legacy.Setting)
	assert.Equal(t, "renamed", legacy.Name)

	t.Run("key change denied", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Key = "sk-new"
		assert.ErrorIs(t, validateNonRootChannelUpdate(&updated, origin), errChannelSensitiveUpdate)
	})
	t.Run("base url change denied", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.BaseURL = stringPtr("https://leak.example.com")
		assert.ErrorIs(t, validateNonRootChannelUpdate(&updated, origin), errChannelSensitiveUpdate)
	})
	t.Run("header override change denied", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.HeaderOverride = stringPtr(`{"X-Key":"leak"}`)
		assert.ErrorIs(t, validateNonRootChannelUpdate(&updated, origin), errChannelSensitiveUpdate)
	})
	t.Run("proxy change denied", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Setting = stringPtr(`{"proxy":"http://evil-proxy","pass_through_body_enabled":true}`)
		assert.ErrorIs(t, validateNonRootChannelUpdate(&updated, origin), errChannelSensitiveUpdate)
	})
	t.Run("non-sensitive pass-through change kept", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Setting = stringPtr(`{"force_format":false,"proxy":"","pass_through_body_enabled":false,"system_prompt":""}`)
		require.NoError(t, validateNonRootChannelUpdate(&updated, origin))
		restoreNonRootChannelSensitiveFields(&updated, origin)
		require.NotNil(t, updated.Setting)
		assert.Contains(t, *updated.Setting, `"proxy":"http://hidden-proxy"`)
		assert.Contains(t, *updated.Setting, `"system_prompt":"hidden-prompt"`)
		assert.Contains(t, *updated.Setting, `"force_format":true`)
		assert.NotContains(t, *updated.Setting, `"pass_through_body_enabled":true`)
	})
}

func TestRootChannelUpdateIsNotRestricted(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("role", common.RoleRootUser)
	assert.True(t, canManageChannelSensitiveConfig(ctx))
}
