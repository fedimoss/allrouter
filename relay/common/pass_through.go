package common

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/sjson"
)

// PassThroughEnabled 判断本次请求是否以客户端原始请求体透传给上游。
//
// Keep 渠道（ChannelTypeKeep）恒为 true：透传是该类型的定义，不依赖也不展示渠道级开关，
// 避免运营人员困惑"开关没开为什么也透传"。其他渠道沿用全局开关 || 渠道级开关的既有规则。
func PassThroughEnabled(info *RelayInfo) bool {
	if info == nil || info.ChannelMeta == nil {
		return false
	}
	if info.ChannelType == constant.ChannelTypeKeep {
		return true
	}
	return model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled
}

// PassThroughRequestBody 读取客户端原始请求体，在字节层面只应用网关必须保留的两项职能，然后返回：
//
//  1. 模型映射：渠道配置了"模型映射"（对外别名 → 上游真名）时改写 body 的 model 字段。
//     上游 new-api 的透传是字节级不变、不接受模型映射的；本仓库因为别名映射是日常用法而有意偏离。
//     Gemini 原生请求的模型名在 URL 里、body 没有 model 字段，改写会凭空加字段，因此跳过，
//     由 keep 适配器在 GetRequestURL 里替换路径中的模型段。
//  2. 参数覆盖：管理员显式配置的 param override 在映射之后应用，因此 override 里的 set model 优先于映射。
//
// 除此之外不触碰任何字节：不经过 DTO 往返，不剥字段，不做任何协议侧改写。
// 调用方负责用返回的字节构造上游请求体；info.UpstreamRequestBodySize 会被同步更新。
func PassThroughRequestBody(c *gin.Context, info *RelayInfo) ([]byte, error) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, err
	}
	body, err := storage.Bytes()
	if err != nil {
		return nil, err
	}
	if info == nil {
		return body, nil
	}
	if info.ChannelMeta != nil &&
		info.RelayFormat != types.RelayFormatGemini &&
		info.UpstreamModelName != "" && info.UpstreamModelName != info.OriginModelName {
		body, err = sjson.SetBytes(body, "model", info.UpstreamModelName)
		if err != nil {
			return nil, err
		}
	}
	if info.ChannelMeta != nil && len(info.ParamOverride) > 0 {
		body, err = ApplyParamOverrideWithRelayInfo(body, info)
		if err != nil {
			return nil, err
		}
	}
	info.UpstreamRequestBodySize = int64(len(body))
	return body, nil
}
