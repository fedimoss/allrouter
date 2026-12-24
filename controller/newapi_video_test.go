package controller

// 本文件检查类型 60 的渠道配置和操练场面板选择。

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// TestNewAPIVideoChannelConfig 确认类型编号、空默认地址、显示名、视频端点，以及根地址和 Key 的校验。
func TestNewAPIVideoChannelConfig(t *testing.T) {
	const kind = constant.ChannelTypeNewAPIVideo
	require.Equal(t, 60, kind)
	require.Empty(t, constant.ChannelBaseURLs[kind])
	require.Equal(t, "new-api 视频", constant.GetChannelTypeName(kind))
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIVideo}, common.GetEndpointTypesByChannelType(kind, constant.ModelMiniMaxH3))
	for _, name := range []string{constant.ModelMiniMaxH3, constant.ModelMiniMaxH3Ref2va, "doubao-seedance-2-0-260128"} {
		require.Contains(t, channelId2Models[kind], name)
	}
	channel := &model.Channel{Type: kind, Key: "test-key"}
	require.Error(t, validateChannel(channel, true))
	root := "https://gateway.example/v1"
	channel.BaseURL = &root
	require.Error(t, validateChannel(channel, false))
	root = "https://gateway.example"
	require.NoError(t, validateChannel(channel, true))
	channel.Key = ""
	require.Error(t, validateChannel(channel, true))
	require.NoError(t, validateChannel(channel, false))
}

// TestNewAPIVideoPanels 确认同一条渠道按映射后的模型分别进入 Seedance、H3 和 Ref2va 面板。
func TestNewAPIVideoPanels(t *testing.T) {
	owner := model.PreferredModelOwnerChannel{
		ChannelType:  constant.ChannelTypeNewAPIVideo,
		ModelMapping: `{"movie":"doubao-seedance-2-5-260628","clip":"MiniMax-H3","reference":"MiniMax-H3-Ref2va"}`,
	}
	names := []string{"movie", "clip", "reference", "unknown"}
	owners := make(map[string]model.PreferredModelOwnerChannel)
	for _, name := range names {
		owners[name] = owner
	}
	panels, caps := buildVideoCapabilities(names, owners)
	require.Equal(t, map[string]string{"movie": "seedance", "clip": "minimax_h3", "reference": "minimax_h3_ref2va"}, panels)
	require.Len(t, caps, 1)
	require.Equal(t, "2.5", caps["movie"].Family)
}
