package relay

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type keepCapturedRequest struct {
	path    string
	headers http.Header
	body    string
	err     error
}

// newKeepUpstream 起一个按路径回包的假上游，并记录收到的路径、header 和原始 body。
func newKeepUpstream(t *testing.T, captured chan<- keepCapturedRequest) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		captured <- keepCapturedRequest{path: r.URL.Path, headers: r.Header.Clone(), body: string(raw), err: err}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/messages":
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"real-model","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
		default:
			_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","model":"real-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		}
	}))
}

// setupKeepRelayDB 与 TestClaudeHelperResponsesChatDeepSeekThinking 相同的内存库隔离方式。
func setupKeepRelayDB(t *testing.T) {
	t.Helper()
	service.InitHttpClient()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Token{}, &model.Log{}))

	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldLogging, oldRedis := common.LogConsumeEnabled, common.RedisEnabled
	oldBatch := common.BatchUpdateEnabled
	model.DB, model.LOG_DB = db, db
	common.LogConsumeEnabled, common.RedisEnabled, common.BatchUpdateEnabled = true, false, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.LogConsumeEnabled, common.RedisEnabled, common.BatchUpdateEnabled = oldLogging, oldRedis, oldBatch
	})
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "test"}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 100, Type: constant.ChannelTypeKeep}).Error)
}

// newKeepContext 构造一个 Keep 渠道的请求上下文：渠道类型 100、模型映射 alias -> real-model。
func newKeepContext(t *testing.T, upstream *httptest.Server, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Request.Header.Set("User-Agent", "claude-cli/2.1.358")
	ctx.Set(common.RequestIdKey, "keep-test-"+path)
	ctx.Set("id", 1)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeKeep)
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 100)
	common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(ctx, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "alias")
	common.SetContextKey(ctx, constant.ContextKeyChannelModelMapping, `{"alias":"real-model"}`)
	return ctx, recorder
}

func initKeepInfo(info *relaycommon.RelayInfo) {
	info.UserId = 1
	info.StartTime = time.Now()
	info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
}

// TestKeepMessagesPassThrough 核对 Messages 请求打到上游同名端点，body 只改 model，
// thinking / output_config 等全部原样，鉴权头按 Anthropic 风格补齐。
func TestKeepMessagesPassThrough(t *testing.T) {
	setupKeepRelayDB(t)
	captured := make(chan keepCapturedRequest, 1)
	upstream := newKeepUpstream(t, captured)
	t.Cleanup(upstream.Close)

	// 客户端原始字节：带 thinking、带未知扩展字段、带非默认空白，用来证明透传是字节级的。
	clientBody := `{"model":"alias","max_tokens":128,"thinking":{"type":"enabled","budget_tokens":64},"output_config":{"effort":"low"},"vendor_ext":{"a":1},"messages":[{"role":"user","content":"hi"}]}`
	var request dto.ClaudeRequest
	require.NoError(t, common.UnmarshalJsonStr(clientBody, &request))
	ctx, recorder := newKeepContext(t, upstream, "/v1/messages?beta=true", clientBody)
	info := relaycommon.GenRelayInfoClaude(ctx, &request)
	initKeepInfo(info)

	require.Nil(t, ClaudeHelper(ctx, info))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, constant.APITypeKeep, info.ApiType, "由生产入口初始化路由，Keep 渠道必须映射到自己的适配器")

	sent := <-captured
	require.NoError(t, sent.err)
	require.Equal(t, "/v1/messages", sent.path)
	require.Equal(t, "Bearer test-key", sent.headers.Get("Authorization"))
	require.Equal(t, "test-key", sent.headers.Get("x-api-key"))
	require.NotEmpty(t, sent.headers.Get("anthropic-version"))
	require.Equal(t,
		`{"model":"real-model","max_tokens":128,"thinking":{"type":"enabled","budget_tokens":64},"output_config":{"effort":"low"},"vendor_ext":{"a":1},"messages":[{"role":"user","content":"hi"}]}`,
		sent.body, "除 model 外必须逐字节一致：没有注入 thinking 开关、没有剥 vendor_ext、没有改 output_config")
}

// TestKeepChatPassThrough 核对 Chat 请求打到 /v1/chat/completions，
// 宿主侧的 reasoning_effort none->high 改写在透传路径不生效。
func TestKeepChatPassThrough(t *testing.T) {
	setupKeepRelayDB(t)
	captured := make(chan keepCapturedRequest, 1)
	upstream := newKeepUpstream(t, captured)
	t.Cleanup(upstream.Close)

	clientBody := `{"model":"alias","reasoning_effort":"none","enable_thinking":true,"stream":false,"messages":[{"role":"user","content":"hi"}]}`
	var request dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(clientBody, &request))
	ctx, recorder := newKeepContext(t, upstream, "/v1/chat/completions", clientBody)
	info := relaycommon.GenRelayInfoOpenAI(ctx, &request)
	initKeepInfo(info)

	require.Nil(t, TextHelper(ctx, info))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, constant.APITypeKeep, info.ApiType)

	sent := <-captured
	require.NoError(t, sent.err)
	require.Equal(t, "/v1/chat/completions", sent.path)
	require.Equal(t, "Bearer test-key", sent.headers.Get("Authorization"))
	require.Equal(t,
		`{"model":"real-model","reasoning_effort":"none","enable_thinking":true,"stream":false,"messages":[{"role":"user","content":"hi"}]}`,
		sent.body, "reasoning_effort 必须保持 none，enable_thinking 必须保留")
}
