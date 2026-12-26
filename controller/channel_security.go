package controller

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type channelResponse struct {
	model.Channel
	HasParamOverride bool `json:"has_param_override,omitempty"`
}

var errChannelSensitiveUpdate = errors.New("Unauthorized, insufficient privileges")

// canManageChannelSensitiveConfig reports whether the current user may read or
// change sensitive channel configuration (keys, endpoints, overrides and
// connection settings). allrouter only has system roles, so root is the
// equivalent of upstream's channel sensitive-write permission.
func canManageChannelSensitiveConfig(c *gin.Context) bool {
	return c.GetInt("role") >= common.RoleRootUser
}

// channelForReader projects a copy of the stored channel for API responses.
// It never calls model getters because they can repair and persist invalid
// settings; listing channels must be read-only.
func channelForReader(stored *model.Channel, sensitive bool) channelResponse {
	view := channelResponse{Channel: *stored}
	view.Key = ""
	view.OtherInfo = common.PublicErrorFieldsJSON(view.OtherInfo)
	view.ChannelInfo.MultiKeyDisabledReason = nil
	view.ChannelInfo.MultiKeyDisabledTime = nil
	view.HasParamOverride = view.ParamOverride != nil && strings.TrimSpace(*view.ParamOverride) != ""
	if sensitive {
		return view
	}
	view.HeaderOverride = nil
	view.ParamOverride = nil
	view.Setting = projectedChannelSetting(stored.Setting)
	view.OtherSettings = modelUpdateSettings(stored.OtherSettings)
	return view
}

func channelsForReader(c *gin.Context, channels []*model.Channel) []channelResponse {
	sensitive := canManageChannelSensitiveConfig(c)
	views := make([]channelResponse, 0, len(channels))
	for _, ch := range channels {
		if ch == nil {
			continue
		}
		views = append(views, channelForReader(ch, sensitive))
	}
	return views
}

// projectedChannelSetting keeps only non-sensitive routing flags visible to
// administrators without channel sensitive-write permission.
func projectedChannelSetting(raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	var parsed dto.ChannelSettings
	if err := common.UnmarshalJsonStr(*raw, &parsed); err != nil {
		return nil
	}
	routing := struct {
		PassThroughBodyEnabled bool `json:"pass_through_body_enabled,omitempty"`
	}{PassThroughBodyEnabled: parsed.PassThroughBodyEnabled}
	data, err := common.Marshal(routing)
	if err != nil {
		return nil
	}
	projected := string(data)
	return &projected
}

// modelUpdateSettings keeps only the upstream model-update fields from the
// channel's other settings, matching the view upstream exposes to
// administrators without channel sensitive-write permission.
func modelUpdateSettings(raw string) string {
	if raw == "" {
		return ""
	}
	var updates struct {
		Check     bool     `json:"upstream_model_update_check_enabled,omitempty"`
		Sync      bool     `json:"upstream_model_update_auto_sync_enabled,omitempty"`
		CheckedAt int64    `json:"upstream_model_update_last_check_time,omitempty"`
		Added     []string `json:"upstream_model_update_last_detected_models,omitempty"`
		Removed   []string `json:"upstream_model_update_last_removed_models,omitempty"`
		Ignored   []string `json:"upstream_model_update_ignored_models,omitempty"`
	}
	if err := common.UnmarshalJsonStr(raw, &updates); err != nil {
		return ""
	}
	data, err := common.Marshal(updates)
	if err != nil {
		return ""
	}
	return string(data)
}

func equalStringPtr(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func normalizeChannelBaseURLForCompare(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

// validateNonRootChannelUpdate rejects attempts by users without sensitive
// permission to change keys, endpoints, overrides or connection settings.
// Empty values sent by older frontends for hidden fields are treated as
// "unchanged" and later restored from origin.
func validateNonRootChannelUpdate(channel *PatchChannel, origin *model.Channel) error {
	if channel.Type != 0 && channel.Type != origin.Type {
		return errChannelSensitiveUpdate
	}
	if channel.Key != "" && channel.Key != origin.Key {
		return errChannelSensitiveUpdate
	}
	if channel.BaseURL != nil && strings.TrimSpace(*channel.BaseURL) != "" {
		originBaseURL := ""
		if origin.BaseURL != nil {
			originBaseURL = *origin.BaseURL
		}
		if normalizeChannelBaseURLForCompare(*channel.BaseURL) != normalizeChannelBaseURLForCompare(originBaseURL) {
			return errChannelSensitiveUpdate
		}
	}
	if channel.OpenAIOrganization != nil && strings.TrimSpace(*channel.OpenAIOrganization) != "" {
		originOrg := ""
		if origin.OpenAIOrganization != nil {
			originOrg = *origin.OpenAIOrganization
		}
		if strings.TrimSpace(*channel.OpenAIOrganization) != strings.TrimSpace(originOrg) {
			return errChannelSensitiveUpdate
		}
	}
	if channel.HeaderOverride != nil && strings.TrimSpace(*channel.HeaderOverride) != "" && !equalStringPtr(channel.HeaderOverride, origin.HeaderOverride) {
		return errChannelSensitiveUpdate
	}
	if channel.ParamOverride != nil && strings.TrimSpace(*channel.ParamOverride) != "" && !equalStringPtr(channel.ParamOverride, origin.ParamOverride) {
		return errChannelSensitiveUpdate
	}
	if channel.Setting != nil && strings.TrimSpace(*channel.Setting) != "" {
		var incoming, stored dto.ChannelSettings
		if common.UnmarshalJsonStr(*channel.Setting, &incoming) == nil {
			if origin.Setting != nil && strings.TrimSpace(*origin.Setting) != "" {
				_ = common.UnmarshalJsonStr(*origin.Setting, &stored)
			}
			if incoming.Proxy != "" && incoming.Proxy != stored.Proxy {
				return errChannelSensitiveUpdate
			}
			if incoming.SystemPrompt != "" && incoming.SystemPrompt != stored.SystemPrompt {
				return errChannelSensitiveUpdate
			}
			if incoming.TLSInsecureSkipVerify && !stored.TLSInsecureSkipVerify {
				return errChannelSensitiveUpdate
			}
			if incoming.SystemPromptOverride && !stored.SystemPromptOverride {
				return errChannelSensitiveUpdate
			}
			if incoming.ForceFormat && !stored.ForceFormat {
				return errChannelSensitiveUpdate
			}
			if incoming.ThinkingToContent && !stored.ThinkingToContent {
				return errChannelSensitiveUpdate
			}
		}
	}
	return nil
}

// restoreNonRootChannelSensitiveFields resets sensitive fields to their stored
// values after a non-sensitive admin edits routing fields. Pass-through is the
// one non-sensitive setting exposed for editing and is merged explicitly.
func restoreNonRootChannelSensitiveFields(channel *PatchChannel, origin *model.Channel) {
	channel.Type = origin.Type
	channel.Key = origin.Key
	channel.BaseURL = origin.BaseURL
	channel.OpenAIOrganization = origin.OpenAIOrganization
	channel.HeaderOverride = origin.HeaderOverride
	channel.ParamOverride = origin.ParamOverride
	channel.Other = origin.Other
	channel.OtherSettings = origin.OtherSettings
	channel.Setting = mergeNonRootChannelSetting(channel.Setting, origin)
}

func mergeNonRootChannelSetting(incoming *string, origin *model.Channel) *string {
	originRaw := origin.Setting
	var originSetting dto.ChannelSettings
	if originRaw != nil && strings.TrimSpace(*originRaw) != "" {
		if err := common.UnmarshalJsonStr(*originRaw, &originSetting); err != nil {
			return originRaw
		}
	}
	if incoming == nil || strings.TrimSpace(*incoming) == "" {
		return originRaw
	}
	var incomingSetting dto.ChannelSettings
	if err := common.UnmarshalJsonStr(*incoming, &incomingSetting); err != nil {
		return originRaw
	}
	if incomingSetting.PassThroughBodyEnabled == originSetting.PassThroughBodyEnabled {
		return originRaw
	}
	originSetting.PassThroughBodyEnabled = incomingSetting.PassThroughBodyEnabled
	data, err := common.Marshal(originSetting)
	if err != nil {
		return originRaw
	}
	merged := string(data)
	return &merged
}

func channelKeyPreview(key string) string {
	if len(key) >= 16 && utf8.ValidString(key[:4]) {
		return key[:4] + "****"
	}
	return "****"
}
