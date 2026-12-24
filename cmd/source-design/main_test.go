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
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

type fakeRunner struct {
	run func(context.Context, discovery.Result) (sourcedesign.Result, error)
}

func (f fakeRunner) Generate(ctx context.Context, in discovery.Result) (sourcedesign.Result, error) {
	return f.run(ctx, in)
}
func fixture() discovery.Result {
	result := discovery.Result{AccountID: 1, AnalysisStatus: discovery.AnalysisCompleted, RequiresReview: true}
	for _, kind := range append(classic.InventoryKinds(), "subnet") {
		result.Inventory.Categories = append(result.Inventory.Categories, classic.Category{Kind: kind, Complete: true})
	}
	return result
}
func saveInput(t *testing.T, dir string, result discovery.Result) string {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "input.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestRealSourceDesignWithoutProviderConfiguration(t *testing.T) {
	t.Setenv("IBM_API_KEY", "")
	t.Setenv("GROQ_API_KEY", "")
	t.Setenv("GROQ_MODEL", "")
	dir := t.TempDir()
	input := saveInput(t, dir, fixture())
	output, diagram := filepath.Join(dir, "result.json"), filepath.Join(dir, "result.drawio")
	var out, diagnostic bytes.Buffer
	cmd := command{stdout: &out, stderr: &diagnostic, newRunner: composeRunner}
	if code := cmd.run(context.Background(), []string{"-mode", "assisted", "-input", input, "-output", output, "-diagram", diagram}); code != 0 {
		t.Fatalf("%d %s", code, diagnostic.String())
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var result sourcedesign.Result
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	xml, err := os.ReadFile(diagram)
	if err != nil {
		t.Fatal(err)
	}
	if !result.RequiresReview || string(xml) != result.Artifact.XML || result.Artifact.SHA256 == "" {
		t.Fatal("invalid saved artifact")
	}
	for _, path := range []string{output, diagram} {
		info, err := os.Stat(path)
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
			t.Fatal("private file expected")
		}
	}
}
func TestPartialPolicy(t *testing.T) {
	for _, analysis := range []discovery.AnalysisStatus{discovery.AnalysisCompleted, discovery.AnalysisFailed, discovery.AnalysisNotRun} {
		for _, incomplete := range []bool{false, true} {
			for _, allow := range []bool{false, true} {
				t.Run(string(analysis)+map[bool]string{true: " incomplete", false: " complete"}[incomplete]+map[bool]string{true: " allowed", false: " strict"}[allow], func(t *testing.T) {
					dir := t.TempDir()
					result := fixture()
					result.AnalysisStatus = analysis
					if incomplete {
						result.Inventory.Categories[0].Complete = false
					}
					input := saveInput(t, dir, result)
					calls := 0
					cmd := command{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: func(ctx context.Context, cfg sourcedesign.AgentConfig) (generator, error) {
						calls++
						if cfg.Timeout != 30*time.Second || cfg.MaxResources != 5000 || cfg.MaxXMLBytes != 10<<20 {
							t.Fatal("wrong defaults")
						}
						return composeRunner(ctx, cfg)
					}}
					args := []string{"-mode", "assisted", "-input", input, "-output", filepath.Join(dir, "out"), "-diagram", filepath.Join(dir, "diagram")}
					if allow {
						args = append(args, "-allow-partial")
					}
					want := 1
					if allow || !incomplete {
						want = 0
					}
					if got := cmd.run(context.Background(), args); got != want {
						t.Fatalf("exit %d want %d", got, want)
					}
					if want == 1 && calls != 0 {
						t.Fatal("partial invoked generator")
					}
				})
			}
		}
	}
	result := fixture()
	result.Inventory.Categories[4] = result.Inventory.Categories[0]
	if completeDiscovery(result) {
		t.Fatal("duplicate category accepted")
	}
	result = fixture()
	result.Inventory.Categories[4].Kind = "unknown"
	if completeDiscovery(result) {
		t.Fatal("unknown category accepted")
	}
	result = fixture()
	result.Inventory.Categories = result.Inventory.Categories[:4]
	if completeDiscovery(result) {
		t.Fatal("missing category accepted")
	}
}
func TestInvalidArguments(t *testing.T) {
	for _, args := range [][]string{{}, {"-input", "x", "-timeout", "0"}, {"-input", "x", "-max-resources", "0"}, {"-input", "x", "-max-xml-bytes", "-1"}, {"-api-key=secret"}, {"-input", "x", "secret"}} {
		var out bytes.Buffer
		cmd := command{stdout: &out, stderr: &out, newRunner: func(context.Context, sourcedesign.AgentConfig) (generator, error) {
			t.Fatal("unexpected factory")
			return nil, nil
		}}
		if got := cmd.run(context.Background(), args); got != 2 {
			t.Fatal(got)
		}
		if strings.Contains(out.String(), "secret") {
			t.Fatal("unsafe diagnostics")
		}
	}
	cmd := command{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	if got := cmd.run(context.Background(), []string{"-h"}); got != 0 {
		t.Fatal(got)
	}
}
func TestStrictInput(t *testing.T) {
	dir := t.TempDir()
	for _, data := range []string{"", `{`, `{"unexpected":"secret"}`, `{} {}`, `null garbage`, `{"inventory":{"unexpected":1}}`} {
		path := filepath.Join(dir, "input")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readDiscovery(path); err == nil {
			t.Fatalf("accepted malformed input %q", data)
		}
	}
	path := filepath.Join(dir, "huge")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(maxInputBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := readDiscovery(path); err == nil {
		t.Fatal("oversized input accepted")
	}
	if _, err := readDiscovery(dir); err == nil {
		t.Fatal("directory accepted")
	}
	if _, err := readDiscovery(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing input accepted")
	}
}
func TestFailuresAndCancellation(t *testing.T) {
	for _, failure := range []error{errors.New("secret provider error"), context.Canceled, context.DeadlineExceeded, sourcedesign.ErrLimit, sourcedesign.ErrInvalidArtifact} {
		dir := t.TempDir()
		input := saveInput(t, dir, fixture())
		output := filepath.Join(dir, "out")
		diagram := filepath.Join(dir, "diagram")
		var diagnostic bytes.Buffer
		cmd := command{stdout: &bytes.Buffer{}, stderr: &diagnostic, newRunner: func(context.Context, sourcedesign.AgentConfig) (generator, error) {
			return fakeRunner{func(context.Context, discovery.Result) (sourcedesign.Result, error) {
				return sourcedesign.Result{}, failure
			}}, nil
		}}
		if code := cmd.run(context.Background(), []string{"-mode", "assisted", "-input", input, "-output", output, "-diagram", diagram}); code != 1 {
			t.Fatal(code)
		}
		if strings.Contains(diagnostic.String(), "secret") {
			t.Fatal("raw error leaked")
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("failure wrote output")
		}
	}
	dir := t.TempDir()
	input := saveInput(t, dir, fixture())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := command{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: func(context.Context, sourcedesign.AgentConfig) (generator, error) {
		t.Fatal("cancelled invocation composed")
		return nil, nil
	}}
	if code := cmd.run(ctx, []string{"-mode", "assisted", "-input", input, "-output", filepath.Join(dir, "out"), "-diagram", filepath.Join(dir, "diagram")}); code != 1 {
		t.Fatal(code)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	cmd.newRunner = func(context.Context, sourcedesign.AgentConfig) (generator, error) {
		return fakeRunner{func(ctx context.Context, _ discovery.Result) (sourcedesign.Result, error) {
			cancel()
			<-ctx.Done()
			return sourcedesign.Result{}, ctx.Err()
		}}, nil
	}
	if code := cmd.run(ctx, []string{"-mode", "assisted", "-input", input, "-output", filepath.Join(dir, "out"), "-diagram", filepath.Join(dir, "diagram")}); code != 1 {
		t.Fatal(code)
	}
}
func TestExistingDestinationPreventsGeneration(t *testing.T) {
	dir := t.TempDir()
	input := saveInput(t, dir, fixture())
	diagram := filepath.Join(dir, "diagram")
	if err := os.WriteFile(diagram, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := command{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: func(context.Context, sourcedesign.AgentConfig) (generator, error) {
		t.Fatal("existing destination invoked generator")
		return nil, nil
	}}
	output := filepath.Join(dir, "out")
	if code := cmd.run(context.Background(), []string{"-mode", "assisted", "-input", input, "-output", output, "-diagram", diagram}); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("first output created")
	}
}

func TestReadFailureIsSafe(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "bad")
	if err := os.WriteFile(input, []byte(`{"secret-field":"secret-value"}`), 0600); err != nil {
		t.Fatal(err)
	}
	var diagnostic bytes.Buffer
	cmd := command{stdout: &bytes.Buffer{}, stderr: &diagnostic, newRunner: func(context.Context, sourcedesign.AgentConfig) (generator, error) {
		t.Fatal("malformed input invoked generator")
		return nil, nil
	}}
	if code := cmd.run(context.Background(), []string{"-mode", "assisted", "-input", input, "-output", filepath.Join(dir, "out"), "-diagram", filepath.Join(dir, "diagram")}); code != 1 {
		t.Fatal(code)
	}
	if strings.Contains(diagnostic.String(), "secret") {
		t.Fatal("input exposed in error")
	}
}

func TestConfiguredLimitsAndOutputRace(t *testing.T) {
	dir := t.TempDir()
	input := saveInput(t, dir, fixture())
	output, diagram := filepath.Join(dir, "out"), filepath.Join(dir, "diagram")
	cmd := command{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: func(ctx context.Context, cfg sourcedesign.AgentConfig) (generator, error) {
		if cfg.Timeout != time.Minute || cfg.MaxResources != 10 || cfg.MaxXMLBytes != 1000 {
			t.Fatal("configured limits not passed")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing deadline")
		}
		return fakeRunner{func(context.Context, discovery.Result) (sourcedesign.Result, error) {
			if err := os.WriteFile(diagram, []byte("other writer"), 0600); err != nil {
				t.Fatal(err)
			}
			return sourcedesign.Result{RequiresReview: true, Artifact: sourcedesign.Artifact{XML: "example"}}, nil
		}}, nil
	}}
	if code := cmd.run(context.Background(), []string{"-mode", "assisted", "-input", input, "-output", output, "-diagram", diagram, "-timeout", "1m", "-max-resources", "10", "-max-xml-bytes", "1000"}); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created JSON despite occupied diagram")
	}
	data, err := os.ReadFile(diagram)
	if err != nil || string(data) != "other writer" {
		t.Fatal("overwrote another writer")
	}
}

func TestAutonomousDefaultSavesBlockedDraft(t *testing.T) {
	dir := t.TempDir()
	input := saveInput(t, dir, fixture())
	output, diagram := filepath.Join(dir, "out"), filepath.Join(dir, "diagram")
	cmd := command{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, newRunner: composeRunner}
	if code := cmd.run(t.Context(), []string{"-input", input, "-output", output, "-diagram", diagram}); code != 1 {
		t.Fatal("missing facts were accepted", code)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal("blocked result not saved")
	}
	var result sourcedesign.Result
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Review.Mode != evidence.Autonomous || result.Review.Status != evidence.Blocked {
		t.Fatal("wrong default policy")
	}
	if _, err := os.Stat(diagram); err != nil {
		t.Fatal("blocked valid artifact not saved")
	}
	if code := cmd.run(t.Context(), []string{"-input", input, "-mode", "unknown"}); code != 2 {
		t.Fatal("invalid mode accepted")
	}
}

func TestCompletenessIgnoresLegacySubnetCategory(t *testing.T) {
	result := fixture()
	for i := range result.Inventory.Categories {
		if result.Inventory.Categories[i].Kind == "subnet" {
			result.Inventory.Categories[i].Complete = false
		}
	}
	if !completeDiscovery(result) {
		t.Fatal("legacy subnet category blocked current scope")
	}
	result.Inventory = result.Inventory.WithoutSubnets()
	if !completeDiscovery(result) {
		t.Fatal("four complete categories rejected")
	}
	result.Inventory.Categories[0].Complete = false
	if completeDiscovery(result) {
		t.Fatal("required category failure ignored")
	}
}
