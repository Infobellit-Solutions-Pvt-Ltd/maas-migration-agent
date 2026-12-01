// Command workspace serves the local chat UI that runs Discovery → Source Design →
// Profile Mapping → Target Design → landing-zone capture. It never runs Terraform.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/ibmcloud"
	terraformclient "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/terraform"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzoneprovision"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/workspace"
)

const maxDiscoveryBytes = 64 << 20

type config struct {
	addr, discoveryFile, runsDir, appDir, terraformDir  string
	discoveryTimeout, providerTimeout, operationTimeout time.Duration
	stageTimeout                                        time.Duration
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	var cfg config
	flags := flag.NewFlagSet("workspace", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&cfg.addr, "addr", "127.0.0.1:8080", "Loopback listen address")
	flags.StringVar(&cfg.discoveryFile, "discovery", "discovery.json", "Saved discovery JSON used when IBM_API_KEY is unset")
	flags.StringVar(&cfg.runsDir, "runs", "out/runs", "Directory for per-run private artifacts")
	flags.StringVar(&cfg.appDir, "app-dir", ".", "Root containing reviewed rules and skills")
	flags.DurationVar(&cfg.discoveryTimeout, "discovery-timeout", 10*time.Minute, "Live discovery timeout")
	flags.DurationVar(&cfg.providerTimeout, "provider-timeout", 30*time.Second, "Provider request timeout")
	flags.DurationVar(&cfg.stageTimeout, "timeout", 30*time.Second, "Timeout for each offline stage")
	flags.StringVar(&cfg.terraformDir, "terraform-dir", "vsi-landing-zone-2", "Reviewed Terraform template directory")
	flags.DurationVar(&cfg.operationTimeout, "operation-timeout", 10*time.Minute, "Timeout for each IBM CLI/Terraform operation")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		_, _ = fmt.Fprintln(stderr, "invalid arguments; use -h")
		return 2
	}
	if flags.NArg() != 0 || !loopback(cfg.addr) || cfg.runsDir == "" || cfg.discoveryTimeout <= 0 || cfg.providerTimeout <= 0 || cfg.stageTimeout <= 0 || cfg.operationTimeout <= 0 || cfg.terraformDir == "" {
		_, _ = fmt.Fprintln(stderr, "invalid arguments; -addr must be a loopback address; use -h")
		return 2
	}
	apiKey := strings.TrimSpace(getenv("IBM_API_KEY"))
	stages, err := composeStages(ctx, cfg, apiKey)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "cannot compose stages; check configuration")
		return 2
	}
	server, err := workspace.New(stages, workspace.Config{RunsDir: cfg.runsDir, Actor: fmt.Sprintf("workspace-ui:os-uid:%d", os.Geteuid()), Now: time.Now, Context: ctx})
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "cannot create workspace")
		return 2
	}
	listener, err := net.Listen("tcp", cfg.addr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "cannot listen on the requested address")
		return 1
	}
	source, provision := "saved discovery file", "disabled (IBM_API_KEY unset)"
	if apiKey != "" {
		source, provision = "live IBM Cloud discovery", "enabled"
	}
	_, _ = fmt.Fprintf(stdout, "Workspace on http://%s (discovery: %s; provisioning: %s). Ctrl+C to stop.\n", listener.Addr(), source, provision)
	httpServer := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan error, 1)
	go func() { done <- httpServer.Serve(listener) }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			_, _ = fmt.Fprintln(stderr, "workspace server stopped unexpectedly")
			return 1
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
	}
	return 0
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func composeStages(ctx context.Context, cfg config, apiKey string) (workspace.Stages, error) {
	source, err := sourcedesign.NewAgent(ctx, sourcedesign.AgentDependencies{Builder: sourcedesign.NewBuilder(), Renderer: drawio.NewRenderer()},
		sourcedesign.AgentConfig{Mode: evidence.Mode("autonomous"), Timeout: cfg.stageTimeout, MaxResources: 5000, MaxXMLBytes: 10 << 20})
	if err != nil {
		return workspace.Stages{}, err
	}
	mapping, err := profilemapping.NewAgent(ctx, profilemapping.AgentConfig{Timeout: cfg.stageTimeout, MaxResources: 5000, MaxInputBytes: 64 << 20, MaxOutputBytes: 10 << 20})
	if err != nil {
		return workspace.Stages{}, err
	}
	target, err := targetdesign.NewAgent(ctx, targetdesign.AgentConfig{Timeout: cfg.stageTimeout, MaxResources: 5000, MaxInputBytes: 64 << 20, MaxOutputBytes: 10 << 20, MaxRules: 200, AppDir: cfg.appDir})
	if err != nil {
		return workspace.Stages{}, err
	}
	capture, err := landingzone.NewAgent(ctx, landingzone.Config{Timeout: cfg.stageTimeout, MaxInputBytes: 64 << 10, MaxOutputBytes: 64 << 10})
	if err != nil {
		return workspace.Stages{}, err
	}
	stages := workspace.Stages{
		Discover:       discoverer(cfg, apiKey),
		SourceDesign:   source.Generate,
		ProfileMapping: mapping.Generate,
		TargetDesign:   target.Generate,
		LandingZone:    capture.Generate,
	}
	if apiKey != "" {
		stages.PlanLandingZone, stages.ApplyLandingZone = provisioner(cfg, apiKey)
	}
	return stages, nil
}

// provisioner opens an isolated IBM CLI/Terraform client per operation and closes it afterwards.
// Apply needs no CLI login: Terraform authenticates with the key in its process environment.
func provisioner(cfg config, apiKey string) (
	func(context.Context, landingzone.Result, landingzoneprovision.Parameters, string) (*landingzoneprovision.Plan, error),
	func(context.Context, *landingzoneprovision.Plan, string) error,
) {
	newClient := func() (*terraformclient.Client, error) {
		return terraformclient.NewClient(terraformclient.Config{APIKey: apiKey, Timeout: cfg.operationTimeout, MaxResponseBytes: 64 << 20})
	}
	plan := func(ctx context.Context, record landingzone.Result, p landingzoneprovision.Parameters, dir string) (*landingzoneprovision.Plan, error) {
		client, err := newClient()
		if err != nil {
			return nil, err
		}
		defer func() { _ = client.Close() }()
		return landingzoneprovision.Prepare(ctx, client, record, p, cfg.terraformDir, dir)
	}
	apply := func(ctx context.Context, p *landingzoneprovision.Plan, phrase string) error {
		client, err := newClient()
		if err != nil {
			return err
		}
		defer func() { _ = client.Close() }()
		return landingzoneprovision.Apply(ctx, client, p, phrase, fmt.Sprintf("os-uid:%d", os.Geteuid()))
	}
	return plan, apply
}

// discoverer runs live discovery when a key is configured, otherwise loads the saved file.
// The key stays in this closure; it is never part of a graph input, response or artifact.
func discoverer(cfg config, apiKey string) func(context.Context) (discovery.Result, error) {
	if apiKey == "" {
		return func(context.Context) (discovery.Result, error) {
			var result discovery.Result
			err := commandio.ReadJSON(cfg.discoveryFile, maxDiscoveryBytes, &result)
			return result, err
		}
	}
	return func(ctx context.Context) (discovery.Result, error) {
		client, err := classic.NewClient(classic.Config{Timeout: cfg.providerTimeout})
		if err != nil {
			return discovery.Result{}, err
		}
		defer client.Close()
		managed, err := ibmcloud.NewClient(ibmcloud.Config{Timeout: cfg.providerTimeout})
		if err != nil {
			return discovery.Result{}, err
		}
		defer managed.Close()
		agent, err := discovery.NewAgent(ctx)
		if err != nil {
			return discovery.Result{}, err
		}
		service, err := discovery.NewService(discovery.Dependencies{Classic: client, ManagedServices: managed, Analyzer: agent}, discovery.ServiceConfig{Timeout: cfg.discoveryTimeout, Mode: evidence.Mode("autonomous")})
		if err != nil {
			return discovery.Result{}, err
		}
		return service.Discover(ctx, apiKey)
	}
}
