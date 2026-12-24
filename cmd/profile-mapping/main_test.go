package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
)

type fakeRunner func(context.Context, profilemapping.Input) (profilemapping.Result, error)

func (f fakeRunner) Generate(ctx context.Context, input profilemapping.Input) (profilemapping.Result, error) {
	return f(ctx, input)
}
func save(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func args(t *testing.T) ([]string, string) {
	t.Helper()
	dir := t.TempDir()
	input, output := filepath.Join(dir, "source.json"), filepath.Join(dir, "mapping.json")
	save(t, input, sourcedesign.Result{})
	return []string{"-input", input, "-account-id", "77", "-output", output}, output
}
func completed() profilemapping.Result {
	return profilemapping.Result{RequiresReview: true, Mappings: []profilemapping.Mapping{{
		Resource: profilemapping.ResourceInfo{ID: "1", Kind: "vm"},
		Mapping:  profilemapping.MappingMeta{MappingStatus: "mapped"},
	}}}
}

func TestArgumentValidation(t *testing.T) {
	for _, argv := range [][]string{nil, {"-unknown"}, {"-input", "file"}, {"-input", "file", "-account-id", "77", "-timeout", "0s"}, {"-input", "file", "-account-id", "77", "-max-input-bytes", "0"}, {"-input", "file", "-account-id", "77", "extra"}} {
		var stderr bytes.Buffer
		cmd := command{stdout: &bytes.Buffer{}, stderr: &stderr, newRunner: func(context.Context, profilemapping.AgentConfig) (generator, error) {
			t.Fatal("invalid args constructed runner")
			return nil, nil
		}}
		if code := cmd.run(t.Context(), argv); code != 2 {
			t.Fatalf("args %v code %d", argv, code)
		}
	}
	var help bytes.Buffer
	if code := (command{stdout: &help, stderr: &bytes.Buffer{}}).run(t.Context(), []string{"-h"}); code != 0 || !strings.Contains(help.String(), "account-id") {
		t.Fatal("help")
	}
}
func TestOutputAndPartialResults(t *testing.T) {
	for _, unresolved := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "partial"}[unresolved], func(t *testing.T) {
			argv, output := args(t)
			var stdout, stderr bytes.Buffer
			cmd := command{stdout: &stdout, stderr: &stderr, newRunner: func(_ context.Context, cfg profilemapping.AgentConfig) (generator, error) {
				if cfg.Timeout != 30*time.Second || cfg.MaxResources != 5000 {
					t.Fatal("default bounds")
				}
				return fakeRunner(func(_ context.Context, input profilemapping.Input) (profilemapping.Result, error) {
					if input.AccountID != 77 {
						t.Fatal("scope lost")
					}
					result := completed()
					if unresolved {
						result.Mappings[0].Mapping.MappingStatus = "unresolved"
					}
					return result, nil
				}), nil
			}}
			code := cmd.run(t.Context(), argv)
			want := 0
			if unresolved {
				want = 1
			}
			if code != want {
				t.Fatalf("code %d: %s", code, stderr.String())
			}
			info, err := os.Stat(output)
			if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
				t.Fatal("missing private output", err)
			}
			before, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.run(t.Context(), argv) != 1 {
				t.Fatal("overwrite allowed")
			}
			after, err := os.ReadFile(output)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("output replaced")
			}
		})
	}
}
func TestReadFailuresAndSafeErrors(t *testing.T) {
	for _, content := range []string{`{"unknown":"sensitive-data"}`, `{} {}`, `{`} {
		argv, output := args(t)
		if err := os.WriteFile(argv[1], []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		cmd := command{stdout: &bytes.Buffer{}, stderr: &stderr, newRunner: func(context.Context, profilemapping.AgentConfig) (generator, error) {
			t.Fatal("invalid input ran")
			return nil, nil
		}}
		if cmd.run(t.Context(), argv) != 1 || strings.Contains(stderr.String(), "sensitive-data") {
			t.Fatal("unsafe input error")
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("output on invalid input")
		}
	}
	argv, output := args(t)
	var stderr bytes.Buffer
	cmd := command{stdout: &bytes.Buffer{}, stderr: &stderr, newRunner: func(context.Context, profilemapping.AgentConfig) (generator, error) {
		return fakeRunner(func(context.Context, profilemapping.Input) (profilemapping.Result, error) {
			return profilemapping.Result{}, errors.New("secret=never-print")
		}), nil
	}}
	if cmd.run(t.Context(), argv) != 1 || strings.Contains(stderr.String(), "never-print") {
		t.Fatal("raw error leaked")
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("output on failure")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if cmd.run(ctx, argv) != 1 {
		t.Fatal("cancellation lost")
	}
}
func TestSupplementalFactsAndOutputFailure(t *testing.T) {
	argv, output := args(t)
	facts := filepath.Join(filepath.Dir(output), "facts.json")
	save(t, facts, []profilemapping.WorkloadFacts{{ResourceKind: "vm", ResourceID: "1", ClassicProfile: "B1.4x16x100"}})
	argv = append(argv, "-facts", facts)
	cmd := command{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: func(context.Context, profilemapping.AgentConfig) (generator, error) {
		return fakeRunner(func(_ context.Context, input profilemapping.Input) (profilemapping.Result, error) {
			if len(input.Facts) != 1 {
				t.Fatal("facts not passed")
			}
			if err := os.Mkdir(output, 0700); err != nil {
				t.Fatal(err)
			}
			return completed(), nil
		}), nil
	}}
	if cmd.run(t.Context(), argv) != 1 {
		t.Fatal("save failure ignored")
	}
	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(facts, []byte(`[{"api_key":"never-print"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if cmd.run(t.Context(), argv) != 1 {
		t.Fatal("unknown fact accepted")
	}
}
func TestActualCompositionOffline(t *testing.T) {
	// The entire stage runs with no provider credentials or environment loading.
	cpu, memory := 4, 16384
	sourceAgent, err := sourcedesign.NewAgent(t.Context(), sourcedesign.AgentDependencies{Builder: sourcedesign.NewBuilder(), Renderer: drawio.NewRenderer()}, sourcedesign.AgentConfig{Mode: evidence.Assisted, Timeout: 30 * time.Second, MaxResources: 5000, MaxXMLBytes: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	source, err := sourceAgent.Generate(t.Context(), discovery.Result{AccountID: 77, Inventory: classic.Inventory{Resources: []classic.Resource{{Kind: "vm", ID: "1", AccountID: 77, CPU: &cpu, MemoryMB: &memory}}}})
	if err != nil {
		t.Fatal(err)
	}
	argv, output := args(t)
	save(t, argv[1], source)
	var stderr bytes.Buffer
	code := (command{stdout: &bytes.Buffer{}, stderr: &stderr, newRunner: composeRunner}).run(t.Context(), argv)
	if code != 0 {
		t.Fatalf("offline stage: %s", stderr.String())
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var result profilemapping.Result
	if json.Unmarshal(data, &result) != nil || len(result.Mappings) != 1 || result.Mappings[0].Recommendation.Profile != "bxf-4x16" || !result.RequiresReview {
		t.Fatal("incorrect offline proposal")
	}
}
