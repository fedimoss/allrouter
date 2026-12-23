package claude

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
)

// 默认的 prompt cache 断点，ttl 为 5 分钟。
const defaultPromptCacheControlJSON = `{"type":"ephemeral","ttl":"5m"}`

// 可以挂 cache_control 的内容块类型，thinking 等块不可缓存。
var cacheableClaudeBlockTypes = map[string]bool{
	"text":        true,
	"image":       true,
	"document":    true,
	"tool_use":    true,
	"tool_result": true,
}

func defaultPromptCacheControl() json.RawMessage {
	return json.RawMessage(defaultPromptCacheControlJSON)
}

// ensureDefaultPromptCacheControl 在客户端请求里任何位置都没有 cache_control 时，
// 给最后一个可缓存内容块补上默认的 5 分钟缓存断点；客户端自己写了就完全不动。
func ensureDefaultPromptCacheControl(req *dto.ClaudeRequest) {
	if req == nil || hasAnyCacheControl(req) {
		return
	}
	// 顶层 cache_control 为 null 视为未声明，清掉避免上游收到 null。
	if len(req.CacheControl) > 0 {
		req.CacheControl = nil
	}
	if attachDefaultCacheControlToMessages(req) {
		return
	}
	if attachDefaultCacheControlToSystem(req) {
		return
	}
	attachDefaultCacheControlToTools(req)
}

// hasAnyCacheControl 按 Anthropic 合法位置检查是否已有缓存断点，
// 不递归 input_schema / parameters 等嵌套对象，避免把同名 schema 属性误判为断点。
func hasAnyCacheControl(req *dto.ClaudeRequest) bool {
	if cacheControlDeclared(req.CacheControl) {
		return true
	}
	if fieldHasCacheControl(req.System) {
		return true
	}
	for i := range req.Messages {
		if fieldHasCacheControl(req.Messages[i].Content) {
			return true
		}
	}
	return toolsHaveCacheControl(req.Tools)
}

func cacheControlDeclared(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// cacheControlValueDeclared 判断原生 JSON 解析出的 cache_control 值是否算声明。
func cacheControlValueDeclared(v any) bool {
	switch val := v.(type) {
	case nil:
		return false
	case json.RawMessage:
		return cacheControlDeclared(val)
	default:
		return true
	}
}

// fieldHasCacheControl 检查 system 或 message content 字段里是否有 cache_control，
// 兼容类型化的 ClaudeMediaMessage 和原生 /v1/messages 解析出的 map/slice。
func fieldHasCacheControl(v any) bool {
	switch val := v.(type) {
	case nil, string:
		return false
	case []dto.ClaudeMediaMessage:
		for i := range val {
			if mediaMessageHasCacheControl(val[i]) {
				return true
			}
		}
	case []*dto.ClaudeMediaMessage:
		for _, block := range val {
			if block != nil && mediaMessageHasCacheControl(*block) {
				return true
			}
		}
	case dto.ClaudeMediaMessage:
		return mediaMessageHasCacheControl(val)
	case *dto.ClaudeMediaMessage:
		return val != nil && mediaMessageHasCacheControl(*val)
	case []map[string]any:
		for _, block := range val {
			if blockMapHasCacheControl(block) {
				return true
			}
		}
	case map[string]any:
		return blockMapHasCacheControl(val)
	case []any:
		for _, item := range val {
			if fieldHasCacheControl(item) {
				return true
			}
		}
	}
	return false
}

func mediaMessageHasCacheControl(block dto.ClaudeMediaMessage) bool {
	if cacheControlDeclared(block.CacheControl) {
		return true
	}
	// tool_result 块里嵌套的 content 内容块也可以挂 cache_control。
	if block.Type == "tool_result" && fieldHasCacheControl(block.Content) {
		return true
	}
	return false
}

func blockMapHasCacheControl(block map[string]any) bool {
	if v, ok := block["cache_control"]; ok && cacheControlValueDeclared(v) {
		return true
	}
	if blockType, _ := block["type"].(string); blockType == "tool_result" {
		if nested, ok := block["content"]; ok && fieldHasCacheControl(nested) {
			return true
		}
	}
	return false
}

func toolsHaveCacheControl(tools any) bool {
	switch val := tools.(type) {
	case []any:
		for _, item := range val {
			switch tool := item.(type) {
			case *dto.Tool:
				if tool != nil && cacheControlDeclared(tool.CacheControl) {
					return true
				}
			case dto.Tool:
				if cacheControlDeclared(tool.CacheControl) {
					return true
				}
			case map[string]any:
				if v, ok := tool["cache_control"]; ok && cacheControlValueDeclared(v) {
					return true
				}
			}
		}
	case []dto.Tool:
		for i := range val {
			if cacheControlDeclared(val[i].CacheControl) {
				return true
			}
		}
	case []*dto.Tool:
		for _, tool := range val {
			if tool != nil && cacheControlDeclared(tool.CacheControl) {
				return true
			}
		}
	case map[string]any:
		if v, ok := val["cache_control"]; ok && cacheControlValueDeclared(v) {
			return true
		}
	}
	return false
}

// attachDefaultCacheControlToMessages 从最后一条消息往前，给最后一个可缓存内容块加断点。
func attachDefaultCacheControlToMessages(req *dto.ClaudeRequest) bool {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		message := &req.Messages[i]
		switch content := message.Content.(type) {
		case string:
			if strings.TrimSpace(content) == "" {
				continue
			}
			message.Content = []dto.ClaudeMediaMessage{newDefaultCacheControlTextBlock(content)}
			return true
		case []dto.ClaudeMediaMessage:
			for j := len(content) - 1; j >= 0; j-- {
				if setDefaultCacheControlOnMediaMessage(&content[j]) {
					return true
				}
			}
		case []*dto.ClaudeMediaMessage:
			for j := len(content) - 1; j >= 0; j-- {
				if content[j] != nil && setDefaultCacheControlOnMediaMessage(content[j]) {
					return true
				}
			}
		case dto.ClaudeMediaMessage:
			if setDefaultCacheControlOnMediaMessage(&content) {
				message.Content = content
				return true
			}
		case *dto.ClaudeMediaMessage:
			if content != nil && setDefaultCacheControlOnMediaMessage(content) {
				return true
			}
		case []map[string]any:
			for j := len(content) - 1; j >= 0; j-- {
				if setDefaultCacheControlOnBlockMap(content[j]) {
					return true
				}
			}
		case map[string]any:
			if setDefaultCacheControlOnBlockMap(content) {
				return true
			}
		case []any:
			for j := len(content) - 1; j >= 0; j-- {
				if setDefaultCacheControlOnAnyBlock(content, j) {
					return true
				}
			}
		}
	}
	return false
}

func setDefaultCacheControlOnAnyBlock(blocks []any, idx int) bool {
	switch block := blocks[idx].(type) {
	case map[string]any:
		return setDefaultCacheControlOnBlockMap(block)
	case dto.ClaudeMediaMessage:
		if setDefaultCacheControlOnMediaMessage(&block) {
			blocks[idx] = block
			return true
		}
	case *dto.ClaudeMediaMessage:
		return block != nil && setDefaultCacheControlOnMediaMessage(block)
	}
	return false
}

func setDefaultCacheControlOnMediaMessage(block *dto.ClaudeMediaMessage) bool {
	if block == nil || !isCacheableMediaMessage(block) || cacheControlDeclared(block.CacheControl) {
		return false
	}
	block.CacheControl = defaultPromptCacheControl()
	return true
}

func isCacheableMediaMessage(block *dto.ClaudeMediaMessage) bool {
	if !cacheableClaudeBlockTypes[block.Type] {
		return false
	}
	if block.Type == "text" {
		return strings.TrimSpace(block.GetText()) != ""
	}
	return true
}

func setDefaultCacheControlOnBlockMap(block map[string]any) bool {
	if block == nil {
		return false
	}
	blockType, _ := block["type"].(string)
	if !cacheableClaudeBlockTypes[blockType] {
		return false
	}
	if blockType == "text" {
		text, _ := block["text"].(string)
		if strings.TrimSpace(text) == "" {
			return false
		}
	}
	if v, ok := block["cache_control"]; ok && cacheControlValueDeclared(v) {
		return false
	}
	block["cache_control"] = defaultPromptCacheControl()
	return true
}

func newDefaultCacheControlTextBlock(text string) dto.ClaudeMediaMessage {
	return dto.ClaudeMediaMessage{
		Type:         "text",
		Text:         common.GetPointer(text),
		CacheControl: defaultPromptCacheControl(),
	}
}

// attachDefaultCacheControlToSystem 在消息里没有可缓存块时，给 system 最后一个可缓存块加断点。
func attachDefaultCacheControlToSystem(req *dto.ClaudeRequest) bool {
	switch system := req.System.(type) {
	case string:
		if strings.TrimSpace(system) == "" {
			return false
		}
		req.System = []dto.ClaudeMediaMessage{newDefaultCacheControlTextBlock(system)}
		return true
	case []dto.ClaudeMediaMessage:
		for j := len(system) - 1; j >= 0; j-- {
			if setDefaultCacheControlOnMediaMessage(&system[j]) {
				return true
			}
		}
	case []*dto.ClaudeMediaMessage:
		for j := len(system) - 1; j >= 0; j-- {
			if system[j] != nil && setDefaultCacheControlOnMediaMessage(system[j]) {
				return true
			}
		}
	case dto.ClaudeMediaMessage:
		if setDefaultCacheControlOnMediaMessage(&system) {
			req.System = system
			return true
		}
	case *dto.ClaudeMediaMessage:
		return system != nil && setDefaultCacheControlOnMediaMessage(system)
	case []map[string]any:
		for j := len(system) - 1; j >= 0; j-- {
			if setDefaultCacheControlOnBlockMap(system[j]) {
				return true
			}
		}
	case map[string]any:
		return setDefaultCacheControlOnBlockMap(system)
	case []any:
		for j := len(system) - 1; j >= 0; j-- {
			if setDefaultCacheControlOnAnyBlock(system, j) {
				return true
			}
		}
	}
	return false
}

// attachDefaultCacheControlToTools 在前两者都没有可缓存块时，给最后一个普通自定义 tool 加断点。
func attachDefaultCacheControlToTools(req *dto.ClaudeRequest) bool {
	switch tools := req.Tools.(type) {
	case []any:
		for i := len(tools) - 1; i >= 0; i-- {
			switch tool := tools[i].(type) {
			case *dto.Tool:
				if tool != nil && !cacheControlDeclared(tool.CacheControl) {
					tool.CacheControl = defaultPromptCacheControl()
					return true
				}
			case dto.Tool:
				if !cacheControlDeclared(tool.CacheControl) {
					tool.CacheControl = defaultPromptCacheControl()
					tools[i] = tool
					return true
				}
			case map[string]any:
				if setDefaultCacheControlOnToolMap(tool) {
					return true
				}
			}
		}
	case []dto.Tool:
		for i := len(tools) - 1; i >= 0; i-- {
			if !cacheControlDeclared(tools[i].CacheControl) {
				tools[i].CacheControl = defaultPromptCacheControl()
				return true
			}
		}
	case []*dto.Tool:
		for i := len(tools) - 1; i >= 0; i-- {
			if tools[i] != nil && !cacheControlDeclared(tools[i].CacheControl) {
				tools[i].CacheControl = defaultPromptCacheControl()
				return true
			}
		}
	case []map[string]any:
		for i := len(tools) - 1; i >= 0; i-- {
			if setDefaultCacheControlOnToolMap(tools[i]) {
				return true
			}
		}
	}
	return false
}

func setDefaultCacheControlOnToolMap(tool map[string]any) bool {
	if tool == nil || !isCustomClaudeToolMap(tool) {
		return false
	}
	if v, ok := tool["cache_control"]; ok && cacheControlValueDeclared(v) {
		return false
	}
	tool["cache_control"] = defaultPromptCacheControl()
	return true
}

// isCustomClaudeToolMap 只认普通自定义工具，跳过 web_search 等 server tool。
func isCustomClaudeToolMap(tool map[string]any) bool {
	toolType, hasType := tool["type"].(string)
	if hasType && toolType != "" && toolType != "custom" {
		return false
	}
	if toolType == "custom" {
		return true
	}
	_, hasSchema := tool["input_schema"]
	return hasSchema
}
