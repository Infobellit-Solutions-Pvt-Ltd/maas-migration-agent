// Command target-design creates offline VPC proposals from saved stage outputs.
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
	"path/filepath"
	"syscall"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzonecli"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

type generator interface {
	Generate(context.Context, targetdesign.Input) (targetdesign.Result, error)
}
type command struct {
	stdout, stderr io.Writer
	stdin          io.ReadCloser
	newCapture     func(context.Context, landingzone.Config) (landingzonecli.Generator, error)
	newRunner      func(context.Context, targetdesign.AgentConfig) (generator, error)
}

func main() { os.Exit(execute()) }
func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return (command{stdout: os.Stdout, stderr: os.Stderr, stdin: os.Stdin, newRunner: composeRunner, newCapture: composeCapture}).run(ctx, os.Args[1:])
}
func composeRunner(ctx context.Context, cfg targetdesign.AgentConfig) (generator, error) {
	return targetdesign.NewAgent(ctx, cfg)
}

func (c command) run(ctx context.Context, args []string) int {
	var source, mapping, request, comms, out string
	var guided, provision bool
	var operationTimeout time.Duration
	var module string
	operatorCtx := ctx
	cfg := targetdesign.AgentConfig{IconDir: os.Getenv("IBM_ICON_DIR")}
	flags := flag.NewFlagSet("target-design", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&provision, "provision", false, "Requires -guided; plan and request approval before Terraform apply")
	flags.StringVar(&module, "terraform-dir", "vsi-landing-zone-2", "Reviewed Terraform template directory")
	flags.DurationVar(&operationTimeout, "operation-timeout", 10*time.Minute, "Positive timeout for each IBM CLI/Terraform operation")
	flags.BoolVar(&guided, "guided", false, "After design approval, capture independent landing-zone inputs")
	flags.StringVar(&source, "source-design", "", "Source Design JSON (required)")
	flags.StringVar(&mapping, "profile-mapping", "", "Profile Mapping JSON (required)")
	flags.StringVar(&request, "requirements", "", "Explicit target requirements JSON (required)")
	flags.StringVar(&comms, "comms", "", "Optional communication_requirements JSON array (Discovery evidence for D6)")
	flags.StringVar(&out, "out", "target-design", "New private output directory, relative to working directory")
	flags.StringVar(&cfg.AppDir, "app-dir", "", "Optional override root for rules/skills; empty uses embedded package rules")
	flags.DurationVar(&cfg.Timeout, "timeout", 30*time.Second, "Execution timeout per stage; human prompts are excluded")
	flags.IntVar(&cfg.MaxResources, "max-resources", 5000, "Maximum source resources")
	flags.IntVar(&cfg.MaxInputBytes, "max-input-bytes", 64<<20, "Combined input byte limit")
	flags.IntVar(&cfg.MaxOutputBytes, "max-output-bytes", 10<<20, "Combined JSON, SVG and report byte limit")
	flags.IntVar(&cfg.MaxRules, "max-rules", 200, "Deprecated compatibility flag; architecture generation emits no rules")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(c.stdout)
			flags.PrintDefaults()
			return 0
		}
		return c.fail(2, "invalid arguments; use -h")
	}
	if (provision && !guided) || operationTimeout <= 0 || flags.NArg() != 0 || source == "" || mapping == "" || request == "" || cfg.Timeout <= 0 || cfg.MaxResources <= 0 || cfg.MaxInputBytes <= 0 || cfg.MaxOutputBytes <= 0 || cfg.MaxRules <= 0 || !commandio.ValidDirectory(out) {
		return c.fail(2, "invalid arguments; use -h")
	}
	if err := commandio.CheckNewDirectory(out); err != nil {
		return c.fail(1, "output unavailable; choose a new directory with an existing, nonsymlinked parent")
	}

	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	if ctx.Err() != nil {
		return c.fail(1, "target_design_cancelled")
	}
	paths := []string{source, mapping, request}
	if comms != "" {
		paths = append(paths, comms)
	}
	var total int64
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > int64(cfg.MaxInputBytes)-total {
			return c.fail(1, "invalid_or_oversized_input_files")
		}
		total += info.Size()
	}
	var input targetdesign.Input
	if commandio.ReadJSON(source, cfg.MaxInputBytes, &input.SourceDesign) != nil || commandio.ReadJSON(mapping, cfg.MaxInputBytes, &input.ProfileMapping) != nil || commandio.ReadJSON(request, cfg.MaxInputBytes, &input.Requirements) != nil {
		return c.fail(1, "invalid_target_design_files")
	}
	if comms != "" && commandio.ReadJSON(comms, cfg.MaxInputBytes, &input.CommunicationRequirements) != nil {
		return c.fail(1, "invalid_target_design_files")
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
		return c.fail(1, "target_design_cancelled")
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return c.fail(1, "cannot_encode_target_design")
	}
	files := []commandio.File{{Path: filepath.Join(out, "design.json"), Data: append(data, '\n')}, {Path: filepath.Join(out, "report.md"), Data: []byte(result.Report)}}
	if result.Status == "PASS" {
		if len(result.Options) == 0 || result.SecurityGroupPolicy == nil {
			return c.fail(1, "invalid_target_design_result")
		}
		for i, option := range result.Options {
			files = append(files, commandio.File{Path: filepath.Join(out, fmt.Sprintf("diagram-option%d.svg", i+1)), Data: []byte(option.Diagram)})
			if option.Drawio != "" {
				files = append(files, commandio.File{Path: filepath.Join(out, fmt.Sprintf("diagram-option%d.drawio", i+1)), Data: []byte(option.Drawio)})
			}
		}
		sgData, err := json.MarshalIndent(result.SecurityGroupPolicy, "", "  ")
		if err != nil {
			return c.fail(1, "cannot_encode_target_design")
		}
		files = append(files, commandio.File{Path: filepath.Join(out, "security-group-policy.json"), Data: append(sgData, '\n')})
	} else if result.Status != "BLOCK" && result.Status != "NEEDS_INPUT" {
		return c.fail(1, "invalid_target_design_result")
	}
	bytes := 0
	for _, file := range files {
		if len(file.Data) > cfg.MaxOutputBytes-bytes {
			return c.fail(1, "target_design_limit")
		}
		bytes += len(file.Data)
	}
	if err := os.Mkdir(out, 0700); err != nil {
		return c.fail(1, "cannot_create_output_directory")
	}
	if err := commandio.WriteNewFiles(files); err != nil {
		// WriteNewFiles removes its own files. Remove only the now-empty directory.
		_ = os.Remove(out)
		return c.fail(1, "cannot_save_target_design; choose a new directory")
	}
	if _, err := fmt.Fprintf(c.stdout, "Target design saved: status=%s options=%d review_required=true\n", result.Status, len(result.Options)); err != nil {
		return c.fail(1, "cannot_write_status")
	}
	if result.Status != "PASS" {
		return c.fail(1, "target_design_incomplete; inspect design.json and report.md")
	}
	if guided {
		cancel() // End the execution phase before waiting for human input.
		return c.capture(operatorCtx, out, cfg, bytes, provision, module, operationTimeout)
	}
	return 0
}

func composeCapture(ctx context.Context, cfg landingzone.Config) (landingzonecli.Generator, error) {
	return landingzone.NewAgent(ctx, cfg)
}

func (c command) capture(ctx context.Context, out string, cfg targetdesign.AgentConfig, writtenBytes int, provision bool, module string, operationTimeout time.Duration) int {
	remaining := cfg.MaxOutputBytes - writtenBytes
	if remaining <= 0 {
		return c.fail(1, "landing_zone_capture_limit")
	}
	factory := c.newCapture
	if factory == nil {
		factory = composeCapture
	}
	captureCfg := landingzone.Config{Timeout: cfg.Timeout, MaxInputBytes: 64 << 10, MaxOutputBytes: min(64<<10, remaining)}
	generator, err := factory(ctx, captureCfg)
	if err != nil {
		return c.fail(1, "cannot_initialize_landing_zone_capture")
	}
	session := landingzonecli.Session{Input: c.stdin, Output: c.stdout, Generator: generator, Actor: fmt.Sprintf("os-uid:%d", os.Geteuid()), Now: time.Now, MaxInputBytes: captureCfg.MaxInputBytes}
	result, captured, err := session.Capture(ctx, filepath.Join(out, "design.json"), 64<<20)
	if err != nil {
		return c.fail(1, "landing_zone_capture_incomplete; design artifacts preserved")
	}
	if !captured {
		_, err := fmt.Fprintln(c.stdout, "Design approval declined; landing-zone inputs were not collected.")
		if err != nil {
			return c.fail(1, "cannot_write_status")
		}
		return 0
	}
	if landingzonecli.Save(ctx, filepath.Join(out, "landing-zone-request.json"), result, captureCfg.MaxOutputBytes) != nil {
		return c.fail(1, "cannot_save_landing_zone_request; design artifacts preserved")
	}
	if _, err := fmt.Fprintln(c.stdout, "Landing-zone request saved: status=captured design_sync=not_checked execution=not_started"); err != nil {
		return c.fail(1, "cannot_write_status")
	}
	if provision {
		if err := landingzonecli.Provision(ctx, c.stdin, c.stdout, result, out, module, operationTimeout); err != nil {
			if os.Getenv("IBM_API_KEY") == "" {
				return c.fail(1, "set IBM_API_KEY in the process environment; captured request preserved")
			}
			return c.fail(1, "provisioning_failed; inspect execution-status.json and reconcile any uncertain apply before retrying")
		}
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
		return "target_design_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "target_design_timeout"
	case errors.Is(err, targetdesign.ErrInvalidInput):
		return "invalid_target_design_input"
	case errors.Is(err, targetdesign.ErrLimit):
		return "target_design_limit"
	case errors.Is(err, targetdesign.ErrReferences):
		return "target_design_references_unavailable"
	default:
		return "target_design_failed"
	}
}
