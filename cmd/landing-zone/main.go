// Command landing-zone captures inputs and optionally provisions an approved saved plan.
package main

import (
	"context"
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
)

type command struct {
	stdin          io.ReadCloser
	stdout, stderr io.Writer
	newRunner      func(context.Context, landingzone.Config) (landingzonecli.Generator, error)
}

func main() { os.Exit(execute()) }
func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return (command{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, newRunner: composeRunner}).run(ctx, os.Args[1:])
}
func composeRunner(ctx context.Context, cfg landingzone.Config) (landingzonecli.Generator, error) {
	return landingzone.NewAgent(ctx, cfg)
}
func (c command) run(ctx context.Context, args []string) int {
	var design, out, requestPath, module string
	var provision bool
	var operationTimeout time.Duration
	var maxDesign int
	var cfg landingzone.Config
	flags := flag.NewFlagSet("landing-zone", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&provision, "provision", false, "After capture, authenticate, plan and request approval to apply Terraform")
	flags.StringVar(&requestPath, "request", "", "Previously captured request; requires -provision instead of -design")
	flags.StringVar(&module, "terraform-dir", "vsi-landing-zone-2", "Reviewed Terraform template directory")
	flags.DurationVar(&operationTimeout, "operation-timeout", 10*time.Minute, "Positive timeout for each IBM CLI/Terraform operation")
	flags.StringVar(&design, "design", "", "Saved successful Target Design JSON (required)")
	flags.StringVar(&out, "out", "landing-zone-request", "New private request directory")
	flags.DurationVar(&cfg.Timeout, "timeout", 30*time.Second, "Validation timeout; human prompts are excluded")
	flags.IntVar(&maxDesign, "max-design-bytes", 64<<20, "Combined design JSON and diagrams byte limit")
	flags.IntVar(&cfg.MaxInputBytes, "max-input-bytes", 64<<10, "Operator input and agent input byte limit")
	flags.IntVar(&cfg.MaxOutputBytes, "max-output-bytes", 64<<10, "Request JSON byte limit")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(c.stdout)
			flags.PrintDefaults()
			return 0
		}
		return c.fail(2, "invalid arguments; use -h")
	}
	if flags.NArg() != 0 || ((design == "") == (requestPath == "")) || (requestPath != "" && !provision) || operationTimeout <= 0 || !commandio.ValidDirectory(out) || cfg.Timeout <= 0 || cfg.MaxInputBytes <= 0 || cfg.MaxOutputBytes <= 0 || maxDesign <= 0 {
		return c.fail(2, "invalid arguments; use -h")
	}
	if requestPath != "" {
		var record landingzone.Result
		if commandio.ReadJSON(requestPath, cfg.MaxInputBytes, &record) != nil || landingzone.ValidateResult(record) != nil {
			return c.fail(1, "invalid_landing_zone_request")
		}
		if err := landingzonecli.Provision(ctx, c.stdin, c.stdout, record, filepath.Dir(requestPath), module, operationTimeout); err != nil {
			return c.provisionFailure(err)
		}
		return 0
	}
	if commandio.CheckNewDirectory(out) != nil {
		return c.fail(1, "output unavailable; choose a new directory with an existing, nonsymlinked parent")
	}
	runner, err := c.newRunner(ctx, cfg)
	if err != nil {
		return c.fail(1, "cannot_initialize_landing_zone_capture")
	}
	session := landingzonecli.Session{Input: c.stdin, Output: c.stdout, Generator: runner, Actor: fmt.Sprintf("os-uid:%d", os.Geteuid()), Now: time.Now, MaxInputBytes: cfg.MaxInputBytes}
	result, captured, err := session.Capture(ctx, design, maxDesign)
	if err != nil {
		return c.fail(1, "landing_zone_capture_incomplete; no request saved")
	}
	if !captured {
		if _, err := fmt.Fprintln(c.stdout, "Design approval declined; no landing-zone request saved."); err != nil {
			return c.fail(1, "cannot_write_status")
		}
		return 0
	}
	if err := os.Mkdir(out, 0700); err != nil {
		return c.fail(1, "cannot_create_output_directory")
	}
	if landingzonecli.Save(ctx, filepath.Join(out, "landing-zone-request.json"), result, cfg.MaxOutputBytes) != nil {
		_ = os.Remove(out)
		return c.fail(1, "cannot_save_landing_zone_request")
	}
	if _, err := fmt.Fprintln(c.stdout, "Landing-zone request saved: status=captured design_sync=not_checked execution=not_started"); err != nil {
		return c.fail(1, "cannot_write_status")
	}
	if provision {
		if err := landingzonecli.Provision(ctx, c.stdin, c.stdout, result, out, module, operationTimeout); err != nil {
			return c.provisionFailure(err)
		}
	}
	return 0
}
func (c command) provisionFailure(err error) int {
	switch {
	case os.Getenv("IBM_API_KEY") == "":
		return c.fail(1, "set IBM_API_KEY in the process environment; captured inputs were preserved")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return c.fail(1, "provisioning_cancelled; inspect execution-status.json before further action")
	default:
		return c.fail(1, "provisioning_failed; inspect execution-status.json and reconcile any uncertain apply before retrying")
	}
}
func (c command) fail(code int, message string) int {
	_, _ = fmt.Fprintln(c.stderr, message)
	return code
}
