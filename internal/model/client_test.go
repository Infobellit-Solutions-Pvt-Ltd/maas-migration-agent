package model_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/goleak"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/model"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestConfiguration(t *testing.T) {
	t.Parallel()
	for _, cfg := range []model.GroqConfig{
		{Model: "fixture-model"},
		{APIKey: "private-fixture-key"},
		{APIKey: "private-fixture-key", Model: "fixture-model", Timeout: -time.Second},
		{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: "ftp://example.invalid"},
		{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: "https://user:private-fixture-key@example.invalid"},
		{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: "https://example.invalid?key=private-fixture-key"},
		{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: "https://example.invalid#"},
	} {
		if _, err := model.NewGroqChatModel(t.Context(), cfg); err == nil || strings.Contains(err.Error(), "private-fixture-key") {
			t.Fatal("invalid model configuration accepted or credential echoed")
		}
	}
	if _, err := model.NewGroqChatModel(t.Context(), model.GroqConfig{APIKey: "private-fixture-key", Model: "fixture-model"}); err != nil {
		t.Fatal("default endpoint/timeout rejected")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := model.NewGroqChatModel(ctx, model.GroqConfig{APIKey: "private-fixture-key", Model: "fixture-model"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("constructor cancellation=%v", err)
	}
}

func TestChatAndRequestTimeTools(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/openai/v1/chat/completions" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer private-fixture-key" {
			t.Error("incorrect Groq-compatible request")
		}
		var input struct {
			Model string
			Tools []struct {
				Function struct{ Name string }
			}
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != "fixture-model" || len(input.Tools) != 1 || input.Tools[0].Function.Name != "list_inventory" {
			t.Error("missing configured model or request-time tools")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"Inspecting snapshot","tool_calls":[{"id":"call-1","type":"function","function":{"name":"list_inventory","arguments":"{\"kind\":\"vm\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	t.Cleanup(server.Close)
	chat, err := model.NewGroqChatModel(t.Context(), model.GroqConfig{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: server.URL + "/openai/v1"})
	if err != nil || requests.Load() != 0 {
		t.Fatal("construction made a request or failed")
	}
	info := &schema.ToolInfo{Name: "list_inventory", Desc: "Read snapshot", ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{"kind": {Type: schema.String}})}
	out, err := chat.Generate(t.Context(), []*schema.Message{schema.UserMessage("Inspect inventory")}, einomodel.WithTools([]*schema.ToolInfo{info}))
	if err != nil || out.Content != "Inspecting snapshot" || len(out.ToolCalls) != 1 || out.ToolCalls[0].Function.Name != "list_inventory" || out.ResponseMeta == nil || out.ResponseMeta.Usage == nil || out.ResponseMeta.Usage.TotalTokens != 15 || requests.Load() != 1 {
		t.Fatal("complete response or tool call was not adapted")
	}
}

func TestStreamingAndEarlyClose(t *testing.T) {
	t.Parallel()
	for _, earlyClose := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "early close"}[earlyClose], func(t *testing.T) {
			t.Parallel()
			closed := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(closed)
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"}}]}\n\n")
				w.(http.Flusher).Flush()
				if earlyClose {
					<-r.Context().Done()
					return
				}
				_, _ = io.WriteString(w, "data: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1,\"total_tokens\":3}}\n\ndata: [DONE]\n\n")
			}))
			t.Cleanup(server.Close)
			chat, err := model.NewGroqChatModel(t.Context(), model.GroqConfig{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: server.URL, Timeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reader, err := chat.Stream(ctx, []*schema.Message{schema.UserMessage("hello")})
			if err != nil {
				t.Fatal("stream initialization failed")
			}
			closeReader := sync.OnceFunc(reader.Close)
			defer closeReader()
			var content strings.Builder
			var tokens int
			for {
				message, err := reader.Recv()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal("stream receive failed")
				}
				content.WriteString(message.Content)
				if message.ResponseMeta != nil && message.ResponseMeta.Usage != nil {
					tokens = message.ResponseMeta.Usage.TotalTokens
				}
				if earlyClose {
					cancel()
					closeReader()
					break
				}
			}
			if content.String() != "hello" || (!earlyClose && tokens != 3) {
				t.Fatal("stream content or usage lost")
			}
			select {
			case <-closed:
			case <-time.After(2 * time.Second):
				t.Fatal("stream reader did not close its HTTP connection")
			}
		})
	}
}

func TestCancellationTimeoutAndProviderErrors(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":{"message":"fixture rejection","type":"fixture"}}`)
			}))
			t.Cleanup(server.Close)
			chat, err := model.NewGroqChatModel(t.Context(), model.GroqConfig{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := chat.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")}); err == nil || requests.Load() != 1 {
				t.Fatal("provider error lost or request retried")
			}
		})
	}
	t.Run("cancellation and timeout", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		t.Cleanup(server.Close)
		chat, err := model.NewGroqChatModel(t.Context(), model.GroqConfig{APIKey: "private-fixture-key", Model: "fixture-model", BaseURL: server.URL, Timeout: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := chat.Generate(ctx, []*schema.Message{schema.UserMessage("hello")}); !errors.Is(err, context.Canceled) {
			t.Fatal("model lost cancellation")
		}
		if _, err := chat.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("model lost request timeout")
		}
	})
}
