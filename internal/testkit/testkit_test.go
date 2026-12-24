package testkit

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestHelpers(t *testing.T) {
	t.Run("memory store", func(t *testing.T) {
		s := NewMemoryStore(t)
		require.NotNil(t, s)
	})

	t.Run("fake tool gateway", func(t *testing.T) {
		gw := NewFakeToolGateway()
		gw.Results["ping"] = "pong"
		got, err := gw.Invoke(context.Background(), "ping", map[string]any{"x": 1})
		require.NoError(t, err)
		require.Equal(t, "pong", got)
		require.Len(t, gw.Calls(), 1)
		require.Equal(t, "ping", gw.Calls()[0].Tool)

		_, err = gw.Invoke(context.Background(), "unknown", nil)
		require.Error(t, err)
	})

	t.Run("fake credential resolver", func(t *testing.T) {
		r := FakeCredentialResolver{Creds: map[string]string{"acct-1": "fake-token"}}
		tok, err := r.Resolve(context.Background(), "acct-1")
		require.NoError(t, err)
		require.Equal(t, "fake-token", tok)

		_, err = r.Resolve(context.Background(), "missing")
		require.ErrorIs(t, err, ErrUnknownAccountRef)
	})

	t.Run("clock and ids", func(t *testing.T) {
		clk := NewClock(time.Time{})
		t0 := clk.Now()
		t1 := clk.Advance(5 * time.Minute)
		require.Equal(t, 5*time.Minute, t1.Sub(t0))

		ids := NewIDs("exec")
		require.Equal(t, "exec-0001", ids.Next())
		require.Equal(t, "exec-0002", ids.Next())
	})

	t.Run("golden", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "sample.golden")
		require.NoError(t, os.WriteFile(p, []byte("line1\r\nline2\r\n"), 0o600))
		Golden(t, p, "line1\nline2\n")
	})

	t.Run("fake llm", func(t *testing.T) {
		srv := FakeLLM(t, "ok")
		resp, err := http.Get(srv.URL)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	})
}
