// Command discovery collects IBM Classic inventory for human review.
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
	"strings"
	"syscall"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/ibmcloud"
)

type discoverer interface {
	Discover(context.Context, string) (discovery.Result, error)
}

type config struct {
	apiKey, output           string
	mode                     string
	timeout, providerTimeout time.Duration
	includeSubnets           bool
}

type command struct {
	getenv         func(string) string
	stdout, stderr io.Writer
	newRunner      func(context.Context, config) (discoverer, func(), error)
}

func main() { os.Exit(execute()) }

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return (command{getenv: os.Getenv, stdout: os.Stdout, stderr: os.Stderr, newRunner: composeRunner}).run(ctx, os.Args[1:])
}

func (c command) run(ctx context.Context, args []string) int {
	var cfg config
	flags := flag.NewFlagSet("discovery", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&cfg.output, "output", "discovery.json", "New JSON output file")
	flags.DurationVar(&cfg.timeout, "timeout", 10*time.Minute, "Overall execution timeout")
	flags.DurationVar(&cfg.providerTimeout, "provider-timeout", 30*time.Second, "Provider request timeout")
	flags.StringVar(&cfg.mode, "mode", "autonomous", "Review mode: autonomous (test default) or assisted")
	flags.BoolVar(&cfg.includeSubnets, "include-subnets", true, "Collect Classic subnets (Phase-1 default on; discovery-input.collection.include_subnets)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(c.stdout)
			flags.PrintDefaults()
			return 0
		}
		return c.fail(2, "invalid arguments; use -h")
	}
	if flags.NArg() != 0 || cfg.timeout <= 0 || cfg.providerTimeout <= 0 || !evidence.Mode(cfg.mode).Valid() {
		return c.fail(2, "invalid arguments; use -h")
	}
	cfg.apiKey = c.getenv("IBM_API_KEY")
	if strings.TrimSpace(cfg.apiKey) == "" {
		return c.fail(2, "IBM_API_KEY is required")
	}

	if err := commandio.CheckOutputs(cfg.output); err != nil {
		return c.outputFailure(err)
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.timeout)
	defer cancel()
	if ctx.Err() != nil {
		return c.fail(1, "execution cancelled")
	}
	runner, closeRunner, err := c.newRunner(ctx, cfg)
	if err != nil {
		if ctx.Err() != nil {
			return c.fail(1, category(ctx.Err()))
		}
		return c.fail(2, "cannot compose discovery; check configuration")
	}
	defer closeRunner()
	result, runErr := runner.Discover(ctx, cfg.apiKey)
	if result.AccountID > 0 {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return c.fail(1, "cannot encode discovery output")
		}
		if err = commandio.WriteNewFiles([]commandio.File{{Path: cfg.output, Data: append(data, '\n')}}); err != nil {
			return c.outputFailure(err)
		}
		status := "unknown"
		switch result.AnalysisStatus {
		case discovery.AnalysisCompleted, discovery.AnalysisFailed, discovery.AnalysisNotRun:
			status = string(result.AnalysisStatus)
		}
		if _, err := fmt.Fprintf(c.stdout, "Discovery saved: resources=%d findings=%d analysis=%s review=%s review_required=%t\n", len(result.Inventory.Resources), len(result.Findings), status, result.Review.Status, result.RequiresReview); err != nil {
			return c.fail(1, "cannot write status")
		}
	}
	if runErr != nil {
		return c.fail(1, category(runErr))
	}
	if result.Review.Status == evidence.Blocked {
		return c.fail(1, "evidence_incomplete: "+evidence.BlockerSummary(result.Findings)+"; inspect saved findings")
	}
	if result.AccountID <= 0 {
		return c.fail(1, "discovery returned no validated account")
	}
	return 0
}

func (c command) fail(code int, message string) int {
	_, _ = fmt.Fprintln(c.stderr, message)
	return code
}

func (c command) outputFailure(err error) int {
	if errors.Is(err, commandio.ErrInvalidPath) {
		return c.fail(2, "invalid output path")
	}
	if errors.Is(err, commandio.ErrCleanup) {
		return c.fail(1, "output failed; newly created files may need manual cleanup")
	}
	if errors.Is(err, commandio.ErrExists) {
		return c.fail(1, "output already exists; choose a new destination")
	}
	return c.fail(1, "cannot save output")
}

func category(err error) string {
	var provider *integrations.ProviderError
	if errors.As(err, &provider) {
		return provider.Error()
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "discovery_cancelled: Discovery execution was cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "discovery_timeout: Discovery execution timed out"
	case errors.Is(err, integrations.ErrAPIKeyInvalid):
		return "invalid_api_key: IBM rejected the API key"
	case errors.Is(err, integrations.ErrIdentityLink):
		return "identity_link_required: IBM identity linking requires attention"
	case errors.Is(err, integrations.ErrCredentials):
		return "credentials_rejected: IBM rejected authentication"
	case errors.Is(err, integrations.ErrPermission):
		return "permission_denied: IBM denied inventory access"
	case errors.Is(err, integrations.ErrLimit):
		return "collection_limit: Inventory exceeded a configured limit"
	case errors.Is(err, evidence.ErrInvalid), errors.Is(err, discovery.ErrInvalidInput):
		return "invalid_inventory: inventory facts are malformed or identities conflict"
	default:
		return "discovery_failed: Discovery rules or provider collection failed"
	}
}

func composeRunner(ctx context.Context, cfg config) (discoverer, func(), error) {
	client, err := classic.NewClient(classic.Config{Timeout: cfg.providerTimeout, IncludeSubnets: cfg.includeSubnets})
	if err != nil {
		return nil, nil, err
	}
	managed, err := ibmcloud.NewClient(ibmcloud.Config{Timeout: cfg.providerTimeout})
	if err != nil {
		client.Close()
		return nil, nil, err
	}
	closeClients := func() { client.Close(); managed.Close() }
	success := false
	defer func() {
		if !success {
			closeClients()
		}
	}()
	agent, err := discovery.NewAgent(ctx)
	if err != nil {
		return nil, nil, err
	}
	service, err := discovery.NewService(discovery.Dependencies{Classic: client, ManagedServices: managed, Analyzer: agent}, discovery.ServiceConfig{Timeout: cfg.timeout, Mode: evidence.Mode(cfg.mode), Retry: discovery.DefaultRetry})
	if err != nil {
		return nil, nil, err
	}

	success = true
	return service, closeClients, nil
}
