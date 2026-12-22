// Command orchestration-api is a compatibility entry point for the unified
// Main Orchestrator. It serves the same handler and the same database as
// cmd/orchestrator (MAAS_DATABASE_URL). It does not start an independent
// agentsorch runtime or use the legacy Agents API database.
//
// Deprecated: point clients at cmd/orchestrator on 127.0.0.1:8090.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/observability"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/orchestration"
	"github.com/joho/godotenv"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Duration("provider-timeout", 30*time.Second, "accepted for compatibility; provider timeout is fixed by the unified runtime")
	storeMode := flag.String("store", "postgres", "persistence backend: postgres")
	flag.Parse()

	if err := godotenv.Load(".env"); err != nil {
		fmt.Fprintln(os.Stderr, "note: .env not loaded:", err)
	}
	if strings.ToLower(*storeMode) == "memory" {
		fmt.Fprintln(os.Stderr, "memory store is not supported by the compatibility entry point; it uses the Main Orchestrator database")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	databaseURL := strings.TrimSpace(os.Getenv("MAAS_DATABASE_URL"))
	if databaseURL == "" {
		fmt.Fprintln(os.Stderr, "MAAS_DATABASE_URL is required")
		os.Exit(2)
	}
	if strings.TrimSpace(os.Getenv("MAAS_JWT_SECRET")) == "" {
		fmt.Fprintln(os.Stderr, "MAAS_JWT_SECRET is required")
		os.Exit(2)
	}

	agentMode := strings.ToLower(strings.TrimSpace(os.Getenv("MAAS_AGENT_MODE")))
	var (
		rt  *orchestration.Runtime
		err error
	)
	if agentMode == "fixture" {
		rt, err = orchestration.Open(ctx, databaseURL)
	} else {
		deps, closeDeps, depErr := orchestration.RealAgentDependencies(ctx, os.Getenv)
		if depErr != nil {
			fmt.Fprintln(os.Stderr, "cannot initialize real agents:", depErr)
			os.Exit(1)
		}
		defer closeDeps()
		rt, err = orchestration.OpenWithRealAgents(ctx, databaseURL, deps)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot open orchestrator database:", err)
		os.Exit(2)
	}
	defer rt.Close()
	rt.SetJWTSecret(strings.TrimSpace(os.Getenv("MAAS_JWT_SECRET")))
	rt.SetTelemetry(observability.New(observability.ConfigFromEnv(os.Getenv)))
	rt.StartNotificationWorker(ctx)
	defer rt.StopNotificationWorker()

	handler, cleanup, err := rt.UnifiedHandler(ctx, databaseURL, os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot initialize unified agent workflow:", err)
		os.Exit(1)
	}
	defer cleanup()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(1)
	}
	httpSrv := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdown)
	}()

	fmt.Println("compatibility orchestration-api listening on", *addr, "(delegates to unified Main Orchestrator; deprecated)")
	if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
