// Command orchestrator serves the Orchestration Layer JSON API on loopback.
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

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/observability"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/orchestration"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	loadDotEnv(".env")
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	flags := flag.NewFlagSet("orchestrator", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", "127.0.0.1:8090", "Loopback listen address")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return 0
		}
		_, _ = fmt.Fprintln(stderr, "invalid arguments; use -h")
		return 2
	}
	if flags.NArg() != 0 || !loopback(*addr) {
		_, _ = fmt.Fprintln(stderr, "invalid arguments; -addr must be a loopback address; use -h")
		return 2
	}
	databaseURL := strings.TrimSpace(getenv("MAAS_DATABASE_URL"))
	if databaseURL == "" {
		_, _ = fmt.Fprintln(stderr, "MAAS_DATABASE_URL is required")
		return 2
	}
	if strings.TrimSpace(getenv("MAAS_JWT_SECRET")) == "" {
		_, _ = fmt.Fprintln(stderr, "MAAS_JWT_SECRET is required")
		return 2
	}

	obsCfg := observability.ConfigFromEnv(getenv)
	if err := observability.SetupLogger(obsCfg); err != nil {
		_, _ = fmt.Fprintf(stderr, "cannot configure logger: %v\n", err)
		return 1
	}
	defer observability.CloseLogger()
	tel := observability.New(obsCfg)

	agentMode := strings.ToLower(strings.TrimSpace(getenv("MAAS_AGENT_MODE")))
	var (
		rt  *orchestration.Runtime
		err error
	)
	if agentMode == "fixture" {
		rt, err = orchestration.Open(ctx, databaseURL)
	} else {
		deps, closeDeps, depErr := orchestration.RealAgentDependencies(ctx, getenv)
		if depErr != nil {
			_, _ = fmt.Fprintf(stderr, "cannot initialize real agents: %v\n", depErr)
			return 1
		}
		defer closeDeps()
		rt, err = orchestration.OpenWithRealAgents(ctx, databaseURL, deps)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "cannot open orchestrator database")
		return 1
	}
	rt.SetJWTSecret(strings.TrimSpace(getenv("MAAS_JWT_SECRET")))
	rt.SetTelemetry(tel)
	rt.StartNotificationWorker(ctx)
	rt.StartRsyncReconciler(ctx)
	defer rt.StopNotificationWorker()
	defer rt.Close()

	metricsShutdown, err := observability.ServeMetrics(obsCfg.MetricsAddr, tel.Metrics.Handler())
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "cannot listen on metrics %s: %v\n", obsCfg.MetricsAddr, err)
		return 1
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "cannot listen on %s: %v\n", *addr, err)
		return 1
	}
	handler, cleanup, err := rt.UnifiedHandler(ctx, databaseURL, getenv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "cannot initialize unified agent workflow: %v\n", err)
		return 1
	}
	defer cleanup()
	server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(ln) }()
	observability.Log(ctx, observability.Event{
		Msg: "orchestrator listening", Event: "PROCESS_UP", Outcome: "STARTED",
		Extra: map[string]any{"addr": *addr, "metrics_addr": obsCfg.MetricsAddr, "tracing": obsCfg.TracingEnabled},
	})
	_, _ = fmt.Fprintf(stdout, "orchestrator listening on http://%s (metrics http://%s/metrics)\n", *addr, obsCfg.MetricsAddr)
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rt.StopNotificationWorker()
		_ = server.Shutdown(shutdown)
		_ = metricsShutdown(shutdown)
		return 0
	case err := <-errCh:
		rt.StopNotificationWorker()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			_, _ = fmt.Fprintf(stderr, "orchestrator server failed: %v\n", err)
			return 1
		}
		return 0
	}
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
