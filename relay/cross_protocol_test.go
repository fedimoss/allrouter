package relay

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupCrossProtocolTestDB(t *testing.T, channelType int, channelID int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Token{}, &model.Log{}))
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldLogging, oldRedis := common.LogConsumeEnabled, common.RedisEnabled
	oldBatch := common.BatchUpdateEnabled
	model.DB, model.LOG_DB = db, db
	common.LogConsumeEnabled, common.RedisEnabled, common.BatchUpdateEnabled = false, false, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.LogConsumeEnabled, common.RedisEnabled, common.BatchUpdateEnabled = oldLogging, oldRedis, oldBatch
	})
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "test", Quota: 100000000}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: channelID, Type: channelType}).Error)
}

func TestResponsesHelperRoutesResponsesToClaudeChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 71)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	var upstreamPath string
	var upstreamBody []byte
	var upstreamAPIKey string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		upstreamAPIKey = r.Header.Get("x-api-key")
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_123","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"Hi!"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":3}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"claude-sonnet-4-5",
		"instructions":"You are Codex.",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Say hi"}]}],
		"tools":[{"type":"function","name":"shell","description":"run","parameters":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}}],
		"reasoning":{"effort":"medium"},
		"stream":false
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 71)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := &relaycommon.RelayInfo{
		Request:         &request,
		RelayMode:       relayconstant.RelayModeResponses,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RequestURLPath:  "/v1/responses",
		OriginModelName: "claude-sonnet-4-5",
		UserId:          1,
		StartTime:       time.Now(),
	}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Equal(t, "/v1/messages", upstreamPath)
	require.Equal(t, "test-key", upstreamAPIKey)
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.Equal(t, "claude-sonnet-4-5", sent["model"])
	require.NotEmpty(t, sent["system"])
	require.NotEmpty(t, sent["messages"])
	require.NotNil(t, sent["max_tokens"])
	tools, ok := sent["tools"].([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)

	var response struct {
		Object string `json:"object"`
		Status string `json:"status"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "response", response.Object)
	require.Equal(t, "completed", response.Status)
	require.NotEmpty(t, response.Output)
}

func TestResponsesHelperRoutesStreamingResponsesToClaudeChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 72)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	events := []string{
		`{"type":"message_start","message":{"id":"msg_123","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":12,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi!"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
		`{"type":"message_stop"}`,
	}
	var sse strings.Builder
	for _, event := range events {
		var parsed struct {
			Type string `json:"type"`
		}
		require.NoError(t, common.UnmarshalJsonStr(event, &parsed))
		sse.WriteString("event: " + parsed.Type + "\ndata: " + event + "\n\n")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/messages", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse.String())
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"claude-sonnet-4-5",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Say hi"}]}],
		"stream":true
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 72)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := &relaycommon.RelayInfo{
		Request:         &request,
		RelayMode:       relayconstant.RelayModeResponses,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RequestURLPath:  "/v1/responses",
		OriginModelName: "claude-sonnet-4-5",
		UserId:          1,
		IsStream:        true,
		DisablePing:     true,
		StartTime:       time.Now(),
	}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, "event: response.created")
	require.Contains(t, output, "event: response.output_text.delta")
	require.Contains(t, output, `"delta":"Hi!"`)
	require.Contains(t, output, "event: response.completed")
}

func TestClaudeHelperRoutesMessagesToOpenAIChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 73)

	var upstreamPath string
	var upstreamBody []byte
	var authHeader string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		authHeader = r.Header.Get("Authorization")
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl_1","object":"chat.completion","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"Hi!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gpt-4o-mini",
		"max_tokens":256,
		"messages":[{"role":"user","content":"Say hi"}],
		"tools":[{"name":"get_weather","description":"weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]
	}`)
	var request dto.ClaudeRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-claude-to-chat-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 73)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-4o-mini")

	info := relaycommon.GenRelayInfoClaude(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := ClaudeHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Equal(t, "/v1/chat/completions", upstreamPath)
	require.Equal(t, "Bearer test-key", authHeader)
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.Equal(t, "gpt-4o-mini", sent["model"])
	messages, ok := sent["messages"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, messages)
	tools, ok := sent["tools"].([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)

	var response dto.ClaudeResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "message", response.Type)
	require.Equal(t, "assistant", response.Role)
	require.Equal(t, "end_turn", response.StopReason)
	require.NotNil(t, response.Usage)
	require.Equal(t, 9, response.Usage.InputTokens)
	require.Equal(t, 2, response.Usage.OutputTokens)
	require.NotEmpty(t, response.Content)
	require.Equal(t, "Hi!", response.Content[0].GetText())
}

func TestClaudeHelperStreamsMessagesFromOpenAIChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 74)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi!"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gpt-4o-mini",
		"max_tokens":256,
		"stream":true,
		"messages":[{"role":"user","content":"Say hi"}]
	}`)
	var request dto.ClaudeRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-claude-to-chat-stream-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 74)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-4o-mini")

	info := relaycommon.GenRelayInfoClaude(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := ClaudeHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, "event: message_start")
	require.Contains(t, output, "event: content_block_start")
	require.Contains(t, output, `"text":"Hi!"`)
	require.Contains(t, output, "event: content_block_stop")
	require.Contains(t, output, "event: message_delta")
	require.Contains(t, output, `"stop_reason":"end_turn"`)
	require.Contains(t, output, "event: message_stop")
}

func TestResponsesHelperRestoresCustomToolCallFromClaudeChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 75)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/messages", r.URL.Path)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_patch","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"tool_use","id":"toolu_patch","name":"apply_patch","input":{"input":"*** Begin Patch\n*** End Patch"}}],"stop_reason":"tool_use","usage":{"input_tokens":20,"output_tokens":8}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"claude-sonnet-4-5",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"patch it"}]}],
		"tools":[{"type":"custom","name":"apply_patch","description":"apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.*/"}}],
		"stream":false
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 75)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := &relaycommon.RelayInfo{
		Request:         &request,
		RelayMode:       relayconstant.RelayModeResponses,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RequestURLPath:  "/v1/responses",
		OriginModelName: "claude-sonnet-4-5",
		UserId:          1,
		StartTime:       time.Now(),
	}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	var sent struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"input_schema"`
		} `json:"tools"`
	}
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.Len(t, sent.Tools, 1)
	require.Equal(t, "apply_patch", sent.Tools[0].Name)
	require.Contains(t, sent.Tools[0].InputSchema["properties"], "input")

	var response struct {
		Status string `json:"status"`
		Output []struct {
			Type   string `json:"type"`
			CallId string `json:"call_id"`
			Name   string `json:"name"`
			Input  string `json:"input"`
		} `json:"output"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "completed", response.Status)
	require.NotEmpty(t, response.Output)
	require.Equal(t, "custom_tool_call", response.Output[0].Type)
	require.Equal(t, "apply_patch", response.Output[0].Name)
	require.Equal(t, "*** Begin Patch\n*** End Patch", response.Output[0].Input)
}

func TestResponsesHelperStreamsCustomToolCallFromClaudeChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 76)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	events := []string{
		`{"type":"message_start","message":{"id":"msg_patch","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":20,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_patch","name":"apply_patch","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"input\":\"*** Begin Patch\\n*** End Patch\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":8}}`,
		`{"type":"message_stop"}`,
	}
	var sse strings.Builder
	for _, event := range events {
		var parsed struct {
			Type string `json:"type"`
		}
		require.NoError(t, common.UnmarshalJsonStr(event, &parsed))
		sse.WriteString("event: " + parsed.Type + "\ndata: " + event + "\n\n")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/messages", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse.String())
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"claude-sonnet-4-5",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"patch it"}]}],
		"tools":[{"type":"custom","name":"apply_patch","description":"apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.*/"}}],
		"stream":true
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 76)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := &relaycommon.RelayInfo{
		Request:         &request,
		RelayMode:       relayconstant.RelayModeResponses,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RequestURLPath:  "/v1/responses",
		OriginModelName: "claude-sonnet-4-5",
		UserId:          1,
		IsStream:        true,
		DisablePing:     true,
		StartTime:       time.Now(),
	}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, `"type":"custom_tool_call"`)
	require.Contains(t, output, `"name":"apply_patch"`)
	require.Contains(t, output, "*** Begin Patch")
	require.Contains(t, output, "event: response.completed")
}

func TestClaudeHelperStreamsMessagesThroughResponsesPolicy(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 77)
	oldPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled:       true,
		AllChannels:   true,
		ModelPatterns: []string{"^gpt-5"},
	}
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = oldPolicy
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/responses", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\",\"model\":\"gpt-5\"}}\n\n")
		_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Hi!\"}\n\n")
		_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"model\":\"gpt-5\",\"output\":[],\"usage\":{\"input_tokens\":9,\"output_tokens\":2,\"total_tokens\":11}}}\n\n")
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gpt-5",
		"max_tokens":256,
		"stream":true,
		"messages":[{"role":"user","content":"Say hi"}]
	}`)
	var request dto.ClaudeRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-claude-via-responses-stream-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 77)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-5")

	info := relaycommon.GenRelayInfoClaude(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := ClaudeHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, "event: message_start")
	require.Contains(t, output, "event: content_block_start")
	require.Contains(t, output, `"text":"Hi!"`)
	require.Contains(t, output, "event: message_delta")
	require.Contains(t, output, `"stop_reason":"end_turn"`)
	require.Contains(t, output, "event: message_stop")
}

func TestClaudeHelperStreamsToolUseFromOpenAIChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 78)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":\"Paris\"}"}}]},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gpt-4o-mini",
		"max_tokens":256,
		"stream":true,
		"messages":[{"role":"user","content":"What is the weather in Paris?"}],
		"tools":[{"name":"get_weather","description":"weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]
	}`)
	var request dto.ClaudeRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-claude-tool-stream-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 78)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-4o-mini")

	info := relaycommon.GenRelayInfoClaude(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := ClaudeHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, `"type":"tool_use"`)
	require.Contains(t, output, `"name":"get_weather"`)
	require.Contains(t, output, `"type":"input_json_delta"`)
	require.Contains(t, output, "city")
	require.Contains(t, output, `"stop_reason":"tool_use"`)
	require.Contains(t, output, "event: message_stop")
}

func TestResponsesHelperClaudeChannelIgnoresPassThrough(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 79)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = true
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	var upstreamPath string
	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_123","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"Hi!"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":2}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"claude-sonnet-4-5",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Say hi"}]}],
		"stream":false
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 79)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := &relaycommon.RelayInfo{
		Request:         &request,
		RelayMode:       relayconstant.RelayModeResponses,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RequestURLPath:  "/v1/responses",
		OriginModelName: "claude-sonnet-4-5",
		UserId:          1,
		StartTime:       time.Now(),
	}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Equal(t, "/v1/messages", upstreamPath)
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.NotContains(t, sent, "input")
	require.NotEmpty(t, sent["messages"])
	require.Contains(t, recorder.Body.String(), `"object":"response"`)
}

func TestResponsesHelperRoutesResponsesToGeminiChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeGemini, 81)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	var upstreamPath string
	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"Hello from Gemini"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"totalTokenCount":14}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gemini-2.5-flash",
		"instructions":"You are Codex.",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Say hi"}]}],
		"stream":false
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 81)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gemini-2.5-flash")

	info := &relaycommon.RelayInfo{
		Request:         &request,
		RelayMode:       relayconstant.RelayModeResponses,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RequestURLPath:  "/v1/responses",
		OriginModelName: "gemini-2.5-flash",
		UserId:          1,
		StartTime:       time.Now(),
	}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Contains(t, upstreamPath, ":generateContent")
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.Contains(t, sent, "contents")
	require.NotContains(t, sent, "input")
	require.NotContains(t, sent, "messages")

	var response struct {
		Object string `json:"object"`
		Status string `json:"status"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "response", response.Object)
	require.Equal(t, "completed", response.Status)
	require.NotEmpty(t, response.Output)
	require.Equal(t, 10, response.Usage.InputTokens)
	require.Equal(t, 4, response.Usage.OutputTokens)
}

func TestResponsesHelperStreamsResponsesToGeminiChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeGemini, 82)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.URL.Path, ":streamGenerateContent")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Hello "}]},"index":0}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"from Gemini"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"totalTokenCount":14}}`+"\n\n")
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gemini-2.5-flash",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Say hi"}]}],
		"stream":true
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 82)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gemini-2.5-flash")

	info := &relaycommon.RelayInfo{
		Request:         &request,
		RelayMode:       relayconstant.RelayModeResponses,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RequestURLPath:  "/v1/responses",
		OriginModelName: "gemini-2.5-flash",
		UserId:          1,
		IsStream:        true,
		DisablePing:     true,
		StartTime:       time.Now(),
	}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, "event: response.created")
	require.Contains(t, output, "event: response.output_text.delta")
	require.Contains(t, output, "Hello ")
	require.Contains(t, output, "from Gemini")
	require.Contains(t, output, "event: response.completed")
}

func TestGeminiHelperRoutesGeminiToClaudeChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 83)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	var upstreamPath string
	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_123","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"Hi from Claude"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":3}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"systemInstruction":{"parts":[{"text":"Be concise."}]},
		"contents":[{"role":"user","parts":[{"text":"Say hi"}]}]
	}`)
	var request dto.GeminiChatRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/claude-sonnet-4-5:generateContent", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-gemini-to-claude-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 83)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := relaycommon.GenRelayInfoGemini(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := GeminiHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Equal(t, "/v1/messages", upstreamPath)
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.NotEmpty(t, sent["system"])
	require.NotEmpty(t, sent["messages"])
	require.NotContains(t, sent, "contents")

	var response dto.GeminiChatResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotEmpty(t, response.Candidates)
	require.Contains(t, recorder.Body.String(), `"text":"Hi from Claude"`)
}

func TestGeminiHelperStreamsGeminiToClaudeChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 84)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	events := []string{
		`{"type":"message_start","message":{"id":"msg_123","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":12,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi from Claude"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
		`{"type":"message_stop"}`,
	}
	var sse strings.Builder
	for _, event := range events {
		var parsed struct {
			Type string `json:"type"`
		}
		require.NoError(t, common.UnmarshalJsonStr(event, &parsed))
		sse.WriteString("event: " + parsed.Type + "\ndata: " + event + "\n\n")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/messages", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse.String())
	}))
	defer upstream.Close()

	rawBody := []byte(`{"contents":[{"role":"user","parts":[{"text":"Say hi"}]}]}`)
	var request dto.GeminiChatRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/claude-sonnet-4-5:streamGenerateContent?alt=sse", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-gemini-to-claude-stream-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 84)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := relaycommon.GenRelayInfoGemini(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := GeminiHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, "data: ")
	require.Contains(t, output, "Hi from Claude")
	require.Contains(t, output, "STOP")
}

func TestTextHelperStreamsChatThroughResponsesPolicy(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 85)
	oldPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled:       true,
		AllChannels:   true,
		ModelPatterns: []string{"^gpt-5"},
	}
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = oldPolicy
	})

	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/responses", r.URL.Path)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\",\"model\":\"gpt-5\"}}\n\n")
		_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Hi!\"}\n\n")
		_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"model\":\"gpt-5\",\"output\":[],\"usage\":{\"input_tokens\":9,\"output_tokens\":2,\"total_tokens\":11}}}\n\n")
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gpt-5",
		"stream":true,
		"messages":[{"role":"user","content":"Say hi"}]
	}`)
	var request dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-chat-via-responses-stream-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 85)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-5")

	info := relaycommon.GenRelayInfoOpenAI(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := TextHelper(ctx, info)
	require.Nil(t, relayErr)

	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.Contains(t, sent, "input")
	require.NotContains(t, sent, "messages")
	output := recorder.Body.String()
	require.Contains(t, output, `"content":"Hi!"`)
	require.Contains(t, output, "[DONE]")
}

func TestTextHelperRoutesNonStreamChatThroughResponsesPolicy(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 86)
	oldPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled:       true,
		AllChannels:   true,
		ModelPatterns: []string{"^gpt-5"},
	}
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = oldPolicy
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/responses", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hi there!","annotations":[]}]}],"usage":{"input_tokens":9,"output_tokens":2,"total_tokens":11}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"Say hi"}]}`)
	var request dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-chat-via-responses-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 86)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-5")

	info := relaycommon.GenRelayInfoOpenAI(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := TextHelper(ctx, info)
	require.Nil(t, relayErr)

	var response dto.OpenAITextResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotEmpty(t, response.Choices)
	require.Equal(t, "Hi there!", response.Choices[0].Message.StringContent())
	require.Equal(t, "stop", response.Choices[0].FinishReason)
	require.Equal(t, 9, response.Usage.PromptTokens)
	require.Equal(t, 2, response.Usage.CompletionTokens)
}

func TestTextHelperRoutesChatToClaudeChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeAnthropic, 87)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	var upstreamPath string
	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"Hi from Claude"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":3}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"claude-sonnet-4-5",
		"messages":[{"role":"system","content":"Be concise."},{"role":"user","content":"Say hi"}],
		"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{}}}}]
	}`)
	var request dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-chat-to-claude-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 87)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")

	info := relaycommon.GenRelayInfoOpenAI(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := TextHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Equal(t, "/v1/messages", upstreamPath)
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.NotEmpty(t, sent["system"])
	require.NotEmpty(t, sent["messages"])
	require.NotNil(t, sent["max_tokens"])
	require.NotContains(t, sent, "messages.0.role")
	var response dto.OpenAITextResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotEmpty(t, response.Choices)
	require.Equal(t, "Hi from Claude", response.Choices[0].Message.StringContent())
}

func TestClaudeHelperRoutesMessagesToGeminiChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeGemini, 88)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	var upstreamPath string
	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"Hello from Gemini"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"totalTokenCount":14}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gemini-2.5-flash",
		"max_tokens":256,
		"messages":[{"role":"user","content":"Say hi"}]
	}`)
	var request dto.ClaudeRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-claude-to-gemini-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 88)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gemini-2.5-flash")

	info := relaycommon.GenRelayInfoClaude(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := ClaudeHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Contains(t, upstreamPath, ":generateContent")
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.Contains(t, sent, "contents")
	require.NotContains(t, sent, "messages")

	var response dto.ClaudeResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotEmpty(t, response.Content)
	require.Equal(t, "Hello from Gemini", response.Content[0].GetText())
}

func TestClaudeHelperStreamsMessagesFromGeminiChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeGemini, 89)
	originalPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = originalPassThrough
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.URL.Path, ":streamGenerateContent")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Hello "}]},"index":0}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"from Gemini"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"totalTokenCount":14}}`+"\n\n")
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"gemini-2.5-flash",
		"max_tokens":256,
		"stream":true,
		"messages":[{"role":"user","content":"Say hi"}]
	}`)
	var request dto.ClaudeRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-claude-to-gemini-stream-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 89)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gemini-2.5-flash")

	info := relaycommon.GenRelayInfoClaude(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := ClaudeHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, "event: message_start")
	require.Contains(t, output, "event: content_block_delta")
	require.Contains(t, output, "Hello ")
	require.Contains(t, output, "from Gemini")
	require.Contains(t, output, "event: message_delta")
	require.Contains(t, output, "event: message_stop")
}

func TestGeminiHelperRoutesGeminiToOpenAIChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 90)

	var upstreamPath string
	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		upstreamBody = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl_1","object":"chat.completion","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"Hello from GPT"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{"contents":[{"role":"user","parts":[{"text":"Say hi"}]}]}`)
	var request dto.GeminiChatRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gpt-4o-mini:generateContent", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-gemini-to-openai-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 90)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-4o-mini")

	info := relaycommon.GenRelayInfoGemini(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := GeminiHelper(ctx, info)
	require.Nil(t, relayErr)

	require.Equal(t, "/v1/chat/completions", upstreamPath)
	var sent map[string]any
	require.NoError(t, common.Unmarshal(upstreamBody, &sent))
	require.Contains(t, sent, "messages")
	require.NotContains(t, sent, "contents")

	var response dto.GeminiChatResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotEmpty(t, response.Candidates)
	require.Contains(t, recorder.Body.String(), `"text":"Hello from GPT"`)
}

func TestGeminiHelperStreamsGeminiFromOpenAIChannel(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeOpenAI, 91)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello "},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"content":"from GPT"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	rawBody := []byte(`{"contents":[{"role":"user","parts":[{"text":"Say hi"}]}]}`)
	var request dto.GeminiChatRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gpt-4o-mini:streamGenerateContent?alt=sse", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-gemini-from-openai-stream-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 91)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "gpt-4o-mini")

	info := relaycommon.GenRelayInfoGemini(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := GeminiHelper(ctx, info)
	require.Nil(t, relayErr)

	output := recorder.Body.String()
	require.Contains(t, output, "data: ")
	require.Contains(t, output, "Hello ")
	require.Contains(t, output, "from GPT")
	require.Contains(t, output, "STOP")
	require.Contains(t, output, "candidatesTokenCount")
}

func TestResponsesChatChannelRestoresCustomToolViaRelayKit(t *testing.T) {
	setupCrossProtocolTestDB(t, constant.ChannelTypeResponsesChat, 92)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl_1","object":"chat.completion","created":1,"model":"GLM5.1","choices":[{"index":0,"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_patch","type":"function","function":{"name":"apply_patch","arguments":"{\"input\":\"*** Begin Patch\\n*** End Patch\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`)
	}))
	defer upstream.Close()

	rawBody := []byte(`{
		"model":"GLM5.1",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"patch it"}]}],
		"tools":[{"type":"custom","name":"apply_patch","description":"apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.*/"}}],
		"stream":false
	}`)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(rawBody, &request))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(rawBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(common.RequestIdKey, "cross-protocol-responses-chat-custom-tool-1")
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeResponsesChat)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 92)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "GLM5.1")

	info := relaycommon.GenRelayInfoResponses(ctx, &request)
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	relayErr := ResponsesHelper(ctx, info)
	require.Nil(t, relayErr)

	var response struct {
		Status string `json:"status"`
		Output []struct {
			Type   string `json:"type"`
			CallId string `json:"call_id"`
			Name   string `json:"name"`
			Input  string `json:"input"`
		} `json:"output"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "completed", response.Status)
	require.NotEmpty(t, response.Output)
	require.Equal(t, "custom_tool_call", response.Output[0].Type)
	require.Equal(t, "apply_patch", response.Output[0].Name)
	require.Equal(t, "*** Begin Patch\n*** End Patch", response.Output[0].Input)
}
