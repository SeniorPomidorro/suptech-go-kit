package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/apis/llm"
	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

const apiKey = "fixture-llm-key"

func serveClient(t *testing.T, handler http.HandlerFunc) *llm.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := llm.NewClient(llm.WithBaseURL(srv.URL+"/litellm/v1/"), llm.WithAPIKey(apiKey))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func TestClient_NewClient_RejectsUnsafeConfiguration(t *testing.T) {
	t.Parallel()
	for name, opts := range map[string][]llm.Option{
		"missing_url":  {llm.WithAPIKey(apiKey)},
		"remote_http":  {llm.WithBaseURL("http://gateway.example.invalid/v1"), llm.WithAPIKey(apiKey)},
		"userinfo":     {llm.WithBaseURL("https://user:pass@gateway.example.invalid/v1"), llm.WithAPIKey(apiKey)},
		"query":        {llm.WithBaseURL("https://gateway.example.invalid/v1?key=x"), llm.WithAPIKey(apiKey)},
		"missing_key":  {llm.WithBaseURL("https://gateway.example.invalid/v1")},
		"header_split": {llm.WithBaseURL("https://gateway.example.invalid/v1"), llm.WithAPIKey(apiKey + "\r\nInjected: true")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if c, err := llm.NewClient(opts...); c != nil || err == nil {
				t.Fatal("expected the configuration to be rejected")
			}
		})
	}
}

func TestClient_CreateChatCompletion(t *testing.T) {
	t.Parallel()
	temperature := 0.2
	client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/litellm/v1/chat/completions" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+apiKey {
			t.Errorf("unexpected authorization header: %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		want := map[string]any{
			"model":           "qwen-3-5",
			"messages":        []any{map[string]any{"role": "system", "content": "Answer in JSON."}, map[string]any{"role": "user", "content": "Summarize."}},
			"temperature":     0.2,
			"response_format": map[string]any{"type": "json_object"},
		}
		if !reflect.DeepEqual(body, want) {
			t.Errorf("unexpected body:\n got %v\nwant %v", body, want)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cmpl-1","model":"qwen-3-5","choices":[{"index":0,"message":{"role":"assistant","content":"{\"summary\":\"ok\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17}}`))
	})

	got, err := client.CreateChatCompletion(context.Background(), &llm.ChatCompletionRequest{
		Model: "qwen-3-5",
		Messages: []llm.ChatMessage{
			{Role: llm.RoleSystem, Content: "Answer in JSON."},
			{Role: llm.RoleUser, Content: "Summarize."},
		},
		Temperature:    &temperature,
		ResponseFormat: &llm.ResponseFormat{Type: llm.ResponseFormatJSONObject},
	})
	if err != nil {
		t.Fatalf("CreateChatCompletion: %v", err)
	}
	want := &llm.ChatCompletion{
		ID:      "cmpl-1",
		Model:   "qwen-3-5",
		Choices: []llm.ChatChoice{{Index: 0, Message: llm.ChatMessage{Role: llm.RoleAssistant, Content: `{"summary":"ok"}`}, FinishReason: "stop"}},
		Usage:   llm.Usage{PromptTokens: 12, CompletionTokens: 5, TotalTokens: 17},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected completion:\n got %+v\nwant %+v", got, want)
	}
}

func TestClient_CreateChatCompletion_Failures(t *testing.T) {
	t.Parallel()
	valid := &llm.ChatCompletionRequest{Model: "qwen-3-5", Messages: []llm.ChatMessage{{Role: llm.RoleUser, Content: "Summarize."}}}
	for name, tc := range map[string]struct {
		req       *llm.ChatCompletionRequest
		status    int
		body      string
		wantCalls int32
		wantAPI   int
	}{
		// a billed completion is sent once, and the error does not carry the echoed prompt
		"server_error_is_not_retried": {req: valid, status: http.StatusInternalServerError, body: `{"error":"Summarize. failed"}`, wantCalls: 1, wantAPI: http.StatusInternalServerError},
		"rate_limit_is_not_retried":   {req: valid, status: http.StatusTooManyRequests, body: `{}`, wantCalls: 1, wantAPI: http.StatusTooManyRequests},
		"no_choices":                  {req: valid, status: http.StatusOK, body: `{"id":"cmpl-1","choices":[]}`, wantCalls: 1},
		"missing_model":               {req: &llm.ChatCompletionRequest{Messages: valid.Messages}},
		"no_messages":                 {req: &llm.ChatCompletionRequest{Model: "qwen-3-5"}},
		"nil_request":                 {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			client := serveClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})

			got, err := client.CreateChatCompletion(context.Background(), tc.req)
			if got != nil || err == nil {
				t.Fatalf("expected an error, got %+v", got)
			}
			if calls.Load() != tc.wantCalls {
				t.Fatalf("expected %d requests, got %d", tc.wantCalls, calls.Load())
			}
			var apiErr *transport.APIError
			if tc.wantAPI != 0 && (!errors.As(err, &apiErr) || apiErr.StatusCode != tc.wantAPI) {
				t.Fatalf("expected a %d API error, got: %v", tc.wantAPI, err)
			}
			if strings.Contains(err.Error(), "Summarize.") {
				t.Fatalf("error exposes the response body: %v", err)
			}
		})
	}
}
