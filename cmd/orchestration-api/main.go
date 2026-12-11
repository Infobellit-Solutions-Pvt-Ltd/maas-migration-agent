// Command orchestration-api serves /v1 Discovery orchestration endpoints.
// Default store is PostgreSQL via DATABASE_URL; use -store memory for ephemeral local runs.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/api"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/ibmcloud"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/joho/godotenv"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	providerTimeout := flag.Duration("provider-timeout", 30*time.Second, "provider request timeout")
	storeMode := flag.String("store", "postgres", "persistence backend: postgres|memory")
	flag.Parse()

	if err := godotenv.Load(".env"); err != nil {
		fmt.Fprintln(os.Stderr, "note: .env not loaded:", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var (
		st       store.Store
		pg       *store.Postgres
		storeLog string
	)
	switch strings.ToLower(*storeMode) {
	case "memory":
		st = store.NewMemory()
		storeLog = "store=memory"
	case "postgres", "":
		dbURL := os.Getenv("DATABASE_URL")
		if dbURL == "" {
			fmt.Fprintln(os.Stderr, "DATABASE_URL required for -store postgres (or pass -store memory)")
			os.Exit(2)
		}
		var err error
		pg, err = store.OpenPostgres(ctx, dbURL)
		if err != nil {
			fmt.Fprintln(os.Stderr, "postgres:", err)
			os.Exit(2)
		}
		defer pg.Close()
		if err := pg.Migrate(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "migrate:", err)
			os.Exit(2)
		}
		st = pg
		storeLog = "store=postgres"
	default:
		fmt.Fprintln(os.Stderr, "unknown -store value; use postgres or memory")
		os.Exit(2)
	}

	classicClient, err := classic.NewClient(classic.Config{Timeout: *providerTimeout, IncludeSubnets: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, "classic client:", err)
		os.Exit(2)
	}
	defer classicClient.Close()
	managed, err := ibmcloud.NewClient(ibmcloud.Config{Timeout: *providerTimeout})
	if err != nil {
		fmt.Fprintln(os.Stderr, "ibmcloud client:", err)
		os.Exit(2)
	}
	defer managed.Close()
	agent, err := discovery.NewAgent(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "discovery agent:", err)
		os.Exit(2)
	}
	orch, _, _, _, _, _ := agentsorch.WireOrchestration(st, toolgateway.DiscoveryDeps{
		Classic:  classicClient,
		Managed:  managed,
		Analyzer: agent,
		// SoftLayer LIVE only when IBM_API_KEY is set; without it LIVE ValidateAccount fails ACCESS/EXCEPTION.
		// File import (POST .../discovery/import-file) does not need the key.
		Resolve: func(_ context.Context, accountRef string) (string, error) {
			key := os.Getenv("IBM_API_KEY")
			if key == "" {
				return "", fmt.Errorf("IBM_API_KEY not set for account_ref %s (LIVE SoftLayer requires key; use import-file without key)", accountRef)
			}
			return key, nil
		},
	}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	orch.StartLeaseSweeper(ctx, 30*time.Second)
	srv := api.NewServer(st, orch)
	httpSrv := &http.Server{Addr: *addr, Handler: withConsoleCORS(srv.Mux), ReadHeaderTimeout: 10 * time.Second}

	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdown)
	}()

	fmt.Println("orchestration-api listening on", *addr, storeLog)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Console origins match the bun frontend on :3000 (localhost / WSL private IP).
var consoleOrigins = map[string]struct{}{
	"http://localhost:3000": {},
	"http://127.0.0.1:3000": {},
}

func consoleOriginAllowed(origin string) bool {
	if origin == "" {
		return false
	}
	if _, ok := consoleOrigins[origin]; ok {
		return true
	}
	// WSL eth0 / private LAN frontend, e.g. http://172.20.x.x:3000
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if u.Port() != "3000" {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

func withConsoleCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if consoleOriginAllowed(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type, X-Tenant-Id, X-User-Id, X-Request-Id, Idempotency-Key")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
