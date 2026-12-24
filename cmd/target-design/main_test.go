package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzonecli"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

type fakeRunner struct {
	run func(context.Context, targetdesign.Input) (targetdesign.Result, error)
}

func (f fakeRunner) Generate(ctx context.Context, i targetdesign.Input) (targetdesign.Result, error) {
	return f.run(ctx, i)
}
func files(t *testing.T) []string {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, name := range []string{"source.json", "mapping.json", "request.json"} {
		if err := os.WriteFile(name, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"-source-design", "source.json", "-profile-mapping", "mapping.json", "-requirements", "request.json", "-out", "result"}
}
func fakeCommand(t *testing.T, result targetdesign.Result, runErr error) (command, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	c := command{stdout: stdout, stderr: stderr, newRunner: func(ctx context.Context, cfg targetdesign.AgentConfig) (generator, error) {
		if cfg.Timeout <= 0 || cfg.MaxRules != 200 || cfg.MaxInputBytes != 64<<20 {
			t.Error("composition bounds")
		}
		return fakeRunner{run: func(context.Context, targetdesign.Input) (targetdesign.Result, error) { return result, runErr }}, nil
	}}
	return c, stdout, stderr
}
func successful() targetdesign.Result {
	return targetdesign.Result{
		Status: "PASS", RequiresReview: true, Report: "Review required\n", RecommendedOption: "outbound_only_sg",
		Options: []targetdesign.DesignSpec{
			{ID: "outbound_only_sg", Diagram: "<svg/>"},
			{ID: "outbound_only_sg_acl", Diagram: "<svg/>"},
		},
		SecurityGroupPolicy: &targetdesign.SecurityGroupPolicy{
			SchemaVersion: "security-group-policy.v1", DefaultAction: "deny", Rules: []targetdesign.PolicyRule{},
		},
		SGPolicyHash: strings.Repeat("b", 64),
	}
}
func TestSuccessfulFilesPermissionsAndOverwrite(t *testing.T) {
	args := files(t)
	t.Setenv("IBM_API_KEY", "")
	t.Setenv("GROQ_API_KEY", "")
	c, stdout, stderr := fakeCommand(t, successful(), nil)
	if code := c.run(t.Context(), args); code != 0 {
		t.Fatal(code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "options=2") {
		t.Fatal(stdout.String())
	}
	for _, name := range []string{"design.json", "report.md", "diagram-option1.svg", "diagram-option2.svg", "security-group-policy.json"} {
		info, err := os.Stat(filepath.Join("result", name))
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
			t.Fatal(name, err)
		}
	}
	info, err := os.Stat("result")
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0700) {
		t.Fatal("directory permissions", err)
	}
	if code := c.run(t.Context(), args); code != 1 {
		t.Fatal("overwrote output")
	}
}
func TestBlockedSavesOnlyDiagnostics(t *testing.T) {
	args := files(t)
	c, _, _ := fakeCommand(t, targetdesign.Result{Status: "NEEDS_INPUT", RequiresReview: true, Report: "Missing policy\n"}, nil)
	if code := c.run(t.Context(), args); code != 1 {
		t.Fatal(code)
	}
	entries, err := os.ReadDir("result")
	if err != nil || len(entries) != 2 {
		t.Fatal("diagnostic outputs", err)
	}
}
func TestArgumentValidation(t *testing.T) {
	c, _, _ := fakeCommand(t, successful(), nil)
	for _, args := range [][]string{nil, {"-bad"}, {"-timeout", "0"}, {"-out", "../escape"}, {"-out", "/tmp/escape"}} {
		if code := c.run(t.Context(), args); code != 2 {
			t.Fatal(code)
		}
	}
	if code := c.run(t.Context(), []string{"-h"}); code != 0 {
		t.Fatal(code)
	}
	for _, path := range []string{"../escape", "/tmp/out", "a/../b", ".", "a\\b", "a:bad", "a.", "a ", "a//b", "NUL", "parent/COM1"} {
		if commandio.ValidDirectory(path) {
			t.Fatal("unsafe output accepted")
		}
	}
}
func TestStrictInputAndCombinedLimit(t *testing.T) {
	args := files(t)
	c, _, _ := fakeCommand(t, successful(), nil)
	for _, data := range []string{`{"secret":"do-not-print"}`, `{} {}`, `{`} {
		if err := os.WriteFile("request.json", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if code := c.run(t.Context(), args); code != 1 {
			t.Fatal(code)
		}
	}
	if err := os.WriteFile("request.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := c.run(t.Context(), append(args, "-max-input-bytes", "5")); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Stat("result"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed read created output")
	}
}
func TestSafeErrorsCancellationAndWriteFailures(t *testing.T) {
	args := files(t)
	c, stdout, stderr := fakeCommand(t, targetdesign.Result{}, errors.New("secret-provider-error"))
	if code := c.run(t.Context(), args); code != 1 || strings.Contains(stdout.String()+stderr.String(), "secret-provider-error") {
		t.Fatal("raw diagnostics")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := c.run(ctx, args); code != 1 {
		t.Fatal(code)
	}
	c, _, _ = fakeCommand(t, successful(), nil)
	if code := c.run(t.Context(), append(args, "-max-output-bytes", "2")); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Stat("result"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("oversized output created directory")
	}
	if err := os.Symlink(t.TempDir(), "parent"); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	} else {
		args[len(args)-1] = "parent/result"
		if code := c.run(t.Context(), args); code != 1 {
			t.Fatal("followed symlink parent")
		}
	}
	args[len(args)-1] = "missing/result"
	if code := c.run(t.Context(), args); code == 0 {
		t.Fatal("missing parent")
	}
}

func TestCancellationDuringGeneration(t *testing.T) {
	args := files(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, _, _ := fakeCommand(t, successful(), nil)
	calls := 0
	c.newRunner = func(context.Context, targetdesign.AgentConfig) (generator, error) {
		return fakeRunner{run: func(received context.Context, _ targetdesign.Input) (targetdesign.Result, error) {
			calls++
			cancel()
			if !errors.Is(received.Err(), context.Canceled) {
				t.Error("cancellation not propagated")
			}
			return successful(), nil
		}}, nil
	}
	if code := c.run(ctx, args); code != 1 || calls != 1 {
		t.Fatal("cancelled run replayed or succeeded")
	}
	if _, err := os.Stat("result"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled run saved output")
	}
}

func guidedResult() targetdesign.Result {
	result := successful()
	result.PolicyVersion = "target-design-v4"
	result.InputHash = strings.Repeat("a", 64)
	for i := range result.Options {
		result.Options[i].DiagramHash = fmt.Sprintf("%x", sha256.Sum256([]byte(result.Options[i].Diagram)))
	}
	return result
}

const guidedForm = "1\nyes\n\nca-tor\nca-tor-1\ntor-lz-vpc\ntor-lz-windows-1\ntor-lz-windows-sg\n\n"

func TestGuidedCaptureAndDefaultNoninteractive(t *testing.T) {
	args := files(t)
	c, _, stderr := fakeCommand(t, guidedResult(), nil)
	c.stdin = io.NopCloser(strings.NewReader(guidedForm))
	if code := c.run(t.Context(), append(args, "-guided")); code != 0 {
		t.Fatal(code, stderr.String())
	}
	var result landingzone.Result
	if err := commandio.ReadJSON("result/landing-zone-request.json", 64<<10, &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "captured" || result.DesignSyncStatus != "not_checked" || result.ExecutionStatus != "not_started" {
		t.Fatal("incorrect capture")
	}
	args[len(args)-1] = "nonguided"
	c.stdin = nil
	c.newCapture = func(context.Context, landingzone.Config) (landingzonecli.Generator, error) {
		t.Fatal("non-guided capture invoked")
		return nil, nil
	}
	if code := c.run(t.Context(), args); code != 0 {
		t.Fatal(code)
	}
	if _, err := os.Stat("nonguided/landing-zone-request.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("non-guided request written")
	}
}
func TestGuidedDeclineEOFAndBlockedDesign(t *testing.T) {
	args := files(t)
	for _, tt := range []struct {
		out, input string
		status     string
		code       int
	}{
		{"declined", "1\nno\n", "PASS", 0}, {"eof", "1\nyes\n", "PASS", 1}, {"blocked", guidedForm, "BLOCK", 1},
	} {
		result := guidedResult()
		result.Status = tt.status
		if tt.status != "PASS" {
			result.Options = nil
		}
		c, _, _ := fakeCommand(t, result, nil)
		c.stdin = io.NopCloser(strings.NewReader(tt.input))
		args[len(args)-1] = tt.out
		if code := c.run(t.Context(), append(args, "-guided")); code != tt.code {
			t.Fatal(tt.out, code)
		}
		if _, err := os.Stat(filepath.Join(tt.out, "landing-zone-request.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unconfirmed request saved")
		}
		if _, err := os.Stat(filepath.Join(tt.out, "design.json")); err != nil {
			t.Fatal("design lost", err)
		}
	}
}

type delayedReader struct {
	io.Reader
	delay time.Duration
}

func (r *delayedReader) Read(p []byte) (int, error) {
	if r.delay > 0 {
		time.Sleep(r.delay)
		r.delay = 0
	}
	return r.Reader.Read(p)
}
func TestHumanWaitDoesNotUseExecutionDeadline(t *testing.T) {
	args := files(t)
	c, _, stderr := fakeCommand(t, guidedResult(), nil)
	c.stdin = io.NopCloser(&delayedReader{Reader: strings.NewReader(guidedForm), delay: 150 * time.Millisecond})
	if code := c.run(t.Context(), append(args, "-guided", "-timeout", "50ms")); code != 0 {
		t.Fatal("human wait expired execution budget", code, stderr.String())
	}
}
