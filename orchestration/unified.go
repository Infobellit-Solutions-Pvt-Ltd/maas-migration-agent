package orchestration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/api"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/ibmcloud"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/notify"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

const consoleClientHeader = "X-MaaS-API"

// RealAgentDependencies builds the collectors and analyzer used by the real stage agents.
func RealAgentDependencies(ctx context.Context, getenv func(string) string) (RealAgentDeps, func(), error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	classicClient, err := classic.NewClient(classic.Config{Timeout: 30 * time.Second, IncludeSubnets: true})
	if err != nil {
		return RealAgentDeps{}, func() {}, fmt.Errorf("classic client: %w", err)
	}
	managed, err := ibmcloud.NewClient(ibmcloud.Config{Timeout: 30 * time.Second})
	if err != nil {
		classicClient.Close()
		return RealAgentDeps{}, func() {}, fmt.Errorf("ibmcloud client: %w", err)
	}
	analyzer, err := discovery.NewAgent(ctx)
	if err != nil {
		classicClient.Close()
		managed.Close()
		return RealAgentDeps{}, func() {}, fmt.Errorf("discovery agent: %w", err)
	}
	deps := RealAgentDeps{
		Discovery: toolgateway.DiscoveryDeps{
			Classic:  classicClient,
			Managed:  managed,
			Analyzer: analyzer,
			Resolve: func(_ context.Context, accountRef string) (string, error) {
				key := getenv("IBM_API_KEY")
				if key == "" {
					return "", fmt.Errorf("IBM_API_KEY not set for account_ref %s (LIVE SoftLayer requires key; use import-file without key)", accountRef)
				}
				return key, nil
			},
		},
	}
	return deps, func() {
		classicClient.Close()
		managed.Close()
	}, nil
}

// UnifiedHandler serves the Main Orchestrator API and the agent-stage API
// from one process and one database. Agent-stage requests are selected by
// the console header or by routes that exist only on the agent API.
func (r *Runtime) UnifiedHandler(ctx context.Context, databaseURL string, getenv func(string) string) (http.Handler, func(), error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	agentStore, err := store.OpenPostgres(ctx, databaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("open agent workflow store: %w", err)
	}
	closeFn := func() { agentStore.Close() }

	classicClient, err := classic.NewClient(classic.Config{Timeout: 30 * time.Second, IncludeSubnets: true})
	if err != nil {
		closeFn()
		return nil, nil, fmt.Errorf("classic client: %w", err)
	}
	managed, err := ibmcloud.NewClient(ibmcloud.Config{Timeout: 30 * time.Second})
	if err != nil {
		classicClient.Close()
		closeFn()
		return nil, nil, fmt.Errorf("ibmcloud client: %w", err)
	}
	analyzer, err := discovery.NewAgent(ctx)
	if err != nil {
		classicClient.Close()
		managed.Close()
		closeFn()
		return nil, nil, fmt.Errorf("discovery agent: %w", err)
	}
	agentOrch, _, _, _, _, _ := agentsorch.WireOrchestration(agentStore, toolgateway.DiscoveryDeps{
		Classic:  classicClient,
		Managed:  managed,
		Analyzer: analyzer,
		Resolve: func(_ context.Context, accountRef string) (string, error) {
			key := getenv("IBM_API_KEY")
			if key == "" {
				return "", fmt.Errorf("IBM_API_KEY not set for account_ref %s (LIVE SoftLayer requires key; use import-file without key)", accountRef)
			}
			return key, nil
		},
	}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	agentOrch.StartLeaseSweeper(ctx, 30*time.Second)

	cfg := notify.ConfigFromEnv(getenv)
	filter := strings.TrimSpace(getenv("MAAS_NOTIFY_EVENT_FILTER"))
	if err := r.ExecSQL(ctx, `
		INSERT INTO notification_settings (id, enabled, console_base_url, event_filter)
		VALUES (1, $1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled,
			console_base_url = EXCLUDED.console_base_url,
			event_filter = EXCLUDED.event_filter`,
		cfg.Enabled, cfg.ConsoleBaseURL, filter); err != nil {
		classicClient.Close()
		managed.Close()
		closeFn()
		return nil, nil, fmt.Errorf("notification settings: %w", err)
	}

	agentAPI := api.NewServer(agentStore, agentOrch)
	native := r.Handler()
	agentHandler := r.jwtAgentGateway(agentAPI.Mux, agentStore)

	cleanup := func() {
		classicClient.Close()
		managed.Close()
		closeFn()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// Browser preflight requests do not carry X-MaaS-API, so answer every
		// preflight here with the methods and headers the console uses.
		if req.Method == http.MethodOptions {
			writeConsoleCORS(w, req)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if routeToAgentAPI(req) {
			agentHandler.ServeHTTP(w, req)
			return
		}
		native.ServeHTTP(w, req)
	}), cleanup, nil
}

func routeToAgentAPI(r *http.Request) bool {
	path := r.URL.Path
	if path == "/v1/tenants" || strings.Contains(path, "/decisions") ||
		strings.HasSuffix(path, "/import") || strings.HasSuffix(path, "/import-file") ||
		strings.Contains(path, "/discovery/rvtools") ||
		strings.Contains(path, "/revisions") ||
		strings.Contains(path, "/failures") ||
		(strings.Contains(path, "/approvals/") && strings.HasSuffix(path, "/invalidate")) ||
		strings.HasSuffix(path, "/input") || strings.HasSuffix(path, "/diagram") ||
		strings.HasSuffix(path, "/run") || strings.HasSuffix(path, "/rerun") ||
		strings.HasSuffix(path, "/view") || strings.HasSuffix(path, "/result") ||
		strings.HasSuffix(path, "/tools") ||
		(strings.Contains(path, "/stages/") && strings.HasSuffix(path, "/artifacts")) {
		return true
	}
	if r.Method == http.MethodGet && strings.Contains(path, "/stages/") &&
		!strings.HasSuffix(path, "/validation") && !strings.HasSuffix(path, "/executions") {
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) == 5 {
			return true
		}
		if len(parts) == 7 && parts[5] == "executions" {
			return true
		}
	}
	if r.Header.Get(consoleClientHeader) == "console" {
		if path == "/v1/projects" ||
			strings.HasSuffix(path, "/approve") ||
			strings.HasSuffix(path, "/history") ||
			strings.HasSuffix(path, "/handoffs") ||
			strings.HasSuffix(path, "/executions") ||
			strings.HasSuffix(path, "/escalations") ||
			strings.HasSuffix(path, "/decision") ||
			strings.HasSuffix(path, "/resume") ||
			strings.HasSuffix(path, "/validation") {
			return true
		}
	}
	return false
}

func writeConsoleCORS(w http.ResponseWriter, req *http.Request) {
	origin := req.Header.Get("Origin")
	if origin == "http://localhost:3000" || origin == "http://127.0.0.1:3000" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type, Authorization, X-Tenant-Id, X-User-Id, X-Actor-Id, X-Request-Id, X-MaaS-API")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
		w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id")
	}
}

func (r *Runtime) jwtAgentGateway(next http.Handler, agentStore store.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		writeConsoleCORS(w, req)
		if req.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		host := req.Host
		if h, _, err := splitHost(req.Host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}

		if req.Method == http.MethodPost && req.URL.Path == "/v1/tenants" {
			r.bootstrapConsoleTenant(w, req, next, agentStore)
			return
		}

		actor, err := r.orch.ParseBearer(req.Header.Get("Authorization"))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthorized","message":"valid bearer token required"}`))
			return
		}
		if err := r.syncMemberships(req.Context(), agentStore, actor); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"forbidden","message":"membership could not be established"}`))
			return
		}
		req.Header.Set(api.HeaderTenantID, actor.TenantID)
		req.Header.Set(api.HeaderUserID, actor.UserID)
		next.ServeHTTP(w, req)
	})
}

func splitHost(hostport string) (string, string, error) {
	if strings.HasPrefix(hostport, "[") {
		end := strings.Index(hostport, "]")
		if end > 0 {
			return hostport[1:end], "", nil
		}
	}
	i := strings.LastIndex(hostport, ":")
	if i < 0 {
		return hostport, "", nil
	}
	return hostport[:i], hostport[i+1:], nil
}

func (r *Runtime) bootstrapConsoleTenant(w http.ResponseWriter, req *http.Request, next http.Handler, agentStore store.Store) {
	body, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	var in struct {
		ID     string `json:"id"`
		UserID string `json:"user_id"`
		Role   string `json:"role"`
	}
	_ = json.Unmarshal(body, &in)
	req.Body = io.NopCloser(bytes.NewReader(body))
	rec := &captureResponse{header: http.Header{}, status: http.StatusOK}
	next.ServeHTTP(rec, req)
	if rec.status >= 300 {
		for k, vals := range rec.header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
		return
	}
	var created struct {
		TenantID string `json:"tenant_id"`
		UserID   string `json:"user_id"`
	}
	if err := json.Unmarshal(rec.body.Bytes(), &created); err != nil {
		http.Error(w, "tenant response invalid", http.StatusInternalServerError)
		return
	}
	roles := []string{"PROJECT_OPERATOR", "APPROVER", "ENGINEER", "TENANT_ADMIN"}
	token, err := r.orch.MintLocalToken(TokenRequest{
		TenantID: created.TenantID,
		ActorID:  created.UserID,
		Roles:    roles,
	})
	if err != nil {
		http.Error(w, "token could not be issued", http.StatusInternalServerError)
		return
	}
	_ = r.syncMemberships(req.Context(), agentStore, Actor{TenantID: created.TenantID, UserID: created.UserID, Roles: roles})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"tenant_id":  created.TenantID,
		"user_id":    created.UserID,
		"token":      token.Token,
		"token_type": token.TokenType,
		"expires_in": token.ExpiresIn,
	})
}

func (r *Runtime) syncMemberships(ctx context.Context, s store.Store, actor Actor) error {
	if err := s.CreateUser(ctx, store.User{ID: actor.UserID, Subject: actor.UserID}); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate") && !strings.Contains(strings.ToLower(err.Error()), "conflict") {
		// Existing users are acceptable.
		if _, getErr := s.RoleFor(ctx, actor.TenantID, actor.UserID); getErr != nil {
			// Continue to membership insertion; duplicate user creation is ignored below if membership succeeds.
		}
	}
	roles := map[string]string{
		"PROJECT_OPERATOR": store.RoleOperator,
		"APPROVER":         store.RoleApprover,
		"ENGINEER":         store.RoleEngineer,
		"TENANT_ADMIN":     store.RoleAdmin,
		"AUDITOR":          store.RoleAuditor,
		"PLATFORM_ADMIN":   store.RoleAdmin,
	}
	wanted := make([]string, 0, len(actor.Roles))
	for _, role := range actor.Roles {
		mapped, ok := roles[role]
		if !ok {
			continue
		}
		wanted = append(wanted, mapped)
		if err := s.CreateMembership(ctx, store.Membership{
			ID:       membershipID(actor.TenantID, actor.UserID, mapped),
			TenantID: actor.TenantID,
			UserID:   actor.UserID,
			Role:     mapped,
		}); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate") && !strings.Contains(strings.ToLower(err.Error()), "conflict") {
			if !s.HasRole(ctx, actor.TenantID, actor.UserID, mapped) {
				return fmt.Errorf("membership for role %s: %w", mapped, err)
			}
		}
	}
	// Memberships follow the roles in the current token, so a role that is no
	// longer present in the token does not remain authorized.
	return r.ExecSQL(ctx, `
		DELETE FROM memberships
		WHERE tenant_id = $1 AND user_id = $2 AND NOT (role = ANY($3::text[]))`,
		actor.TenantID, actor.UserID, wanted)
}

func membershipID(tenantID, userID, role string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(tenantID+"|"+userID+"|"+role)).String()
}

type captureResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *captureResponse) Header() http.Header         { return c.header }
func (c *captureResponse) WriteHeader(status int)      { c.status = status }
func (c *captureResponse) Write(b []byte) (int, error) { return c.body.Write(b) }
