// Package testkit provides shared test-only helpers for unit, contract, and
// property suites (§46.3). Never import this package from production code.
package testkit

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

var updateGolden = flag.Bool("update-golden", false, "update golden test files")

// NewMemoryStore returns a fresh in-memory store.Store for unit and contract tests.
func NewMemoryStore(t *testing.T) store.Store {
	t.Helper()
	return store.NewMemory()
}

// ToolCall records one invocation against FakeToolGateway.
type ToolCall struct {
	Tool  string
	Input any
}

// FakeToolGateway records tool invocations and returns scripted results without
// calling external integrations.
type FakeToolGateway struct {
	mu      sync.Mutex
	calls   []ToolCall
	Results map[string]any
	Errors  map[string]error
}

// NewFakeToolGateway returns an empty FakeToolGateway.
func NewFakeToolGateway() *FakeToolGateway {
	return &FakeToolGateway{
		Results: map[string]any{},
		Errors:  map[string]error{},
	}
}

// Invoke records the call and returns the scripted result or error for tool.
func (g *FakeToolGateway) Invoke(_ context.Context, tool string, input any) (any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, ToolCall{Tool: tool, Input: input})
	if err, ok := g.Errors[tool]; ok {
		return nil, err
	}
	if res, ok := g.Results[tool]; ok {
		return res, nil
	}
	return nil, fmt.Errorf("fake tool gateway: unexpected tool %q", tool)
}

// Calls returns a snapshot of recorded tool calls.
func (g *FakeToolGateway) Calls() []ToolCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]ToolCall, len(g.calls))
	copy(out, g.calls)
	return out
}

// FakeCredentialResolver returns fixed fake credentials for known account_ref values
// and fails on unknown refs.
type FakeCredentialResolver struct {
	Creds map[string]string
}

// ErrUnknownAccountRef is returned when FakeCredentialResolver cannot resolve an account_ref.
var ErrUnknownAccountRef = errors.New("unknown account_ref")

// Resolve returns the fake credential for accountRef or ErrUnknownAccountRef.
func (r FakeCredentialResolver) Resolve(_ context.Context, accountRef string) (string, error) {
	if cred, ok := r.Creds[accountRef]; ok {
		return cred, nil
	}
	return "", fmt.Errorf("%w: %s", ErrUnknownAccountRef, accountRef)
}

// Golden compares got against the golden file at path using go-cmp (normalizing CRLF).
// Pass -update-golden to overwrite the golden file.
func Golden(t *testing.T, path string, got string) {
	t.Helper()
	gotNorm := strings.ReplaceAll(got, "\r\n", "\n")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create golden dir: %v", err)
		}
		if err := os.WriteFile(path, []byte(gotNorm), 0o600); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	wantNorm := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if diff := cmp.Diff(wantNorm, gotNorm); diff != "" {
		t.Fatalf("golden mismatch (%s) (-want +got):\n%s", path, diff)
	}
}

// Clock provides a deterministic UTC clock for reproducible hashes and timestamps.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// NewClock returns a Clock initialized to start (default 2026-01-01T00:00:00Z).
func NewClock(start time.Time) *Clock {
	if start.IsZero() {
		start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return &Clock{now: start.UTC()}
}

// Now returns the current clock time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock forward by d and returns the new time.
func (c *Clock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

// IDs generates deterministic sequential IDs with a given prefix.
type IDs struct {
	prefix string
	seq    atomic.Int64
}

// NewIDs returns a deterministic ID generator.
func NewIDs(prefix string) *IDs {
	if prefix == "" {
		prefix = "id"
	}
	return &IDs{prefix: prefix}
}

// Next returns the next sequential ID.
func (g *IDs) Next() string {
	return fmt.Sprintf("%s-%04d", g.prefix, g.seq.Add(1))
}

// FakeLLM starts an httptest.Server emulating an OpenAI-compatible chat completions
// endpoint that always responds with reply. The server is closed via t.Cleanup.
func FakeLLM(t *testing.T, reply string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-test",
			"object":  "chat.completion",
			"created": 1767225600,
			"model":   "test-model",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": reply,
				},
				"finish_reason": "stop",
			}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}
