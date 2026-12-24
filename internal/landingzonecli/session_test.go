package landingzonecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const form = "\nca-tor\nca-tor-1\ntor-lz-vpc\ntor-lz-windows-1\ntor-lz-windows-sg\n\n"

func design(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	result := targetdesign.Result{Status: "PASS", PolicyVersion: "target-design-v3", InputHash: strings.Repeat("a", 64), RequiresReview: false, Requirements: targetdesign.Requirements{Placement: targetdesign.Placement{Region: "us-south", Zone: "us-south-1"}}}
	for _, id := range []string{"option1", "option2"} {
		data := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><title>` + id + `</title></svg>`)
		if err := os.WriteFile(filepath.Join(dir, "diagram-"+id+".svg"), data, 0600); err != nil {
			t.Fatal(err)
		}
		result.Options = append(result.Options, targetdesign.DesignSpec{ID: id, DiagramHash: hash(data)})
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "design.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func session(t *testing.T, text string) (Session, *bytes.Buffer) {
	t.Helper()
	out := new(bytes.Buffer)
	agent, err := landingzone.NewAgent(t.Context(), landingzone.Config{Timeout: time.Second, MaxInputBytes: 64 << 10, MaxOutputBytes: 64 << 10})
	if err != nil {
		t.Fatal(err)
	}
	return Session{Input: io.NopCloser(strings.NewReader(text)), Output: out, Generator: agent, Actor: "os-uid:1000", Now: func() time.Time { return time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC) }, MaxInputBytes: 64 << 10}, out
}
func TestApprovalCaptureIndependentValuesAndPrivateSave(t *testing.T) {
	for _, option := range []string{"1", "2"} {
		path := design(t)
		s, out := session(t, option+"\nyes\n"+form)
		result, captured, err := s.Capture(t.Context(), path, 64<<20)
		if err != nil || !captured {
			t.Fatal(captured, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if result.Design.DesignSHA256 != hash(data) || result.Design.OptionID != "option"+option || result.Request.Region != "ca-tor" || result.Request.TargetType != "Autoprovision" || result.Request.PublicIP || result.DesignSyncStatus != "not_checked" {
			t.Fatal("wrong captured data")
		}
		if !strings.Contains(out.String(), "Public IP: NO") {
			t.Fatal("missing readable summary")
		}
		saved := filepath.Join(t.TempDir(), "request.json")
		if err := Save(t.Context(), saved, result, 64<<10); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(saved)
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
			t.Fatal("private file", err)
		}
		if err := Save(t.Context(), saved, result, 64<<10); !errors.Is(err, ErrOutput) {
			t.Fatal("overwrote request", err)
		}
		if err := Save(t.Context(), filepath.Join(t.TempDir(), "small.json"), result, 1); !errors.Is(err, landingzone.ErrLimit) {
			t.Fatal(err)
		}
	}
}
func TestDeclineEOFInvalidValuesAndBudget(t *testing.T) {
	path := design(t)
	s, out := session(t, "1\n\nno\n")
	if _, ok, err := s.Capture(t.Context(), path, 64<<20); err != nil || ok || strings.Contains(out.String(), "Region:") {
		t.Fatal("decline collected form", err)
	}
	for _, text := range []string{"", "1", "1\nyes", "1\nyes\n\nca-tor\n"} {
		s, _ := session(t, text)
		if _, ok, err := s.Capture(t.Context(), path, 64<<20); err == nil || ok {
			t.Fatal("EOF accepted")
		}
	}
	s, out = session(t, "bad-option\n1\nmaybe\nyes\n"+strings.Replace(form, "tor-lz-vpc", "TEST_SECRET/invalid", 1)+"tor-lz-vpc\n")
	result, ok, err := s.Capture(t.Context(), path, 64<<20)
	if err != nil || !ok || result.Request.VPCName != "tor-lz-vpc" || strings.Contains(out.String(), "TEST_SECRET") {
		t.Fatal("field correction/redaction", err)
	}
	for _, text := range []string{strings.Repeat("x", 300) + "\n", "1\nyes\n" + form} {
		s, _ := session(t, text)
		s.MaxInputBytes = 8
		if _, ok, err := s.Capture(t.Context(), path, 64<<20); !errors.Is(err, landingzone.ErrLimit) || ok {
			t.Fatal("unbounded input", err)
		}
	}
}

type hookReader struct {
	io.Reader
	hook func()
}

func (h *hookReader) Read(p []byte) (int, error) {
	if h.hook != nil {
		h.hook()
		h.hook = nil
	}
	return h.Reader.Read(p)
}
func TestChangedArtifactsAndUnsuccessfulDesign(t *testing.T) {
	for _, name := range []string{"design.json", "diagram-option1.svg"} {
		path := design(t)
		s, _ := session(t, "")
		s.Input = io.NopCloser(&hookReader{Reader: strings.NewReader("1\nyes\n" + form), hook: func() {
			p := filepath.Join(filepath.Dir(path), name)
			data, err := os.ReadFile(p)
			if err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(p, append(data, '\n'), 0600); err != nil {
				t.Error(err)
			}
		}})
		if _, ok, err := s.Capture(t.Context(), path, 64<<20); !errors.Is(err, ErrDesign) || ok {
			t.Fatal("changed artifact approved", err)
		}
	}
	path := design(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(data, []byte(`"PASS"`), []byte(`"NEEDS_INPUT"`), 1), 0600); err != nil {
		t.Fatal(err)
	}
	s, out := session(t, "1\nyes\n"+form)
	if _, ok, err := s.Capture(t.Context(), path, 64<<20); !errors.Is(err, ErrDesign) || ok || out.Len() != 0 {
		t.Fatal("incomplete design prompted", err)
	}
}
func TestCancellationUnblocksOwnedInput(t *testing.T) {
	path := design(t)
	for _, prefix := range []string{"1\n", "1\nyes\n\nca-tor\n"} {
		s, _ := session(t, "")
		reader, writer := io.Pipe()
		s.Input = reader
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, _, err := s.Capture(ctx, path, 64<<20); done <- err }()
		if _, err := writer.Write([]byte(prefix)); err != nil {
			t.Fatal(err)
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("canceled read blocked")
		}
		_ = writer.Close()
		_ = reader.Close()
	}
}
func TestPreviewLimitsContainmentAndMalformedJSON(t *testing.T) {
	path := design(t)
	if _, err := loadPreview(t.Context(), path, 1); !errors.Is(err, ErrDesign) {
		t.Fatal(err)
	}
	diagram := filepath.Join(filepath.Dir(path), "diagram-option1.svg")
	if err := os.Remove(diagram); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.svg")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, diagram); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	} else if _, err := loadPreview(t.Context(), path, 64<<20); !errors.Is(err, ErrDesign) {
		t.Fatal("symlink escaped", err)
	}
	if err := os.WriteFile(path, []byte(`{"unexpected":"TEST_SECRET"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPreview(t.Context(), path, 64<<20); !errors.Is(err, ErrDesign) || strings.Contains(err.Error(), "TEST_SECRET") {
		t.Fatal(err)
	}
}

func TestPublicIPCorrectionAndOutputFailure(t *testing.T) {
	path := design(t)
	text := "2\nyes\n" + strings.TrimSuffix(form, "\n") + "maybe\nYES\n"
	s, out := session(t, text)
	result, captured, err := s.Capture(t.Context(), path, 64<<20)
	if err != nil || !captured || !result.Request.PublicIP || !strings.Contains(out.String(), "Public IP: YES") {
		t.Fatal("public-IP correction failed", err)
	}
	s, _ = session(t, "1\nyes\n"+form)
	s.Output = failedWriter{}
	if _, ok, err := s.Capture(t.Context(), path, 64<<20); !errors.Is(err, ErrOutput) || ok {
		t.Fatal("output failure accepted", err)
	}
}

type failedWriter struct{}

func (failedWriter) Write([]byte) (int, error) { return 0, errors.New("TEST_SECRET") }
