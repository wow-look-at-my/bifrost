package openrouter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"

	"github.com/maximhq/bifrost/core/schemas"
)

// On a call that ran on the caller's own provider key, OpenRouter reports its fee as the cost and
// the provider's charge in cost_details. On its own key, both fields hold the same amount.
func TestCostIncludesTheProviderCharge(t *testing.T) {
	for name, tc := range map[string]struct {
		cost string
		want float64
	}{
		"own key without a fee": {`"cost":0,"is_byok":true,"cost_details":{"upstream_inference_cost":0.25}`, 0.25},
		"own key with a fee":    {`"cost":0.5,"is_byok":true,"cost_details":{"upstream_inference_cost":0.25}`, 0.75},
		"OpenRouter's key":      {`"cost":0.25,"is_byok":false,"cost_details":{"upstream_inference_cost":0.25}`, 0.25},
		"no charge given":       {`"cost":0.25,"is_byok":true,"cost_details":{"upstream_inference_cost":null}`, 0.25},
	} {
		t.Run(name, func(t *testing.T) {
			chatUsage := `"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12,` + tc.cost + `}`
			responsesBody := `{"id":"r","object":"response","created_at":1,"model":"m","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12,` + tc.cost + `}}`

			t.Run("chat", func(t *testing.T) {
				provider := providerReplying(t, "application/json", `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],`+chatUsage+`}`)
				response, bifrostErr := provider.ChatCompletion(testContext(), testKey, chatRequest())
				require.Nil(t, bifrostErr)
				assertCost(t, tc.want, response.Usage.Cost)
			})
			t.Run("chat stream", func(t *testing.T) {
				provider := providerReplying(t, "text/event-stream",
					`data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`+"\n\n"+
						`data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[],`+chatUsage+"}\n\ndata: [DONE]\n\n")
				stream, bifrostErr := provider.ChatCompletionStream(testContext(), passPostHook, nil, testKey, chatRequest())
				require.Nil(t, bifrostErr)
				var cost *schemas.BifrostCost
				for chunk := range stream {
					require.Nil(t, chunk.BifrostError)
					if r := chunk.BifrostChatResponse; r != nil && r.Usage != nil {
						cost = r.Usage.Cost
					}
				}
				assertCost(t, tc.want, cost)
			})
			t.Run("responses", func(t *testing.T) {
				provider := providerReplying(t, "application/json", responsesBody)
				response, bifrostErr := provider.Responses(testContext(), testKey, responsesRequest())
				require.Nil(t, bifrostErr)
				assertCost(t, tc.want, response.Usage.Cost)
			})
			t.Run("responses stream", func(t *testing.T) {
				provider := providerReplying(t, "text/event-stream",
					`data: {"type":"response.completed","sequence_number":1,"response":`+responsesBody+"}\n\n")
				stream, bifrostErr := provider.ResponsesStream(testContext(), passPostHook, nil, testKey, responsesRequest())
				require.Nil(t, bifrostErr)
				var cost *schemas.BifrostCost
				for chunk := range stream {
					require.Nil(t, chunk.BifrostError)
					if r := chunk.BifrostResponsesStreamResponse; r != nil && r.Response != nil && r.Response.Usage != nil {
						cost = r.Response.Usage.Cost
					}
				}
				assertCost(t, tc.want, cost)
			})
		})
	}
}

var testKey = schemas.Key{Value: schemas.SecretVar{Val: "test-key"}}

type discardLogger struct{}

func (discardLogger) Debug(string, ...any)                   {}
func (discardLogger) Info(string, ...any)                    {}
func (discardLogger) Warn(string, ...any)                    {}
func (discardLogger) Error(string, ...any)                   {}
func (discardLogger) Fatal(string, ...any)                   {}
func (discardLogger) SetLevel(schemas.LogLevel)              {}
func (discardLogger) SetOutputType(schemas.LoggerOutputType) {}
func (discardLogger) LogHTTPRequest(schemas.LogLevel, string) schemas.LogEventBuilder {
	return schemas.NoopLogEvent
}

func assertCost(t *testing.T, want float64, cost *schemas.BifrostCost) {
	t.Helper()
	require.NotNil(t, cost)
	assert.Equal(t, want, cost.TotalCost)
}

func testContext() *schemas.BifrostContext {
	return schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
}

func passPostHook(_ *schemas.BifrostContext, result *schemas.BifrostResponse, bifrostErr *schemas.BifrostError) (*schemas.BifrostResponse, *schemas.BifrostError) {
	return result, bifrostErr
}

func providerReplying(t *testing.T, contentType, body string) *OpenRouterProvider {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	client := &fasthttp.Client{}
	return &OpenRouterProvider{
		client:          client,
		streamingClient: client,
		networkConfig:   schemas.NetworkConfig{BaseURL: server.URL},
		logger:          discardLogger{},
	}
}

func chatRequest() *schemas.BifrostChatRequest {
	return &schemas.BifrostChatRequest{Provider: schemas.OpenRouter, Model: "m", Input: []schemas.ChatMessage{{
		Role:    schemas.ChatMessageRoleUser,
		Content: &schemas.ChatMessageContent{ContentStr: schemas.Ptr("hi")},
	}}}
}

func responsesRequest() *schemas.BifrostResponsesRequest {
	return &schemas.BifrostResponsesRequest{Provider: schemas.OpenRouter, Model: "m", Input: []schemas.ResponsesMessage{{
		Type:    schemas.Ptr(schemas.ResponsesMessageTypeMessage),
		Role:    schemas.Ptr(schemas.ResponsesInputMessageRoleUser),
		Content: &schemas.ResponsesMessageContent{ContentStr: schemas.Ptr("hi")},
	}}}
}
