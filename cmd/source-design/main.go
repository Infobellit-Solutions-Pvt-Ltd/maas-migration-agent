// Command source-design renders a local review-required topology draft.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
)

const maxInputBytes int64 = 64 << 20

type generator interface {
	Generate(context.Context, discovery.Result) (sourcedesign.Result, error)
}

type command struct {
	stdout, stderr io.Writer
	newRunner      func(context.Context, sourcedesign.AgentConfig) (generator, error)
}

func main() { os.Exit(execute()) }

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return (command{stdout: os.Stdout, stderr: os.Stderr, newRunner: composeRunner}).run(ctx, os.Args[1:])
}

func (c command) run(ctx context.Context, args []string) int {
	var input, output, diagram, mode, selectedVMIDs string
	var allowPartial bool
	var cfg sourcedesign.AgentConfig
	flags := flag.NewFlagSet("source-design", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&mode, "mode", "autonomous", "Review mode: autonomous (test default) or assisted")
	flags.StringVar(&input, "input", "", "Saved discovery JSON (required)")
	flags.StringVar(&output, "output", "source-design.json", "New result JSON file")
	flags.StringVar(&diagram, "diagram", "source-design.drawio", "New Draw.io XML file")
	flags.StringVar(&selectedVMIDs, "selected-vm-ids", "", "Comma-separated VM IDs; Classic diagram shows only their neighborhood")
	flags.BoolVar(&allowPartial, "allow-partial", false, "Draft from valid retained facts despite incomplete discovery")
	flags.DurationVar(&cfg.Timeout, "timeout", 30*time.Second, "Overall execution timeout")
	flags.IntVar(&cfg.MaxResources, "max-resources", 5000, "Maximum inventory resources")
	flags.IntVar(&cfg.MaxXMLBytes, "max-xml-bytes", 10<<20, "Maximum diagram XML bytes")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(c.stdout)
			flags.PrintDefaults()
			return 0
		}
		return c.fail(2, "invalid arguments; use -h")
	}
	cfg.Mode = evidence.Mode(mode)
	cfg.SelectedVMIDs = splitCSV(selectedVMIDs)
	if !cfg.Mode.Valid() || flags.NArg() != 0 || input == "" || cfg.Timeout <= 0 || cfg.MaxResources <= 0 || cfg.MaxXMLBytes <= 0 {
		return c.fail(2, "invalid arguments; use -h")
	}
	if err := commandio.CheckOutputs(output, diagram); err != nil {
		return c.outputFailure(err)
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	if ctx.Err() != nil {
		return c.fail(1, "source design cancelled")
	}
	found, err := readDiscovery(input)
	if err != nil {
		return c.fail(1, "cannot read discovery: require strict JSON in a regular file no larger than 64 MiB")
	}
	if ctx.Err() != nil {
		return c.fail(1, "source design cancelled")
	}
	if !allowPartial && !completeDiscovery(found) {
		return c.fail(1, "discovery is incomplete; use -allow-partial for a review-required draft")
	}
	runner, err := c.newRunner(ctx, cfg)
	if err != nil {
		if ctx.Err() != nil {
			return c.fail(1, "source design cancelled")
		}
		return c.fail(2, "cannot compose source design; check configuration")
	}
	result, err := runner.Generate(ctx, found)
	if err != nil {
		return c.fail(1, category(err))
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return c.fail(1, "cannot encode source design output")
	}
	if err := commandio.WriteNewFiles([]commandio.File{{Path: output, Data: append(data, '\n')}, {Path: diagram, Data: []byte(result.Artifact.XML)}}); err != nil {
		return c.outputFailure(err)
	}
	if _, err := fmt.Fprintf(c.stdout, "Source design saved: resources=%d findings=%d review=%s review_required=%t\n", len(result.Topology.Resources), len(result.Findings), result.Review.Status, result.RequiresReview); err != nil {
		return c.fail(1, "cannot write status")
	}
	if result.Review.Status == evidence.Blocked {
		return c.fail(1, "evidence_incomplete: "+evidence.BlockerSummary(result.Findings)+"; inspect saved findings")
	}
	return 0
}

func (c command) fail(code int, message string) int {
	_, _ = fmt.Fprintln(c.stderr, message)
	return code
}

func (c command) outputFailure(err error) int {
	if errors.Is(err, commandio.ErrInvalidPath) {
		return c.fail(2, "invalid or duplicate output path")
	}
	if errors.Is(err, commandio.ErrCleanup) {
		return c.fail(1, "output failed; newly created files may need manual cleanup")
	}
	if errors.Is(err, commandio.ErrExists) {
		return c.fail(1, "output already exists; choose new destinations")
	}
	return c.fail(1, "cannot save output")
}

func category(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "source_design_cancelled: Source design execution was cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "source_design_timeout: Source design execution timed out"
	case errors.Is(err, sourcedesign.ErrLimit):
		return "source_design_limit: Source design exceeded a configured limit"
	case errors.Is(err, sourcedesign.ErrInvalidInput):
		return "invalid_inventory: Discovery facts are malformed or identities conflict"
	case errors.Is(err, sourcedesign.ErrInvalidTopology):
		return "invalid_topology: Observed topology failed validation"
	case errors.Is(err, sourcedesign.ErrInvalidArtifact):
		return "invalid_artifact: Source diagram failed validation"
	default:
		return "source_design_failed: Source design generation failed"
	}
}

func readDiscovery(path string) (discovery.Result, error) {
	var result discovery.Result
	info, err := os.Stat(path)
	if err != nil {
		return result, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxInputBytes {
		return result, errors.New("invalid input file")
	}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxInputBytes+1))
	if err != nil {
		return result, err
	}
	if int64(len(data)) > maxInputBytes {
		return result, errors.New("input limit exceeded")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return result, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return result, errors.New("trailing JSON")
	}
	return result, nil
}

func completeDiscovery(result discovery.Result) bool {
	categories := result.Inventory.WithoutSubnets().Categories
	expected := len(classic.InventoryKinds())
	if result.Inventory.SubnetScope {
		expected++
	}
	if len(categories) != expected {
		return false
	}
	seen := make(map[string]bool, expected)
	for _, category := range categories {
		if !classic.IsInventoryKind(category.Kind) {
			return false
		}
		if seen[category.Kind] || !category.Complete {
			return false
		}
		seen[category.Kind] = true
	}
	return true
}

func composeRunner(ctx context.Context, cfg sourcedesign.AgentConfig) (generator, error) {
	return sourcedesign.NewAgent(ctx, sourcedesign.AgentDependencies{
		Builder:  sourcedesign.NewBuilder(),
		Renderer: drawio.NewRenderer(),
	}, cfg)
}

func splitCSV(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
