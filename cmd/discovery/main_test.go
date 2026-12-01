package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

type fakeRunner struct {
	run func(context.Context, string) (discovery.Result, error)
}

func (f fakeRunner) Discover(ctx context.Context, key string) (discovery.Result, error) {
	return f.run(ctx, key)
}
func TestCommand(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		missing bool
		runErr  error
		account int64
		want    int
	}{
		{name: "success", account: 12, want: 0},
		{name: "partial", account: 12, runErr: discovery.ErrAnalysis, want: 1},
		{name: "rejected key", runErr: integrations.ErrAPIKeyInvalid, want: 1},
		{name: "unsafe error", runErr: errors.New("do-not-print-secret"), want: 1},
		{name: "missing env", missing: true, want: 2},
		{name: "bad timeout", args: []string{"-timeout", "0"}, want: 2},
		{name: "bad provider timeout", args: []string{"-provider-timeout", "-1s"}, want: 2},
		{name: "bad model budget", args: []string{"-max-model-calls", "101"}, want: 2},
		{name: "bad tools", args: []string{"-max-tool-calls", "0"}, want: 2},
		{name: "bad tokens", args: []string{"-max-tokens", "0"}, want: 2},
		{name: "bad input", args: []string{"-max-input-bytes", "1"}, want: 2},
		{name: "unknown secret flag", args: []string{"-api-key=do-not-print-secret"}, want: 2},
		{name: "positional", args: []string{"do-not-print-secret"}, want: 2},
		{name: "help", args: []string{"-h"}, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "result.json")
			var out, diagnostic bytes.Buffer
			calls, closed := 0, false
			cmd := command{getenv: func(string) string {
				if tt.missing {
					return ""
				}
				return "do-not-print-secret"
			}, stdout: &out, stderr: &diagnostic, newRunner: func(ctx context.Context, cfg config) (discoverer, func(), error) {
				calls++
				if cfg.timeout != 10*time.Minute || cfg.providerTimeout != 30*time.Second || cfg.mode != "autonomous" {
					t.Fatal("wrong defaults")
				}
				if cfg.apiKey != "do-not-print-secret" {
					t.Fatal("configuration not passed")
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("missing deadline")
				}
				return fakeRunner{func(_ context.Context, key string) (discovery.Result, error) {
					if key != cfg.apiKey {
						t.Fatal("wrong key")
					}
					return discovery.Result{AccountID: tt.account, AnalysisStatus: discovery.AnalysisFailed, RequiresReview: true}, tt.runErr
				}}, func() { closed = true }, nil
			}}
			args := append([]string{"-output", path}, tt.args...)
			if got := cmd.run(context.Background(), args); got != tt.want {
				t.Fatalf("exit %d want %d: %s", got, tt.want, diagnostic.String())
			}
			if strings.Contains(out.String()+diagnostic.String(), "do-not-print-secret") {
				t.Fatal("secret leaked")
			}
			if calls > 0 && !closed {
				t.Fatal("runner not closed")
			}
			data, err := os.ReadFile(path)
			if calls > 0 && tt.account > 0 {
				if err != nil {
					t.Fatal(err)
				}
				var result discovery.Result
				if err := json.Unmarshal(data, &result); err != nil || result.AccountID != tt.account {
					t.Fatal("partial result lost")
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unexpected output")
			}
			if tt.want == 2 && calls != 0 {
				t.Fatal("invalid configuration invoked runner")
			}
		})
	}
}
func TestCancellation(t *testing.T) {
	for _, cancelBefore := range []bool{true, false} {
		t.Run(map[bool]string{true: "before", false: "during"}[cancelBefore], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if cancelBefore {
				cancel()
			}
			path := filepath.Join(t.TempDir(), "result.json")
			cmd := command{getenv: func(string) string { return "fake" }, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: func(_ context.Context, _ config) (discoverer, func(), error) {
				if cancelBefore {
					t.Fatal("factory called after cancellation")
				}
				return fakeRunner{func(ctx context.Context, _ string) (discovery.Result, error) {
					cancel()
					<-ctx.Done()
					return discovery.Result{AccountID: 1}, ctx.Err()
				}}, func() {}, nil
			}}
			if got := cmd.run(ctx, []string{"-output", path}); got != 1 {
				t.Fatal(got)
			}
			if !cancelBefore {
				if _, err := os.Stat(path); err != nil {
					t.Fatal("cancelled partial not retained")
				}
			}
		})
	}
}
func TestExistingOutputAndFactoryFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	var diagnostic bytes.Buffer
	calls := 0
	cmd := command{getenv: func(string) string { return "fake" }, stdout: &bytes.Buffer{}, stderr: &diagnostic, newRunner: func(context.Context, config) (discoverer, func(), error) {
		calls++
		return nil, nil, errors.New("secret")
	}}
	if got := cmd.run(context.Background(), []string{"-output", path}); got != 1 || calls != 0 {
		t.Fatal("existing file invoked factory")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := cmd.run(context.Background(), []string{"-output", path}); got != 2 || calls != 1 {
		t.Fatal("factory failure")
	}
	if strings.Contains(diagnostic.String(), "secret") {
		t.Fatal("raw error leaked")
	}
}
func TestComposeRunnerWithoutRequests(t *testing.T) {
	runner, closeRunner, err := composeRunner(context.Background(), config{apiKey: "fake", mode: "autonomous", timeout: time.Minute, providerTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer closeRunner()
	if runner == nil {
		t.Fatal("missing runner")
	}
}

func TestConfiguredTimeoutsAndOutputRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	var diagnostic bytes.Buffer
	cmd := command{getenv: func(string) string { return "fake" }, stdout: &bytes.Buffer{}, stderr: &diagnostic, newRunner: func(ctx context.Context, cfg config) (discoverer, func(), error) {
		if cfg.timeout != time.Minute || cfg.providerTimeout != 2*time.Second || cfg.mode != "assisted" {
			t.Fatal("configured timeouts/mode not passed")
		}
		return fakeRunner{func(context.Context, string) (discovery.Result, error) {
			// Another writer wins after the command's initial output check.
			if err := os.WriteFile(path, []byte("other writer"), 0600); err != nil {
				t.Fatal(err)
			}
			return discovery.Result{AccountID: 1}, nil
		}}, func() {}, nil
	}}
	args := []string{"-output", path, "-timeout", "1m", "-provider-timeout", "2s", "-mode", "assisted"}
	if code := cmd.run(context.Background(), args); code != 1 {
		t.Fatal(code)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "other writer" {
		t.Fatal("overwrote another writer")
	}
}

func TestIBMOnlyConfigurationAndReviewModes(t *testing.T) {
	for _, mode := range []string{"autonomous", "assisted", "bad"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "out")
			calls := 0
			cmd := command{getenv: func(key string) string {
				if key != "IBM_API_KEY" {
					t.Fatal("discovery requested model configuration")
				}
				return "fake"
			}, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: func(_ context.Context, cfg config) (discoverer, func(), error) {
				calls++
				if cfg.mode != mode {
					t.Fatal("mode not composed")
				}
				return fakeRunner{func(context.Context, string) (discovery.Result, error) {
					status := evidence.Pending
					if mode == "autonomous" {
						status = evidence.Blocked
					}
					return discovery.Result{AccountID: 77, RequiresReview: true, Review: evidence.Review{Mode: evidence.Mode(mode), Status: status}}, nil
				}}, func() {}, nil
			}}
			want := 0
			if mode == "autonomous" {
				want = 1
			}
			if mode == "bad" {
				want = 2
			}
			if code := cmd.run(t.Context(), []string{"-output", path, "-mode", mode}); code != want {
				t.Fatal(code)
			}
			if mode == "bad" {
				if calls != 0 {
					t.Fatal("invalid mode ran")
				}
			} else if _, err := os.Stat(path); err != nil {
				t.Fatal("valid facts not saved")
			}
		})
	}
}
