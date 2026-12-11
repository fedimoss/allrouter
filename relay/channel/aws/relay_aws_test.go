package aws

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpus48BedrockPayload(t *testing.T) {
	for _, tt := range []struct {
		region  string
		modelID string
		stream  bool
	}{
		{"us-east-1", "us.anthropic.claude-opus-4-8", false},
		{"eu-west-1", "eu.anthropic.claude-opus-4-8", true},
		{"ap-northeast-1", "apac.anthropic.claude-opus-4-8", false},
		{"ca-central-1", "anthropic.claude-opus-4-8", false},
	} {
		t.Run(tt.region, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			c.Request.Header.Add("anthropic-beta", "first-beta")
			c.Request.Header.Add("anthropic-beta", "second-beta,third-beta")
			info := &relaycommon.RelayInfo{
				OriginModelName: "claude-opus-4-8",
				IsStream:        tt.stream,
				ChannelMeta: &relaycommon.ChannelMeta{
					ApiKey:            "access-key|secret-key|" + tt.region,
					UpstreamModelName: "claude-opus-4-8",
				},
			}
			var request dto.ClaudeRequest
			require.NoError(t, common.UnmarshalJsonStr(`{"model":"claude-opus-4-8","messages":[{"role":"user","content":"hi"}],"max_tokens":128,"safeguards":{"type":"enabled"},"thinking":{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"drop_block"}}}`, &request))
			copy, err := common.DeepCopy(&request)
			require.NoError(t, err)
			adaptor := &Adaptor{}
			converted, err := adaptor.ConvertClaudeRequest(c, info, copy)
			require.NoError(t, err)
			body, err := common.Marshal(converted)
			require.NoError(t, err)
			_, err = doAwsClientRequest(c, info, adaptor, bytes.NewReader(body))
			require.NoError(t, err)
			if tt.stream {
				input := adaptor.AwsReq.(*bedrockruntime.InvokeModelWithResponseStreamInput)
				require.Equal(t, tt.modelID, *input.ModelId)
				body = input.Body
			} else {
				input := adaptor.AwsReq.(*bedrockruntime.InvokeModelInput)
				require.Equal(t, tt.modelID, *input.ModelId)
				body = input.Body
			}
			var payload struct {
				AnthropicBeta []string        `json:"anthropic_beta"`
				Thinking      json.RawMessage `json:"thinking"`
				Safeguards    json.RawMessage `json:"safeguards"`
			}
			require.NoError(t, common.Unmarshal(body, &payload))
			require.Equal(t, []string{"first-beta", "second-beta", "third-beta"}, payload.AnthropicBeta)
			require.JSONEq(t, `{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"drop_block"}}`, string(payload.Thinking))
			require.JSONEq(t, `{"type":"enabled"}`, string(payload.Safeguards))
		})
	}
}

func TestDoAwsClientRequest_AppliesRuntimeHeaderOverrideToAnthropicBeta(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName:           "claude-3-5-sonnet-20240620",
		IsStream:                  false,
		UseRuntimeHeadersOverride: true,
		RuntimeHeadersOverride: map[string]any{
			"anthropic-beta": "computer-use-2025-01-24",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey:            "access-key|secret-key|us-east-1",
			UpstreamModelName: "claude-3-5-sonnet-20240620",
		},
	}

	requestBody := bytes.NewBufferString(`{"messages":[{"role":"user","content":"hello"}],"max_tokens":128}`)
	adaptor := &Adaptor{}

	_, err := doAwsClientRequest(ctx, info, adaptor, requestBody)
	require.NoError(t, err)

	awsReq, ok := adaptor.AwsReq.(*bedrockruntime.InvokeModelInput)
	require.True(t, ok)

	var payload map[string]any
	require.NoError(t, common.Unmarshal(awsReq.Body, &payload))

	anthropicBeta, exists := payload["anthropic_beta"]
	require.True(t, exists)

	values, ok := anthropicBeta.([]any)
	require.True(t, ok)
	require.Equal(t, []any{"computer-use-2025-01-24"}, values)
}
