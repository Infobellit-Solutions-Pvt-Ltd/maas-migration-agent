// Command profile-mapping generates local compute-profile proposals.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
)

type generator interface {
	Generate(context.Context, profilemapping.Input) (profilemapping.Result, error)
}
type command struct {
	stdout, stderr io.Writer
	newRunner      func(context.Context, profilemapping.AgentConfig) (generator, error)
}

func main() { os.Exit(execute()) }
func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return (command{stdout: os.Stdout, stderr: os.Stderr, newRunner: composeRunner}).run(ctx, os.Args[1:])
}
func composeRunner(ctx context.Context, cfg profilemapping.AgentConfig) (generator, error) {
	return profilemapping.NewAgent(ctx, cfg)
}

func (c command) run(ctx context.Context, args []string) int {
	var inputPath, factsPath, outputPath string
	var input profilemapping.Input
	var cfg profilemapping.AgentConfig
	flags := flag.NewFlagSet("profile-mapping", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&inputPath, "input", "", "Saved Source Design JSON (required)")
	flags.StringVar(&factsPath, "facts", "", "Optional supplemental source facts JSON array")
	flags.Int64Var(&input.AccountID, "account-id", 0, "Expected Classic account ID (required)")
	flags.StringVar(&outputPath, "output", "profile-mapping.json", "New result JSON file")
	flags.DurationVar(&cfg.Timeout, "timeout", 30*time.Second, "Overall execution timeout")
	flags.IntVar(&cfg.MaxResources, "max-resources", 5000, "Maximum source resources")
	flags.IntVar(&cfg.MaxInputBytes, "max-input-bytes", 64<<20, "Maximum total input bytes")
	flags.IntVar(&cfg.MaxOutputBytes, "max-output-bytes", 10<<20, "Maximum result JSON bytes")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(c.stdout)
			flags.PrintDefaults()
			return 0
		}
		return c.fail(2, "invalid arguments; use -h")
	}
	if flags.NArg() != 0 || inputPath == "" || input.AccountID <= 0 || cfg.Timeout <= 0 || cfg.MaxResources <= 0 || cfg.MaxInputBytes <= 0 || cfg.MaxOutputBytes <= 0 {
		return c.fail(2, "invalid arguments; use -h")
	}
	if err := commandio.CheckOutputs(outputPath); err != nil {
		return c.fail(1, "output unavailable; choose a new destination")
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	if ctx.Err() != nil {
		return c.fail(1, "profile_mapping_cancelled")
	}
	if commandio.ReadJSON(inputPath, cfg.MaxInputBytes, &input.SourceDesign) != nil {
		return c.fail(1, "invalid_source_design_file")
	}
	if factsPath != "" && commandio.ReadJSON(factsPath, cfg.MaxInputBytes, &input.Facts) != nil {
		return c.fail(1, "invalid_supplemental_facts_file")
	}
	if ctx.Err() != nil {
		return c.fail(1, "profile_mapping_cancelled")
	}
	runner, err := c.newRunner(ctx, cfg)
	if err != nil {
		return c.fail(1, category(err))
	}
	result, err := runner.Generate(ctx, input)
	if err != nil {
		return c.fail(1, category(err))
	}
	if ctx.Err() != nil {
		return c.fail(1, "profile_mapping_cancelled")
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return c.fail(1, "cannot_encode_profile_mapping")
	}
	if len(data) >= cfg.MaxOutputBytes {
		return c.fail(1, "profile_mapping_limit")
	}
	if commandio.WriteNewFiles([]commandio.File{{Path: outputPath, Data: append(data, '\n')}}) != nil {
		return c.fail(1, "cannot_save_profile_mapping; choose a new destination")
	}
	unresolved := 0
	for _, row := range result.Mappings {
		if row.Status() == "unresolved" {
			unresolved++
		}
	}
	if _, err := fmt.Fprintf(c.stdout, "Profile mapping saved: workloads=%d unresolved=%d skipped=%d review_required=true\n", len(result.Mappings), unresolved, len(result.SkippedResources)); err != nil {
		return c.fail(1, "cannot_write_status")
	}
	if unresolved > 0 || len(result.Mappings) == 0 {
		return c.fail(1, "mapping_incomplete; inspect saved findings and provide missing source facts")
	}
	return 0
}
func (c command) fail(code int, message string) int {
	_, _ = fmt.Fprintln(c.stderr, message)
	return code
}
func category(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "profile_mapping_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "profile_mapping_timeout"
	case errors.Is(err, profilemapping.ErrInvalidInput):
		return "invalid_profile_mapping_input"
	case errors.Is(err, profilemapping.ErrLimit):
		return "profile_mapping_limit"
	case errors.Is(err, profilemapping.ErrCatalog):
		return "profile_mapping_catalog_unavailable"
	default:
		return "profile_mapping_failed"
	}
}
