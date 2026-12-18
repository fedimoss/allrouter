package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestOpenAIResponsesRequestPreservesClientMetadata 验证 client_metadata 在 DTO 解析再序列化后不会丢失。
func TestOpenAIResponsesRequestPreservesClientMetadata(t *testing.T) {
	// 构造带内置 web_search 工具和 client_metadata 的 Responses 请求体
	raw := []byte(`{
		"model":"deepseek-v4.1-flash-1214",
		"input":"hi",
		"tools":[{"type":"web_search","external_web_access":false}],
		"client_metadata":{
			"x-codex-installation-id":"install-1",
			"turn_id":"turn-1",
			"x-codex-turn-metadata":"{\"model\":\"deepseek-v4.1-flash-1214\"}"
		}
	}`)

	// 将请求体解析到 DTO，模拟网关收到 Codex 请求
	var req OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(raw, &req))
	// 确认 client_metadata 已被解析到结构体中
	require.NotEmpty(t, req.ClientMetadata)

	// 重新序列化，模拟网关转发给上游前的 marshal
	encoded, err := common.Marshal(req)
	require.NoError(t, err)

	// 断言 client_metadata 内容原样保留（包括嵌套的 JSON 字符串字段）
	require.JSONEq(t,
		gjson.GetBytes(raw, "client_metadata").Raw,
		gjson.GetBytes(encoded, "client_metadata").Raw,
	)
	// 断言内置工具 web_search 也一并保留
	require.Equal(t, "web_search", gjson.GetBytes(encoded, "tools.0.type").String())
}

// TestOpenAIResponsesRequestOmitsAbsentClientMetadata 验证客户端未传 client_metadata 时不会凭空生成该字段。
func TestOpenAIResponsesRequestOmitsAbsentClientMetadata(t *testing.T) {
	// 构造不带 client_metadata 的最小请求体
	raw := []byte(`{"model":"deepseek-v4.1-flash-1214","input":"hi"}`)

	// 解析请求体到 DTO
	var req OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(raw, &req))

	// 序列化回 JSON
	encoded, err := common.Marshal(req)
	require.NoError(t, err)

	// 断言输出中不存在 client_metadata 键
	require.False(t, gjson.GetBytes(encoded, "client_metadata").Exists())
}
