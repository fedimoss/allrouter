package common

import (
	"strings"

	"github.com/QuantumNous/new-api/constant"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
)

// RelayKitMeta adapts RelayInfo to the convmeta.Meta contract used by the
// relaykit protocol converters. RelayInfo itself cannot implement Meta directly
// because AppendRequestConversion would collide with the host method whose
// parameter uses the host types package.
type RelayKitMeta struct {
	info *RelayInfo

	claudeConvertInfo   *convmeta.ClaudeConvertInfo
	responsesToolState  *convmeta.ResponsesToolState
	convOptions         *convmeta.Options
	reasoningState      *kitdto.ReasoningConversionState
	conversionChain     []kittypes.RelayFormat
	responseStreamState any
	streamStates        map[string]any
}

var _ convmeta.Meta = (*RelayKitMeta)(nil)

// KitMeta returns the relaykit conversion context attached to this request.
// The same instance must be reused across request, response and stream
// conversion so recorded tool encoding state follows the whole exchange.
func (info *RelayInfo) KitMeta() *RelayKitMeta {
	if info == nil {
		return nil
	}
	if info.relayKitMeta == nil {
		info.relayKitMeta = &RelayKitMeta{info: info}
	}
	return info.relayKitMeta
}

func (m *RelayKitMeta) GetOriginModelName() string {
	if m == nil || m.info == nil {
		return ""
	}
	return m.info.OriginModelName
}

func (m *RelayKitMeta) GetUpstreamModelName() string {
	if m == nil || m.info == nil || m.info.ChannelMeta == nil {
		return ""
	}
	return m.info.UpstreamModelName
}

func (m *RelayKitMeta) HasChannelMeta() bool {
	return m != nil && m.info != nil && m.info.ChannelMeta != nil
}

func (m *RelayKitMeta) GetChannelID() int {
	if !m.HasChannelMeta() {
		return 0
	}
	return m.info.ChannelId
}

func (m *RelayKitMeta) GetChannelType() int {
	if !m.HasChannelMeta() {
		return 0
	}
	return m.info.ChannelType
}

func (m *RelayKitMeta) GetIsStream() bool {
	return m != nil && m.info != nil && m.info.IsStream
}

func (m *RelayKitMeta) GetReasoningEffort() string {
	if m == nil || m.info == nil {
		return ""
	}
	return m.info.ReasoningEffort
}

func (m *RelayKitMeta) SetReasoningEffort(effort string) {
	if m == nil || m.info == nil {
		return
	}
	m.info.ReasoningEffort = strings.TrimSpace(effort)
}

func (m *RelayKitMeta) ReasoningState() *kitdto.ReasoningConversionState {
	if m == nil {
		return nil
	}
	return m.reasoningState
}

// SetReasoningState stores the suffix-derived reasoning intent for converters.
func (m *RelayKitMeta) SetReasoningState(state *kitdto.ReasoningConversionState) {
	if m == nil {
		return
	}
	m.reasoningState = state
}

func (m *RelayKitMeta) GetEstimatePromptTokens() int {
	if m == nil || m.info == nil {
		return 0
	}
	return m.info.GetEstimatePromptTokens()
}

func (m *RelayKitMeta) EnsureClaudeConvertInfo() *convmeta.ClaudeConvertInfo {
	if m == nil {
		return &convmeta.ClaudeConvertInfo{LastMessagesType: convmeta.LastMessageTypeNone}
	}
	if m.claudeConvertInfo == nil {
		m.claudeConvertInfo = &convmeta.ClaudeConvertInfo{LastMessagesType: convmeta.LastMessageTypeNone}
	}
	return m.claudeConvertInfo
}

func (m *RelayKitMeta) ResponsesToolState() *convmeta.ResponsesToolState {
	if m == nil {
		return nil
	}
	return m.responsesToolState
}

func (m *RelayKitMeta) SetResponsesToolState(state *convmeta.ResponsesToolState) {
	if m == nil {
		return
	}
	m.responsesToolState = state
}

func (m *RelayKitMeta) GetSendResponseCount() int {
	if m == nil || m.info == nil {
		return 0
	}
	return m.info.SendResponseCount
}

func (m *RelayKitMeta) IncrSendResponseCount() {
	if m == nil || m.info == nil {
		return
	}
	m.info.SendResponseCount++
}

func (m *RelayKitMeta) AppendRequestConversion(format kittypes.RelayFormat) {
	if m == nil || m.info == nil || format == "" {
		return
	}
	m.conversionChain = append(m.conversionChain, format)
	m.info.AppendRequestConversion(hosttypes.RelayFormat(format))
}

func (m *RelayKitMeta) ConvOptions() *convmeta.Options {
	if m == nil {
		return defaultRelayKitConvOptions(0)
	}
	if m.convOptions != nil {
		return m.convOptions
	}
	m.convOptions = defaultRelayKitConvOptions(m.GetChannelType())
	return m.convOptions
}

func defaultRelayKitConvOptions(channelType int) *convmeta.Options {
	claudeSettings := model_setting.GetClaudeSettings()
	geminiSettings := model_setting.GetGeminiSettings()
	return &convmeta.Options{
		Claude: convmeta.ClaudeOptions{
			ThinkingAdapterEnabled:                claudeSettings.ThinkingAdapterEnabled,
			ThinkingAdapterBudgetTokensPercentage: claudeSettings.ThinkingAdapterBudgetTokensPercentage,
			DefaultMaxTokens:                      claudeSettings.GetDefaultMaxTokens,
		},
		Gemini: convmeta.GeminiOptions{
			ThinkingAdapterEnabled:                geminiSettings.ThinkingAdapterEnabled,
			ThinkingAdapterBudgetTokensPercentage: geminiSettings.ThinkingAdapterBudgetTokensPercentage,
			FunctionCallThoughtSignatureEnabled:   geminiSettings.FunctionCallThoughtSignatureEnabled,
			SupportsImagine:                       model_setting.IsGeminiModelSupportImagine,
			SafetySetting:                         model_setting.GetGeminiSafetySetting,
			SupportsJSONSchema: func(modelName string) bool {
				return channelType == constant.ChannelTypeVertexAi || model_setting.GetGeminiVersionSetting(modelName) != "v1"
			},
		},
		OpenRouterDialect:      channelType == constant.ChannelTypeOpenRouter,
		PreserveThinkingSuffix: model_setting.ShouldPreserveThinkingSuffix,
	}
}

// StreamState returns a request-scoped stream conversion state previously
// stored under key.
func (m *RelayKitMeta) StreamState(key string) any {
	if m == nil || m.streamStates == nil {
		return nil
	}
	return m.streamStates[key]
}

// SetStreamState stores a request-scoped stream conversion state under key.
// The state lives in RelayKitMeta so channel retries start from a clean state.
func (m *RelayKitMeta) SetStreamState(key string, state any) {
	if m == nil {
		return
	}
	if m.streamStates == nil {
		m.streamStates = make(map[string]any)
	}
	m.streamStates[key] = state
}
