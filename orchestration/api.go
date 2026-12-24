// Package orchestration is the public Orchestration Layer API used by cmd/orchestrator
// and by tests that live outside this module.
package orchestration

import (
	"context"
	"net/http"
	"os"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	realagents "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/agents/real"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/contract"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/notify"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/observability"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/waveplanner"
)

const testJWTSecret = "maas-local-jwt-secret"

type (
	Actor                     = orchestrator.Actor
	CreateProjectRequest      = orchestrator.CreateProjectRequest
	ProjectView               = orchestrator.ProjectView
	VMView                    = orchestrator.VMView
	StageView                 = orchestrator.StageView
	ExecutionView             = orchestrator.ExecutionView
	HandoffView               = orchestrator.HandoffView
	HistoryView               = orchestrator.HistoryView
	ApproveRequest            = orchestrator.ApproveRequest
	StartResult               = orchestrator.StartResult
	TokenRequest              = orchestrator.TokenRequest
	TokenResponse             = orchestrator.TokenResponse
	EscalationView            = orchestrator.EscalationView
	EscalationDecisionRequest = orchestrator.EscalationDecisionRequest
	ResumeRequest             = orchestrator.ResumeRequest
	ResumePlan                = orchestrator.ResumePlan
	ResumeAction              = orchestrator.ResumeAction
	ActionApproveRequest      = orchestrator.ActionApproveRequest
	ActionApprovalView        = orchestrator.ActionApprovalView
	TerraformExecuteResult    = orchestrator.TerraformExecuteResult
	RsyncStageRequest         = orchestrator.RsyncStageRequest
	RsyncStageArtifactView    = orchestrator.RsyncStageArtifactView
	RsyncExecuteResult        = orchestrator.RsyncExecuteResult
	ReadinessExecuteResult    = orchestrator.ReadinessExecuteResult
	CreateReportResult        = orchestrator.CreateReportResult
	ReportView                = orchestrator.ReportView
	ArtifactIndexItem         = orchestrator.ArtifactIndexItem
	StageValidationView       = orchestrator.StageValidationView
	StageAgent                = contract.StageAgent
	ExecutionEnvelope            = contract.ExecutionEnvelope
	ResultEnvelope               = contract.ResultEnvelope
	Error                        = orchestrator.Error
	RealAgentDeps                = realagents.Deps
	CreateProjectTarget          = orchestrator.CreateProjectTarget
	SelectVMsRequest             = orchestrator.SelectVMsRequest
	StarWindPrecheckResult       = orchestrator.StarWindPrecheckResult
	StarWindMigrateExecuteResult = orchestrator.StarWindMigrateExecuteResult
	RecoveryOutcomeView          = orchestrator.RecoveryOutcomeView
	HyperVReadinessOptions       = orchestrator.HyperVReadinessOptions
	WavePlanRequest              = orchestrator.WavePlanRequest
	ApproveWavePlanRequest       = orchestrator.ApproveWavePlanRequest
	SetConcurrencyRequest        = orchestrator.SetConcurrencyRequest
	WavePlanView                 = orchestrator.WavePlanView
	WaveView                     = orchestrator.WaveView
	WaveVMStatus                 = orchestrator.WaveVMStatus
	WaveVMCounts                 = orchestrator.WaveVMCounts
	MigrationWindow              = waveplanner.MigrationWindow
	DependencyEdge               = waveplanner.DependencyEdge
	BlockedVM                    = waveplanner.BlockedVM
	WaveControlsView             = orchestrator.WaveControlsView
	WaveDashboardItem            = orchestrator.WaveDashboardItem
	WaveDashboardView            = orchestrator.WaveDashboardView
	VMDashboardItem              = orchestrator.VMDashboardItem
	VMDashboardView              = orchestrator.VMDashboardView
	ExceptionView                = orchestrator.ExceptionView
	ExceptionInboxView           = orchestrator.ExceptionInboxView
	RecordExceptionRequest       = orchestrator.RecordExceptionRequest
	RouteExceptionResult         = orchestrator.RouteExceptionResult
	PrepareTerraformPlanRequest  = orchestrator.PrepareTerraformPlanRequest
	PrepareTerraformPlanView     = orchestrator.PrepareTerraformPlanView
)

// Runtime is one Orchestrator process bound to PostgreSQL.
type Runtime struct {
	store  *store.Store
	orch   *orchestrator.Orchestrator
	notify *notify.Service
	worker *notify.Worker
}

// Open connects, migrates, and constructs the default five-agent Orchestrator.
func Open(ctx context.Context, databaseURL string) (*Runtime, error) {
	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	orch, err := orchestrator.New(st, nil)
	if err != nil {
		st.Close()
		return nil, err
	}
	orch.SetJWTSecret(jwtSecret())
	rt := &Runtime{store: st, orch: orch}
	rt.initNotify(os.Getenv)
	return rt, nil
}

// OpenWithAgents constructs an Orchestrator with a custom StageAgent registry.
func OpenWithAgents(ctx context.Context, databaseURL string, registry map[string]StageAgent) (*Runtime, error) {
	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	orch, err := orchestrator.New(st, registry)
	if err != nil {
		st.Close()
		return nil, err
	}
	orch.SetJWTSecret(jwtSecret())
	rt := &Runtime{store: st, orch: orch}
	rt.initNotify(os.Getenv)
	return rt, nil
}

func (r *Runtime) initNotify(getenv func(string) string) {
	if r == nil || r.store == nil || r.orch == nil {
		return
	}
	cfg := notify.ConfigFromEnv(getenv)
	var provider notify.Provider
	if cfg.WebhookReady() {
		provider = notify.NewTeamsProvider(cfg.WebhookURL, cfg.HTTPTimeout)
	}
	svc := notify.NewService(r.store, cfg, provider, nil)
	r.notify = svc
	r.orch.SetNotifier(svc)
	r.worker = notify.NewWorker(svc, r.store, cfg, nil)
}

// StartNotificationWorker starts the async outbox worker.
func (r *Runtime) StartNotificationWorker(ctx context.Context) {
	if r == nil || r.worker == nil {
		return
	}
	if tel := r.Telemetry(); tel != nil && tel.Metrics != nil && r.notify != nil {
		cfg := r.notify.Config()
		var provider notify.Provider
		if cfg.WebhookReady() {
			provider = notify.NewTeamsProvider(cfg.WebhookURL, cfg.HTTPTimeout)
		}
		svc := notify.NewService(r.store, cfg, provider, tel.Metrics)
		r.notify = svc
		r.orch.SetNotifier(svc)
		r.worker = notify.NewWorker(svc, r.store, cfg, tel.Metrics)
	}
	r.worker.Start(ctx)
}

// StopNotificationWorker stops the async outbox worker.
func (r *Runtime) StopNotificationWorker() {
	if r != nil && r.worker != nil {
		r.worker.Stop()
	}
}

// StartRsyncReconciler starts the background Echo v1.2 outcome reconciler.
func (r *Runtime) StartRsyncReconciler(ctx context.Context) {
	if r == nil || r.orch == nil {
		return
	}
	r.orch.StartRsyncReconciler(ctx)
}

// NotificationService returns the notify service (tests).
func (r *Runtime) NotificationService() *notify.Service {
	if r == nil {
		return nil
	}
	return r.notify
}

// NotificationWorker returns the notify worker (tests).
func (r *Runtime) NotificationWorker() *notify.Worker {
	if r == nil {
		return nil
	}
	return r.worker
}

// OpenWithRealAgents constructs an Orchestrator wired to the real Stages 1-4 agents
// (Discovery, Source Design, Profile Mapping, Target Design) via internal/toolgateway,
// keeping Stage 5 (MEA) bound to the Orchestrator Tool Gateway.
func OpenWithRealAgents(ctx context.Context, databaseURL string, deps RealAgentDeps) (*Runtime, error) {
	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	registry := realagents.Registry(st, deps)
	orch, err := orchestrator.New(st, registry)
	if err != nil {
		st.Close()
		return nil, err
	}
	orch.SetJWTSecret(jwtSecret())
	rt := &Runtime{store: st, orch: orch}
	rt.initNotify(os.Getenv)
	return rt, nil
}

func jwtSecret() string {
	if secret := strings.TrimSpace(os.Getenv("MAAS_JWT_SECRET")); secret != "" {
		return secret
	}
	return testJWTSecret
}

// SetJWTSecret replaces the HMAC secret used by HTTP JWT mint and parse.
func (r *Runtime) SetJWTSecret(secret string) {
	if r != nil && r.orch != nil {
		r.orch.SetJWTSecret(secret)
	}
}

// SetTelemetry attaches best-effort observability to the orchestrator.
func (r *Runtime) SetTelemetry(tel *observability.Telemetry) {
	if r != nil && r.orch != nil {
		r.orch.SetTelemetry(tel)
	}
}

// Telemetry returns the attached telemetry bundle.
func (r *Runtime) Telemetry() *observability.Telemetry {
	if r == nil || r.orch == nil {
		return nil
	}
	return r.orch.Telemetry()
}

// EnableTelemetry configures best-effort JSON metrics/tracing for process or tests.
func (r *Runtime) EnableTelemetry(tracing bool, otlpEndpoint string) {
	cfg := observability.Config{
		ServiceName:    "maas-orchestrator",
		TracingEnabled: tracing,
		OTLPEndpoint:   otlpEndpoint,
		MetricsAddr:    "127.0.0.1:9091",
	}
	if cfg.OTLPEndpoint == "" {
		cfg.OTLPEndpoint = "http://127.0.0.1:4318"
	}
	r.SetTelemetry(observability.New(cfg))
}

// MetricsText returns Prometheus exposition text for tests and probes.
func (r *Runtime) MetricsText() string {
	tel := r.Telemetry()
	if tel == nil || tel.Metrics == nil {
		return ""
	}
	return tel.Metrics.Expose()
}

// DefaultAgents returns a copy of the five contract agents (MEA includes Terraform planner).
func (r *Runtime) DefaultAgents() map[string]StageAgent {
	return r.orch.AgentRegistry()
}

// Close releases the database pool.
func (r *Runtime) Close() {
	if r != nil && r.store != nil {
		r.store.Close()
	}
}

// Handler returns the loopback JSON API.
func (r *Runtime) Handler() http.Handler { return orchestrator.Handler(r.orch) }

func (r *Runtime) CreateProject(ctx context.Context, actor Actor, req CreateProjectRequest) (ProjectView, error) {
	return r.orch.CreateProject(ctx, actor, req)
}
func (r *Runtime) GetProject(ctx context.Context, actor Actor, projectID string) (ProjectView, error) {
	return r.orch.GetProject(ctx, actor, projectID)
}
func (r *Runtime) ListVMs(ctx context.Context, actor Actor, projectID string) ([]VMView, error) {
	return r.orch.ListVMs(ctx, actor, projectID)
}
func (r *Runtime) ListStages(ctx context.Context, actor Actor, projectID string) ([]StageView, error) {
	return r.orch.ListStages(ctx, actor, projectID)
}
func (r *Runtime) ListExecutions(ctx context.Context, actor Actor, projectID, stagePath string) ([]ExecutionView, error) {
	return r.orch.ListExecutions(ctx, actor, projectID, stagePath)
}
func (r *Runtime) ListHandoffs(ctx context.Context, actor Actor, projectID string) ([]HandoffView, error) {
	return r.orch.ListHandoffs(ctx, actor, projectID)
}
func (r *Runtime) History(ctx context.Context, actor Actor, projectID string) (HistoryView, error) {
	return r.orch.History(ctx, actor, projectID)
}
func (r *Runtime) StartStage(ctx context.Context, actor Actor, projectID, stagePath, traceID string) (StartResult, error) {
	return r.orch.StartStage(ctx, actor, projectID, stagePath, traceID)
}
func (r *Runtime) Approve(ctx context.Context, actor Actor, projectID, stagePath string, req ApproveRequest) (StartResult, error) {
	return r.orch.Approve(ctx, actor, projectID, stagePath, req)
}
func (r *Runtime) MintLocalToken(req TokenRequest) (TokenResponse, error) {
	return r.orch.MintLocalToken(req)
}
func (r *Runtime) ListEscalations(ctx context.Context, actor Actor, projectID string) ([]EscalationView, error) {
	return r.orch.ListEscalations(ctx, actor, projectID)
}
func (r *Runtime) DecideEscalation(ctx context.Context, actor Actor, projectID, escalationID string, req EscalationDecisionRequest) (EscalationView, error) {
	return r.orch.DecideEscalation(ctx, actor, projectID, escalationID, req)
}
func (r *Runtime) RetryStage(ctx context.Context, actor Actor, projectID, stagePath, traceID string) (StartResult, error) {
	return r.orch.RetryStage(ctx, actor, projectID, stagePath, traceID)
}
func (r *Runtime) Resume(ctx context.Context, actor Actor, projectID string, apply bool) (ResumePlan, error) {
	return r.orch.Resume(ctx, actor, projectID, apply)
}
func (r *Runtime) ApproveAction(ctx context.Context, actor Actor, projectID, action string, req ActionApproveRequest) (ActionApprovalView, error) {
	return r.orch.ApproveAction(ctx, actor, projectID, action, req)
}
func (r *Runtime) ExecuteTerraformApply(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (TerraformExecuteResult, error) {
	return r.orch.ExecuteTerraformApply(ctx, actor, projectID, req)
}
func (r *Runtime) PrepareRsyncStageRequest(ctx context.Context, actor Actor, projectID string, req RsyncStageRequest) (RsyncStageArtifactView, error) {
	return r.orch.PrepareRsyncStageRequest(ctx, actor, projectID, req)
}
func (r *Runtime) ExecuteRsyncStage(ctx context.Context, actor Actor, projectID, action string, req ActionApproveRequest) (RsyncExecuteResult, error) {
	return r.orch.ExecuteRsyncStage(ctx, actor, projectID, action, req)
}
func (r *Runtime) ExecuteRsyncRetry(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (RsyncExecuteResult, error) {
	return r.orch.ExecuteRsyncRetry(ctx, actor, projectID, req)
}
func (r *Runtime) RunVMReadiness(ctx context.Context, actor Actor, projectID, sourceVMID string) (ReadinessExecuteResult, error) {
	return r.orch.RunVMReadiness(ctx, actor, projectID, sourceVMID)
}
func (r *Runtime) PollVMRsync(ctx context.Context, actor Actor, projectID, sourceVMID string) (VMView, error) {
	return r.orch.PollVMRsync(ctx, actor, projectID, sourceVMID)
}
func (r *Runtime) CreateReport(ctx context.Context, actor Actor, projectID string) (CreateReportResult, error) {
	return r.orch.CreateReport(ctx, actor, projectID)
}
func (r *Runtime) GetReport(ctx context.Context, actor Actor, projectID, reportID string) (ReportView, error) {
	return r.orch.GetReport(ctx, actor, projectID, reportID)
}
func (r *Runtime) ListProjectArtifacts(ctx context.Context, actor Actor, projectID string) ([]ArtifactIndexItem, error) {
	return r.orch.ListProjectArtifacts(ctx, actor, projectID)
}
func (r *Runtime) LatestStageValidation(ctx context.Context, actor Actor, projectID, stagePath string) (StageValidationView, error) {
	return r.orch.LatestStageValidation(ctx, actor, projectID, stagePath)
}

// RsyncFailNext injects a mock Echo stage failure (tests only).
func (r *Runtime) RsyncFailNext(workloadID, stage string) {
	if r != nil && r.orch != nil {
		r.orch.RsyncFailNext(workloadID, stage)
	}
}

func (r *Runtime) SelectVMs(ctx context.Context, actor Actor, projectID string, req SelectVMsRequest) (ProjectView, error) {
	return r.orch.SelectVMs(ctx, actor, projectID, req)
}
func (r *Runtime) RunStarWindPrecheck(ctx context.Context, actor Actor, projectID, sourceVMID string) (StarWindPrecheckResult, error) {
	return r.orch.RunStarWindPrecheck(ctx, actor, projectID, sourceVMID)
}
func (r *Runtime) ExecuteStarWindMigrate(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (StarWindMigrateExecuteResult, error) {
	return r.orch.ExecuteStarWindMigrate(ctx, actor, projectID, req)
}
func (r *Runtime) ExecuteStarWindRetry(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (StarWindMigrateExecuteResult, error) {
	return r.orch.ExecuteStarWindRetry(ctx, actor, projectID, req)
}
func (r *Runtime) RunHyperVVMReadiness(ctx context.Context, actor Actor, projectID, sourceVMID string, opts HyperVReadinessOptions) (ReadinessExecuteResult, error) {
	return r.orch.RunHyperVVMReadiness(ctx, actor, projectID, sourceVMID, opts)
}
func (r *Runtime) GetVMRecoveryOutcome(ctx context.Context, actor Actor, projectID, sourceVMID string) (RecoveryOutcomeView, error) {
	return r.orch.GetVMRecoveryOutcome(ctx, actor, projectID, sourceVMID)
}
func (r *Runtime) StarWindFailNext(sourceVMID string) {
	if r != nil && r.orch != nil {
		r.orch.StarWindFailNext(sourceVMID)
	}
}

// FailNextReportPDF forces CreateReport PDF generation to fail (tests only).
func (r *Runtime) FailNextReportPDF() {
	orchestrator.FailNextReportPDF()
}

// ResetReportRenderers restores default report renderers (tests only).
func (r *Runtime) ResetReportRenderers() {
	orchestrator.ResetReportRenderers()
}

// ArtifactInfo is a stored artifact summary for tests.
type ArtifactInfo struct {
	ID      string
	Kind    string
	Version int
	SHA256  string
}

// GetArtifact returns one stored artifact payload for credential scans in tests.
func (r *Runtime) GetArtifact(ctx context.Context, tenantID, projectID, artifactID string) ([]byte, string, string, error) {
	return bridge{store: r.store}.ReadArtifact(ctx, tenantID, projectID, artifactID)
}

// ListArtifacts returns stored artifacts for a project.
func (r *Runtime) ListArtifacts(ctx context.Context, tenantID, projectID string) ([]ArtifactInfo, error) {
	rows, err := r.store.ListArtifacts(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]ArtifactInfo, 0, len(rows))
	for _, a := range rows {
		out = append(out, ArtifactInfo{ID: a.ID, Kind: a.Kind, Version: a.Version, SHA256: a.SHA256})
	}
	return out, nil
}

// ExecSQL runs a statement for immutability checks.
func (r *Runtime) ExecSQL(ctx context.Context, sql string, args ...any) error {
	return r.store.ExecSQL(ctx, sql, args...)
}

// WriteJSONArtifact writes an artifact as a contract agent would.
func (r *Runtime) WriteJSONArtifact(ctx context.Context, tenantID, projectID, executionID, kind, schema string, payload []byte) (string, int, string, error) {
	return bridge{store: r.store}.WriteJSONArtifact(ctx, tenantID, projectID, executionID, kind, schema, payload)
}

func (r *Runtime) SetConcurrency(ctx context.Context, actor Actor, projectID string, req SetConcurrencyRequest) (ProjectView, error) {
	return r.orch.SetConcurrency(ctx, actor, projectID, req)
}

func (r *Runtime) CreateWavePlan(ctx context.Context, actor Actor, projectID string, req WavePlanRequest) (WavePlanView, error) {
	return r.orch.CreateWavePlan(ctx, actor, projectID, req)
}

func (r *Runtime) GetWavePlan(ctx context.Context, actor Actor, projectID string) (WavePlanView, error) {
	return r.orch.GetWavePlan(ctx, actor, projectID)
}

func (r *Runtime) ApproveWavePlan(ctx context.Context, actor Actor, projectID string, req ApproveWavePlanRequest) (WavePlanView, error) {
	return r.orch.ApproveWavePlan(ctx, actor, projectID, req)
}

func (r *Runtime) ReviseWavePlan(ctx context.Context, actor Actor, projectID string, req WavePlanRequest) (WavePlanView, error) {
	return r.orch.ReviseWavePlan(ctx, actor, projectID, req)
}

func (r *Runtime) ListWaves(ctx context.Context, actor Actor, projectID string) ([]WaveView, error) {
	return r.orch.ListWaves(ctx, actor, projectID)
}

func (r *Runtime) GetWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	return r.orch.GetWave(ctx, actor, projectID, waveID)
}

func (r *Runtime) StartWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	return r.orch.StartWave(ctx, actor, projectID, waveID)
}

func (r *Runtime) PauseWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	return r.orch.PauseWave(ctx, actor, projectID, waveID)
}

func (r *Runtime) StopWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	return r.orch.StopWave(ctx, actor, projectID, waveID)
}

func (r *Runtime) ResumeWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	return r.orch.ResumeWave(ctx, actor, projectID, waveID)
}

func (r *Runtime) GetWaveDashboard(ctx context.Context, actor Actor, projectID string) (WaveDashboardView, error) {
	return r.orch.GetWaveDashboard(ctx, actor, projectID)
}

func (r *Runtime) GetVMDashboard(ctx context.Context, actor Actor, projectID string) (VMDashboardView, error) {
	return r.orch.GetVMDashboard(ctx, actor, projectID)
}

func (r *Runtime) ListExceptions(ctx context.Context, actor Actor, projectID string) (ExceptionInboxView, error) {
	return r.orch.ListExceptions(ctx, actor, projectID)
}

func (r *Runtime) RecordException(ctx context.Context, actor Actor, projectID string, req RecordExceptionRequest) (ExceptionView, error) {
	return r.orch.RecordException(ctx, actor, projectID, req)
}

func (r *Runtime) RouteException(ctx context.Context, actor Actor, projectID, exceptionID string) (RouteExceptionResult, error) {
	return r.orch.RouteException(ctx, actor, projectID, exceptionID)
}

func (r *Runtime) PrepareTerraformPlan(ctx context.Context, actor Actor, projectID string, req PrepareTerraformPlanRequest) (PrepareTerraformPlanView, error) {
	return r.orch.PrepareTerraformPlan(ctx, actor, projectID, req)
}

func (r *Runtime) ExecuteTerraformLandingZone(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (TerraformExecuteResult, error) {
	return r.orch.ExecuteTerraformLandingZone(ctx, actor, projectID, req)
}

func (r *Runtime) ExecuteTerraformWaveVSIs(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (TerraformExecuteResult, error) {
	return r.orch.ExecuteTerraformWaveVSIs(ctx, actor, projectID, req)
}

type bridge struct{ store *store.Store }

func (b bridge) ReadArtifact(ctx context.Context, tenantID, projectID, artifactID string) ([]byte, string, string, error) {
	a, err := b.store.GetArtifact(ctx, tenantID, projectID, artifactID)
	if err != nil {
		return nil, "", "", err
	}
	return a.PayloadBytes, a.SchemaName, a.SHA256, nil
}

func (b bridge) WriteJSONArtifact(ctx context.Context, tenantID, projectID, executionID, kind, schema string, payload []byte) (string, int, string, error) {
	execID := executionID
	a, err := b.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: tenantID, ProjectID: projectID, Kind: kind, SchemaName: schema, Payload: payload,
		Origin: "AGENT", CreatedByExecutionID: &execID,
	})
	if err != nil {
		return "", 0, "", err
	}
	return a.ID, a.Version, a.SHA256, nil
}
