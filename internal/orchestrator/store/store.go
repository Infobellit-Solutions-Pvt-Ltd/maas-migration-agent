// Package store persists Orchestrator project context, executions, artifacts,
// handoffs, Guided stage approvals, validations, and audit history in PostgreSQL.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/migrations"
)

// ErrNotFound is returned when a tenant-scoped row is missing.
var ErrNotFound = errors.New("not found")

// Store is a PostgreSQL-backed Orchestrator store.
type Store struct {
	pool *pgxpool.Pool
	q    querier
}

type querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconnCommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// pgconnCommandTag is the subset of pgconn.CommandTag used by this package.
type pgconnCommandTag interface {
	RowsAffected() int64
}

type poolQuerier struct{ pool *pgxpool.Pool }

func (p poolQuerier) Exec(ctx context.Context, sql string, arguments ...any) (pgconnCommandTag, error) {
	return p.pool.Exec(ctx, sql, arguments...)
}
func (p poolQuerier) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return p.pool.Query(ctx, sql, args...)
}
func (p poolQuerier) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return p.pool.QueryRow(ctx, sql, args...)
}

type txQuerier struct{ tx pgx.Tx }

func (t txQuerier) Exec(ctx context.Context, sql string, arguments ...any) (pgconnCommandTag, error) {
	return t.tx.Exec(ctx, sql, arguments...)
}
func (t txQuerier) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return t.tx.Query(ctx, sql, args...)
}
func (t txQuerier) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return t.tx.QueryRow(ctx, sql, args...)
}

// Open connects, verifies connectivity, and applies migrations.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("database connection string is required")
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("configure database: invalid MAAS_DATABASE_URL")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	s := &Store{pool: pool, q: poolQuerier{pool: pool}}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the pool.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping checks database connectivity for health probes.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("store is closed")
	}
	return s.pool.Ping(ctx)
}

const migrateLock int64 = 0x4D4141534D4947 // MAASMIG

// Migrate applies the embedded orchestration schema under a session advisory lock.
func (s *Store) Migrate(ctx context.Context) error {
	var last error
	for attempt := 0; attempt < 8; attempt++ {
		last = s.migrateOnce(ctx)
		if last == nil || !retryableMigrate(last) {
			return last
		}
		time.Sleep(time.Duration(attempt+1) * 50 * time.Millisecond)
	}
	return last
}

func (s *Store) migrateOnce(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLock); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", migrateLock)
	}()
	var ready bool
	if err := conn.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = 'schema_migrations'
		)`).Scan(&ready); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	for _, step := range []struct {
		version string
		sql     string
	}{
		{"001_orchestration", migrations.SQL},
		{"002_rbac_escalation", migrations.SQLRBAC},
		{"003_rsync_mea", migrations.SQLRsync},
		{"004_reports", migrations.SQLReports},
		{"005_reports_created_by_text", migrations.SQLReportsCreatedByText},
		{"006_notification_outbox", migrations.SQLNotificationOutbox},
		{"007_unified_agent_workflow", migrations.SQLUnifiedAgentWorkflow},
		{"008_phase2_hyperv_pilot", migrations.SQLPhase2HyperVPilot},
		{"009_phase2_waves", migrations.SQLPhase2Waves},
		{"010_phase2_exceptions", migrations.SQLPhase2Exceptions},
		{"011_rsync_echo_v12", migrations.SQLRsyncEchoV12},
	} {
		if ready {
			var applied bool
			if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, step.version).Scan(&applied); err != nil {
				return fmt.Errorf("migrate database: %w", err)
			}
			if applied {
				continue
			}
		}
		results, err := conn.Conn().PgConn().Exec(ctx, step.sql).ReadAll()
		if err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		for _, result := range results {
			if result.Err != nil {
				return fmt.Errorf("migrate database: %w", result.Err)
			}
		}
		if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT (version) DO NOTHING`, step.version); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		ready = true
	}
	return nil
}

func retryableMigrate(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "deadlock") || strings.Contains(msg, "duplicate key") || strings.Contains(msg, "tuple concurrently updated")
}

// InTx runs fn inside one transaction. Nested calls reuse the current transaction.
func (s *Store) InTx(ctx context.Context, fn func(*Store) error) error {
	if _, ok := s.q.(txQuerier); ok {
		return fn(s)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	inner := &Store{pool: s.pool, q: txQuerier{tx: tx}}
	if err := fn(inner); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Tenant is a tenant row.
type Tenant struct {
	ID            string
	Status        string
	PolicyVersion string
}

// Project is durable migration project context (Phase 1 two-VM Classic or Phase 2 dual-path).
type Project struct {
	ID                 string
	TenantID           string
	Name               string
	Status             string
	ExecutionMode      string
	MigrationPath      string
	CollectionMode     string
	ProjectVersion     int
	SourceVMIDs        []string
	SelectedVMIDs      []string
	TargetRegion       string
	TargetZone         string
	HyperVInventoryRef string
	Concurrency        int
	ApprovedWavePlanID string
	WaveInputs         json.RawMessage
	AccountRef         string
	CreatedBy          string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// VM is one selected migration VM.
type VM struct {
	ID                    string
	TenantID              string
	ProjectID             string
	SourceVMID            string
	TargetVSIID           *string
	LifecycleState        string
	Selected              bool
	MappingReadiness      string
	WaveID                string
	TargetHyperVVMID      string
	RecoveryOutcomeRef    string
	RsyncWorkloadID       string
	RsyncStage            string
	RsyncStatus           string
	RsyncCutoverConfirmed bool
	MonitoringStatus      string
	Readiness             string
	LastDiagnosisRef      string
	ReadinessReportRef    string
}

// MigrationRecord is the durable per-VM logical migration (Rsync or StarWind).
type MigrationRecord struct {
	ID                    string
	TenantID              string
	ProjectID             string
	SourceVMID            string
	TargetVSIID           string
	RsyncWorkloadID       string
	StarWindJobID         string
	MigrationPath         string
	CurrentStage          string
	Status                string
	RsyncCutoverConfirmed bool
	MonitoringStatus      string
	Readiness             string
	RsyncSource           json.RawMessage
	RsyncDestination      json.RawMessage
	RsyncSyncOptions      json.RawMessage
	RsyncRecoveryEnabled  bool
	RsyncWarnings         json.RawMessage
	RsyncFailureReason    string
	RsyncProgressPercent  int
}

// RecoveryOutcome is one immutable per-VM recovery-outcome record.
type RecoveryOutcome struct {
	ID          string
	TenantID    string
	ProjectID   string
	ProjectVMID string
	SourceVMID  string
	ArtifactID  string
	FinalStatus string
	CreatedAt   time.Time
}

// MigrationAttempt is one immutable stage attempt.
type MigrationAttempt struct {
	ID                  string
	TenantID            string
	ProjectID           string
	MigrationRecordID   string
	AttemptNo           int
	Stage               string
	Action              string
	Status              string
	PayloadSHA256       string
	RequestArtifactID   string
	ResultArtifactID    string
	DiagnosisArtifactID string
	ErrorMessage        string
}

// Stage is one of the five workflow stages.
type Stage struct {
	ID                       string
	TenantID                 string
	ProjectID                string
	StageType                string
	State                    string
	StateVersion             int
	CurrentExecutionID       *string
	AcceptedOutputArtifactID *string
}

// Execution is one agent run.
type Execution struct {
	ID                string
	TenantID          string
	ProjectID         string
	StageID           string
	AgentID           string
	WorkflowType      string
	AttemptNo         int
	Trigger           string
	State             string
	InputRefs         []string
	OutputArtifactID  *string
	OutputSHA256      *string
	OutputSchema      *string
	Outcome           *string
	Blockers          json.RawMessage
	Warnings          json.RawMessage
	Summary           *string
	FailureCategory   *string
	ValidationVerdict *string
	Error             json.RawMessage
	FencingToken      int64
	StartedAt         time.Time
	CompletedAt       *time.Time
}

// Artifact is an immutable versioned payload.
type Artifact struct {
	ID                   string
	TenantID             string
	ProjectID            string
	Kind                 string
	Version              int
	ContentType          string
	SHA256               string
	SchemaName           string
	PayloadJSON          json.RawMessage
	PayloadBytes         []byte
	Sensitivity          string
	Origin               string
	ParentArtifactID     *string
	CreatedByExecutionID *string
	CreatedAt            time.Time
}

// WriteArtifact inserts the next immutable artifact version.
type WriteArtifact struct {
	TenantID             string
	ProjectID            string
	Kind                 string
	ContentType          string
	SchemaName           string
	Payload              []byte
	Sensitivity          string
	Origin               string
	ParentArtifactID     *string
	CreatedByExecutionID *string
}

// Handoff pins an accepted artifact for a downstream consumer.
type Handoff struct {
	ID                string
	TenantID          string
	ProjectID         string
	FromStage         string
	ToStage           string
	SourceExecutionID string
	ArtifactID        string
	ArtifactVersion   int
	ArtifactSHA256    string
	ContractSchema    string
	ValidationStatus  string
	StageApprovalID   *string
	Status            string
	Selections        json.RawMessage
	CreatedAt         time.Time
}

// Approval is a Guided stage approval or an ACTION approval of one exact artifact version.
type Approval struct {
	ID             string
	TenantID       string
	ProjectID      string
	ApprovalType   string
	StageType      string
	Action         string
	ResourceScope  json.RawMessage
	PayloadVersion int
	PayloadSHA256  string
	ArtifactID     string
	ApproverUserID string
	Status         string
	CreatedAt      time.Time
}

// Validation is one stage validation report.
type Validation struct {
	ID               string
	TenantID         string
	ProjectID        string
	StageID          string
	ExecutionID      string
	ArtifactID       string
	ArtifactSHA256   string
	ValidatorVersion string
	PolicyVersion    string
	Verdict          string
	Acceptance       string
	Report           json.RawMessage
	CreatedAt        time.Time
}

// AuditEvent is one append-only history row.
type AuditEvent struct {
	ID            string
	TenantID      string
	ProjectID     *string
	Actor         string
	Action        string
	Target        *string
	Decision      *string
	Reason        *string
	ApprovalID    *string
	Checksums     json.RawMessage
	CorrelationID *string
	CreatedAt     time.Time
}

// GetTenant loads one tenant row.
func (s *Store) GetTenant(ctx context.Context, tenantID string) (Tenant, error) {
	var t Tenant
	err := s.q.QueryRow(ctx, `SELECT id, status, policy_version FROM tenants WHERE id = $1`, tenantID).Scan(&t.ID, &t.Status, &t.PolicyVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, ErrNotFound
	}
	return t, err
}

// EnsureTenant creates an ACTIVE tenant when the local identity is first seen.
func (s *Store) EnsureTenant(ctx context.Context, tenantID string) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO tenants (id, status, policy_version)
		VALUES ($1, 'ACTIVE', 'stage-validation-policy.v1')
		ON CONFLICT (id) DO NOTHING`, tenantID)
	return err
}

// InsertProject writes project, VMs, and five stages.
func (s *Store) InsertProject(ctx context.Context, p Project, vms []VM, stages []Stage) error {
	if p.SourceVMIDs == nil {
		p.SourceVMIDs = []string{}
	}
	source, err := json.Marshal(p.SourceVMIDs)
	if err != nil {
		return err
	}
	sel := p.SelectedVMIDs
	if sel == nil {
		sel = p.SourceVMIDs
	}
	selectedJSON, err := json.Marshal(sel)
	if err != nil {
		return err
	}
	path := p.MigrationPath
	if path == "" {
		path = "CLASSIC_TO_VPC"
	}
	coll := p.CollectionMode
	if coll == "" {
		coll = "LIVE"
	}
	targetMap := map[string]string{"region": p.TargetRegion, "zone": p.TargetZone}
	if p.HyperVInventoryRef != "" {
		targetMap["hyperv_inventory_ref"] = p.HyperVInventoryRef
	}
	target, err := json.Marshal(targetMap)
	if err != nil {
		return err
	}
	_, err = s.q.Exec(ctx, `
		INSERT INTO projects (
			id, tenant_id, name, status, execution_mode, project_version,
			source_scope, target_scope, account_ref, created_by,
			migration_path, collection_mode, selected_vm_ids
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		p.ID, p.TenantID, p.Name, p.Status, p.ExecutionMode, p.ProjectVersion,
		source, target, p.AccountRef, p.CreatedBy,
		path, coll, selectedJSON)
	if err != nil {
		return err
	}
	for _, vm := range vms {
		_, err = s.q.Exec(ctx, `
			INSERT INTO project_vms (id, tenant_id, project_id, source_vm_id, lifecycle_state, selected)
			VALUES ($1,$2,$3,$4,$5,$6)`, vm.ID, vm.TenantID, vm.ProjectID, vm.SourceVMID, vm.LifecycleState, true)
		if err != nil {
			return err
		}
	}
	for _, st := range stages {
		_, err = s.q.Exec(ctx, `
			INSERT INTO stages (id, tenant_id, project_id, stage_type, state, state_version)
			VALUES ($1,$2,$3,$4,$5,$6)`, st.ID, st.TenantID, st.ProjectID, st.StageType, st.State, st.StateVersion)
		if err != nil {
			return err
		}
	}
	return nil
}

// GetProject loads one tenant-scoped project.
func (s *Store) GetProject(ctx context.Context, tenantID, projectID string) (Project, error) {
	var p Project
	var source, target, selected, waveInputs []byte
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, name, status, execution_mode, project_version,
		       source_scope, target_scope, account_ref, created_by, created_at, updated_at,
		       COALESCE(migration_path,'CLASSIC_TO_VPC'), COALESCE(collection_mode,'LIVE'),
		       COALESCE(selected_vm_ids,'[]'::jsonb), COALESCE(concurrency,1),
		       COALESCE(approved_wave_plan_id::text,''), COALESCE(wave_inputs,'{}'::jsonb)
		FROM projects WHERE tenant_id = $1 AND id = $2`, tenantID, projectID).Scan(
		&p.ID, &p.TenantID, &p.Name, &p.Status, &p.ExecutionMode, &p.ProjectVersion,
		&source, &target, &p.AccountRef, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt,
		&p.MigrationPath, &p.CollectionMode, &selected, &p.Concurrency,
		&p.ApprovedWavePlanID, &waveInputs)
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, err
	}
	if err := json.Unmarshal(source, &p.SourceVMIDs); err != nil {
		var scope struct {
			SourceVMIDs []string `json:"source_vm_ids"`
		}
		if objErr := json.Unmarshal(source, &scope); objErr != nil {
			return Project{}, err
		}
		p.SourceVMIDs = scope.SourceVMIDs
	}
	if len(selected) > 0 {
		_ = json.Unmarshal(selected, &p.SelectedVMIDs)
	}
	if len(waveInputs) > 0 {
		p.WaveInputs = append(json.RawMessage(nil), waveInputs...)
	}
	if p.Concurrency < 1 {
		p.Concurrency = 1
	}
	var scope struct {
		Region             string `json:"region"`
		Zone               string `json:"zone"`
		HyperVInventoryRef string `json:"hyperv_inventory_ref"`
	}
	if err := json.Unmarshal(target, &scope); err != nil {
		return Project{}, err
	}
	p.TargetRegion, p.TargetZone, p.HyperVInventoryRef = scope.Region, scope.Zone, scope.HyperVInventoryRef
	return p, nil
}

// UpdateProjectStatus sets project status and bumps project_version.
func (s *Store) UpdateProjectStatus(ctx context.Context, tenantID, projectID, status string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE projects SET status = $3, project_version = project_version + 1, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`, tenantID, projectID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListVMs returns the project's migration VMs.
func (s *Store) ListVMs(ctx context.Context, tenantID, projectID string) ([]VM, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, source_vm_id, target_vsi_id, lifecycle_state,
		       COALESCE(selected,true), COALESCE(mapping_readiness,''), COALESCE(wave_id::text,''),
		       COALESCE(target_hyperv_vm_id,''), COALESCE(recovery_outcome_ref,''),
		       COALESCE(rsync_workload_id,''), COALESCE(rsync_stage,''), COALESCE(rsync_status,''),
		       COALESCE(rsync_cutover_confirmed,false), COALESCE(monitoring_status,'UNKNOWN'),
		       COALESCE(readiness,'NOT_STARTED'), COALESCE(last_diagnosis_ref,''), COALESCE(readiness_report_ref,'')
		FROM project_vms WHERE tenant_id = $1 AND project_id = $2
		ORDER BY source_vm_id`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VM
	for rows.Next() {
		var vm VM
		if err := rows.Scan(
			&vm.ID, &vm.TenantID, &vm.ProjectID, &vm.SourceVMID, &vm.TargetVSIID, &vm.LifecycleState,
			&vm.Selected, &vm.MappingReadiness, &vm.WaveID, &vm.TargetHyperVVMID, &vm.RecoveryOutcomeRef,
			&vm.RsyncWorkloadID, &vm.RsyncStage, &vm.RsyncStatus, &vm.RsyncCutoverConfirmed,
			&vm.MonitoringStatus, &vm.Readiness, &vm.LastDiagnosisRef, &vm.ReadinessReportRef,
		); err != nil {
			return nil, err
		}
		out = append(out, vm)
	}
	return out, rows.Err()
}

// ListStages returns the five stages in insertion order by stage type list later.
func (s *Store) ListStages(ctx context.Context, tenantID, projectID string) ([]Stage, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, stage_type, state, state_version,
		       current_execution_id, accepted_output_artifact_id
		FROM stages WHERE tenant_id = $1 AND project_id = $2`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stage
	for rows.Next() {
		var st Stage
		if err := rows.Scan(&st.ID, &st.TenantID, &st.ProjectID, &st.StageType, &st.State, &st.StateVersion, &st.CurrentExecutionID, &st.AcceptedOutputArtifactID); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// GetStage loads one stage by type.
func (s *Store) GetStage(ctx context.Context, tenantID, projectID, stageType string) (Stage, error) {
	var st Stage
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, stage_type, state, state_version,
		       current_execution_id, accepted_output_artifact_id
		FROM stages WHERE tenant_id = $1 AND project_id = $2 AND stage_type = $3`,
		tenantID, projectID, stageType).Scan(
		&st.ID, &st.TenantID, &st.ProjectID, &st.StageType, &st.State, &st.StateVersion,
		&st.CurrentExecutionID, &st.AcceptedOutputArtifactID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Stage{}, ErrNotFound
	}
	return st, err
}

// UpdateStage writes state and pointers with optimistic state_version.
func (s *Store) UpdateStage(ctx context.Context, st Stage) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE stages
		SET state = $4, state_version = state_version + 1,
		    current_execution_id = $5, accepted_output_artifact_id = $6
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3 AND state_version = $7`,
		st.TenantID, st.ProjectID, st.ID, st.State, st.CurrentExecutionID, st.AcceptedOutputArtifactID, st.StateVersion)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("stage_version_mismatch")
	}
	return nil
}

// InsertExecution records a RUNNING execution.
func (s *Store) InsertExecution(ctx context.Context, e Execution) error {
	refs, err := json.Marshal(e.InputRefs)
	if err != nil {
		return err
	}
	_, err = s.q.Exec(ctx, `
		INSERT INTO agent_executions (
			id, tenant_id, project_id, stage_id, agent_id, workflow_type, attempt_no,
			trigger, state, input_refs, fencing_token, started_at, blockers, warnings
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'[]'::jsonb,'[]'::jsonb)`,
		e.ID, e.TenantID, e.ProjectID, e.StageID, e.AgentID, e.WorkflowType, e.AttemptNo,
		e.Trigger, e.State, refs, e.FencingToken, e.StartedAt)
	return err
}

// UpdateExecution stores the result envelope fields.
func (s *Store) UpdateExecution(ctx context.Context, e Execution) error {
	_, err := s.q.Exec(ctx, `
		UPDATE agent_executions SET
			state = $3, output_artifact_id = $4, output_sha256 = $5, output_schema = $6,
			outcome = $7, blockers = $8, warnings = $9, summary = $10,
			failure_category = $11, validation_verdict = $12, error = $13, completed_at = $14
		WHERE tenant_id = $1 AND id = $2`,
		e.TenantID, e.ID, e.State, e.OutputArtifactID, e.OutputSHA256, e.OutputSchema,
		e.Outcome, jsonOrEmpty(e.Blockers), jsonOrEmpty(e.Warnings), e.Summary,
		e.FailureCategory, e.ValidationVerdict, nullableJSON(e.Error), e.CompletedAt)
	return err
}

// GetExecution loads one execution.
func (s *Store) GetExecution(ctx context.Context, tenantID, executionID string) (Execution, error) {
	var e Execution
	var refs []byte
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, stage_id, agent_id, workflow_type, attempt_no,
		       trigger, state, input_refs, output_artifact_id, output_sha256, output_schema,
		       outcome, blockers, warnings, summary, failure_category, validation_verdict,
		       error, fencing_token, started_at, completed_at
		FROM agent_executions WHERE tenant_id = $1 AND id = $2`, tenantID, executionID).Scan(
		&e.ID, &e.TenantID, &e.ProjectID, &e.StageID, &e.AgentID, &e.WorkflowType, &e.AttemptNo,
		&e.Trigger, &e.State, &refs, &e.OutputArtifactID, &e.OutputSHA256, &e.OutputSchema,
		&e.Outcome, &e.Blockers, &e.Warnings, &e.Summary, &e.FailureCategory, &e.ValidationVerdict,
		&e.Error, &e.FencingToken, &e.StartedAt, &e.CompletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Execution{}, ErrNotFound
	}
	if err != nil {
		return Execution{}, err
	}
	if err := json.Unmarshal(refs, &e.InputRefs); err != nil {
		return Execution{}, err
	}
	return e, nil
}

// ListExecutions lists executions for a stage, oldest first.
func (s *Store) ListExecutions(ctx context.Context, tenantID, stageID string) ([]Execution, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id FROM agent_executions
		WHERE tenant_id = $1 AND stage_id = $2
		ORDER BY attempt_no`, tenantID, stageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Execution, 0, len(ids))
	for _, id := range ids {
		e, err := s.GetExecution(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// NextAttempt returns the next attempt number for a stage.
func (s *Store) NextAttempt(ctx context.Context, stageID string) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `SELECT COALESCE(MAX(attempt_no), 0) + 1 FROM agent_executions WHERE stage_id = $1`, stageID).Scan(&n)
	return n, err
}

// InsertArtifact stores the next version of an immutable artifact.
func (s *Store) InsertArtifact(ctx context.Context, req WriteArtifact) (Artifact, error) {
	if len(req.Payload) == 0 {
		return Artifact{}, errors.New("artifact payload is required")
	}
	sum := sha256.Sum256(req.Payload)
	digest := hex.EncodeToString(sum[:])
	var version int
	err := s.q.QueryRow(ctx, `
		SELECT COALESCE(MAX(version), 0) + 1 FROM artifacts
		WHERE project_id = $1 AND kind = $2`, req.ProjectID, req.Kind).Scan(&version)
	if err != nil {
		return Artifact{}, err
	}
	id := uuid.NewString()
	contentType := req.ContentType
	if contentType == "" {
		contentType = "application/json"
	}
	sensitivity := req.Sensitivity
	if sensitivity == "" {
		sensitivity = "normal"
	}
	origin := req.Origin
	if origin == "" {
		origin = "AGENT"
	}
	// Binary artifacts (e.g. PDF) store bytes only; JSONB rejects non-JSON.
	var payloadJSON any
	if strings.HasPrefix(contentType, "application/json") || contentType == "application/json" {
		payloadJSON = req.Payload
	}
	_, err = s.q.Exec(ctx, `
		INSERT INTO artifacts (
			id, tenant_id, project_id, kind, version, content_type, sha256, schema_name,
			payload_json, payload_bytes, sensitivity, origin, parent_artifact_id, created_by_execution_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		id, req.TenantID, req.ProjectID, req.Kind, version, contentType, digest, req.SchemaName,
		payloadJSON, req.Payload, sensitivity, origin, req.ParentArtifactID, req.CreatedByExecutionID)
	if err != nil {
		return Artifact{}, err
	}
	return s.GetArtifact(ctx, req.TenantID, req.ProjectID, id)
}

// GetArtifact loads one artifact belonging to the tenant project.
func (s *Store) GetArtifact(ctx context.Context, tenantID, projectID, artifactID string) (Artifact, error) {
	var a Artifact
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, kind, version, content_type, sha256, schema_name,
		       payload_json, payload_bytes, sensitivity, origin, parent_artifact_id,
		       created_by_execution_id, created_at
		FROM artifacts WHERE tenant_id = $1 AND project_id = $2 AND id = $3`,
		tenantID, projectID, artifactID).Scan(
		&a.ID, &a.TenantID, &a.ProjectID, &a.Kind, &a.Version, &a.ContentType, &a.SHA256, &a.SchemaName,
		&a.PayloadJSON, &a.PayloadBytes, &a.Sensitivity, &a.Origin, &a.ParentArtifactID,
		&a.CreatedByExecutionID, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Artifact{}, ErrNotFound
	}
	return a, err
}

// ListArtifacts lists artifact metadata for a project.
func (s *Store) ListArtifacts(ctx context.Context, tenantID, projectID string) ([]Artifact, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id FROM artifacts WHERE tenant_id = $1 AND project_id = $2
		ORDER BY kind, version`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Artifact, 0, len(ids))
	for _, id := range ids {
		a, err := s.GetArtifact(ctx, tenantID, projectID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// InsertHandoff writes one ACTIVE handoff.
func (s *Store) InsertHandoff(ctx context.Context, h Handoff) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO handoffs (
			id, tenant_id, project_id, from_stage, to_stage, source_execution_id,
			artifact_id, artifact_version, artifact_sha256, contract_schema,
			validation_status, stage_approval_id, status, selections
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		h.ID, h.TenantID, h.ProjectID, h.FromStage, h.ToStage, h.SourceExecutionID,
		h.ArtifactID, h.ArtifactVersion, h.ArtifactSHA256, h.ContractSchema,
		h.ValidationStatus, h.StageApprovalID, h.Status, nullableJSON(h.Selections))
	return err
}

// ListHandoffs returns handoff history oldest first.
func (s *Store) ListHandoffs(ctx context.Context, tenantID, projectID string) ([]Handoff, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, from_stage, to_stage, source_execution_id,
		       artifact_id, artifact_version, artifact_sha256, contract_schema,
		       validation_status, stage_approval_id, status, selections, created_at
		FROM handoffs WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at, id`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Handoff
	for rows.Next() {
		var h Handoff
		if err := rows.Scan(&h.ID, &h.TenantID, &h.ProjectID, &h.FromStage, &h.ToStage, &h.SourceExecutionID,
			&h.ArtifactID, &h.ArtifactVersion, &h.ArtifactSHA256, &h.ContractSchema,
			&h.ValidationStatus, &h.StageApprovalID, &h.Status, &h.Selections, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ActiveHandoffsTo returns ACTIVE inbound handoffs for a consumer stage.
func (s *Store) ActiveHandoffsTo(ctx context.Context, tenantID, projectID, toStage string) ([]Handoff, error) {
	all, err := s.ListHandoffs(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	var out []Handoff
	for _, h := range all {
		if h.ToStage == toStage && h.Status == "ACTIVE" {
			out = append(out, h)
		}
	}
	return out, nil
}

// InsertApproval records a Guided stage approval or ACTION approval.
func (s *Store) InsertApproval(ctx context.Context, a Approval) error {
	scope := a.ResourceScope
	if len(scope) == 0 {
		scope = json.RawMessage("null")
	}
	action := a.Action
	var actionArg any
	if action != "" {
		actionArg = action
	}
	stage := a.StageType
	var stageArg any
	if stage != "" {
		stageArg = stage
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO approvals (
			id, tenant_id, project_id, approval_type, stage_type, action, resource_scope,
			payload_version, payload_sha256, artifact_id, approver_user_id, status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		a.ID, a.TenantID, a.ProjectID, a.ApprovalType, stageArg, actionArg, scope,
		a.PayloadVersion, a.PayloadSHA256, a.ArtifactID, a.ApproverUserID, a.Status)
	return err
}

// ListApprovals returns approvals oldest first.
func (s *Store) ListApprovals(ctx context.Context, tenantID, projectID string) ([]Approval, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, approval_type, COALESCE(stage_type, ''), COALESCE(action, ''),
		       resource_scope, payload_version, payload_sha256, artifact_id, approver_user_id, status, created_at
		FROM approvals WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at, id`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Approval
	for rows.Next() {
		var a Approval
		if err := rows.Scan(&a.ID, &a.TenantID, &a.ProjectID, &a.ApprovalType, &a.StageType, &a.Action,
			&a.ResourceScope, &a.PayloadVersion, &a.PayloadSHA256, &a.ArtifactID, &a.ApproverUserID, &a.Status, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// FindGrantedActionApproval finds a GRANTED ACTION approval for the exact artifact pin.
func (s *Store) FindGrantedActionApproval(ctx context.Context, tenantID, projectID, action, artifactID, sha256 string) (Approval, error) {
	var a Approval
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, approval_type, COALESCE(stage_type, ''), COALESCE(action, ''),
		       resource_scope, payload_version, payload_sha256, artifact_id, approver_user_id, status, created_at
		FROM approvals
		WHERE tenant_id = $1 AND project_id = $2 AND approval_type = 'ACTION' AND action = $3
		  AND artifact_id = $4 AND lower(payload_sha256) = lower($5) AND status = 'GRANTED'
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, tenantID, projectID, action, artifactID, sha256).Scan(
		&a.ID, &a.TenantID, &a.ProjectID, &a.ApprovalType, &a.StageType, &a.Action,
		&a.ResourceScope, &a.PayloadVersion, &a.PayloadSHA256, &a.ArtifactID, &a.ApproverUserID, &a.Status, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Approval{}, ErrNotFound
	}
	return a, err
}

// UpdateApprovalStatus sets approval status (e.g. CONSUMED).
func (s *Store) UpdateApprovalStatus(ctx context.Context, tenantID, approvalID, status string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE approvals SET status = $3
		WHERE tenant_id = $1 AND id = $2 AND status = 'GRANTED'`, tenantID, approvalID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateVMTarget sets target_vsi_id and lifecycle for one project VM.
func (s *Store) UpdateVMTarget(ctx context.Context, tenantID, projectID, sourceVMID, targetVSIID, lifecycle string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE project_vms
		SET target_vsi_id = $4, lifecycle_state = $5
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3`,
		tenantID, projectID, sourceVMID, targetVSIID, lifecycle)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateVMRsync updates denormalized Rsync fields on project_vms.
func (s *Store) UpdateVMRsync(ctx context.Context, tenantID, projectID, sourceVMID string, workloadID, stage, status, lifecycle, monitoring string, cutover bool) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE project_vms
		SET rsync_workload_id = $4, rsync_stage = $5, rsync_status = $6,
		    lifecycle_state = CASE WHEN $7 = '' THEN lifecycle_state ELSE $7 END,
		    monitoring_status = $8, rsync_cutover_confirmed = $9
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3`,
		tenantID, projectID, sourceVMID, workloadID, stage, status, lifecycle, monitoring, cutover)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateVMReadiness sets readiness + optional report/diagnosis refs.
func (s *Store) UpdateVMReadiness(ctx context.Context, tenantID, projectID, sourceVMID, readiness, reportRef, diagnosisRef string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE project_vms
		SET readiness = $4,
		    readiness_report_ref = CASE WHEN $5 = '' THEN readiness_report_ref ELSE $5 END,
		    last_diagnosis_ref = CASE WHEN $6 = '' THEN last_diagnosis_ref ELSE $6 END
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3`,
		tenantID, projectID, sourceVMID, readiness, reportRef, diagnosisRef)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertMigrationRecord creates or updates the logical per-VM migration row.
func (s *Store) UpsertMigrationRecord(ctx context.Context, rec MigrationRecord) error {
	if rec.ID == "" {
		rec.ID = uuid.NewString()
	}
	if rec.MigrationPath == "" {
		rec.MigrationPath = "CLASSIC_TO_VPC"
	}
	src := rec.RsyncSource
	if len(src) == 0 {
		src = json.RawMessage(`{}`)
	}
	dst := rec.RsyncDestination
	if len(dst) == 0 {
		dst = json.RawMessage(`{}`)
	}
	opts := rec.RsyncSyncOptions
	if len(opts) == 0 {
		opts = json.RawMessage(`{}`)
	}
	warns := rec.RsyncWarnings
	if len(warns) == 0 {
		warns = json.RawMessage(`[]`)
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO migration_records (
			id, tenant_id, project_id, source_vm_id, target_vsi_id, rsync_workload_id,
			starwind_job_id, migration_path,
			current_stage, status, rsync_cutover_confirmed, monitoring_status, readiness,
			rsync_source, rsync_destination, rsync_sync_options, rsync_recovery_enabled,
			rsync_warnings, rsync_failure_reason, rsync_progress_percent
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
		ON CONFLICT (project_id, source_vm_id) DO UPDATE SET
			target_vsi_id = EXCLUDED.target_vsi_id,
			rsync_workload_id = EXCLUDED.rsync_workload_id,
			starwind_job_id = EXCLUDED.starwind_job_id,
			migration_path = EXCLUDED.migration_path,
			current_stage = EXCLUDED.current_stage,
			status = EXCLUDED.status,
			rsync_cutover_confirmed = EXCLUDED.rsync_cutover_confirmed,
			monitoring_status = EXCLUDED.monitoring_status,
			readiness = EXCLUDED.readiness,
			rsync_source = CASE WHEN EXCLUDED.rsync_source = '{}'::jsonb THEN migration_records.rsync_source ELSE EXCLUDED.rsync_source END,
			rsync_destination = CASE WHEN EXCLUDED.rsync_destination = '{}'::jsonb THEN migration_records.rsync_destination ELSE EXCLUDED.rsync_destination END,
			rsync_sync_options = CASE WHEN EXCLUDED.rsync_sync_options = '{}'::jsonb THEN migration_records.rsync_sync_options ELSE EXCLUDED.rsync_sync_options END,
			rsync_recovery_enabled = EXCLUDED.rsync_recovery_enabled,
			rsync_warnings = CASE WHEN EXCLUDED.rsync_warnings = '[]'::jsonb THEN migration_records.rsync_warnings ELSE EXCLUDED.rsync_warnings END,
			rsync_failure_reason = EXCLUDED.rsync_failure_reason,
			rsync_progress_percent = EXCLUDED.rsync_progress_percent,
			updated_at = now()`,
		rec.ID, rec.TenantID, rec.ProjectID, rec.SourceVMID, rec.TargetVSIID, rec.RsyncWorkloadID,
		rec.StarWindJobID, rec.MigrationPath,
		rec.CurrentStage, rec.Status, rec.RsyncCutoverConfirmed, rec.MonitoringStatus, rec.Readiness,
		[]byte(src), []byte(dst), []byte(opts), rec.RsyncRecoveryEnabled,
		[]byte(warns), rec.RsyncFailureReason, rec.RsyncProgressPercent)
	return err
}

// GetMigrationRecord loads one logical migration by source VM.
func (s *Store) GetMigrationRecord(ctx context.Context, tenantID, projectID, sourceVMID string) (MigrationRecord, error) {
	var rec MigrationRecord
	var src, dst, opts, warns []byte
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, source_vm_id, target_vsi_id, rsync_workload_id,
		       COALESCE(starwind_job_id,''), COALESCE(migration_path,'CLASSIC_TO_VPC'),
		       current_stage, status, rsync_cutover_confirmed, monitoring_status, readiness,
		       COALESCE(rsync_source,'{}'::jsonb), COALESCE(rsync_destination,'{}'::jsonb),
		       COALESCE(rsync_sync_options,'{}'::jsonb), COALESCE(rsync_recovery_enabled, true),
		       COALESCE(rsync_warnings,'[]'::jsonb), COALESCE(rsync_failure_reason,''),
		       COALESCE(rsync_progress_percent, 0)
		FROM migration_records
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3`,
		tenantID, projectID, sourceVMID).Scan(
		&rec.ID, &rec.TenantID, &rec.ProjectID, &rec.SourceVMID, &rec.TargetVSIID, &rec.RsyncWorkloadID,
		&rec.StarWindJobID, &rec.MigrationPath,
		&rec.CurrentStage, &rec.Status, &rec.RsyncCutoverConfirmed, &rec.MonitoringStatus, &rec.Readiness,
		&src, &dst, &opts, &rec.RsyncRecoveryEnabled, &warns, &rec.RsyncFailureReason, &rec.RsyncProgressPercent,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return MigrationRecord{}, ErrNotFound
	}
	rec.RsyncSource = src
	rec.RsyncDestination = dst
	rec.RsyncSyncOptions = opts
	rec.RsyncWarnings = warns
	return rec, err
}

// SelectProjectVMs persists the operator-selected in-scope VM set for a project.
func (s *Store) SelectProjectVMs(ctx context.Context, tenantID, projectID string, sourceVMIDs []string) ([]VM, error) {
	raw, err := json.Marshal(sourceVMIDs)
	if err != nil {
		return nil, err
	}
	tag, err := s.q.Exec(ctx, `
		UPDATE projects
		SET source_scope = $3, selected_vm_ids = $3, project_version = project_version + 1, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`, tenantID, projectID, raw)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	for _, id := range sourceVMIDs {
		_, err := s.q.Exec(ctx, `
			INSERT INTO project_vms (id, tenant_id, project_id, source_vm_id, lifecycle_state, selected)
			VALUES ($1,$2,$3,$4,'SELECTED',true)
			ON CONFLICT (project_id, source_vm_id) DO UPDATE SET selected = true`,
			uuid.NewString(), tenantID, projectID, id)
		if err != nil {
			return nil, err
		}
	}
	return s.ListVMs(ctx, tenantID, projectID)
}

// UpdateVMHyperV updates Hyper-V migration fields on project_vms.
func (s *Store) UpdateVMHyperV(ctx context.Context, tenantID, projectID, sourceVMID, targetHyperVVMID, lifecycle, monitoring string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE project_vms
		SET target_hyperv_vm_id = CASE WHEN $4 = '' THEN target_hyperv_vm_id ELSE $4 END,
		    lifecycle_state = CASE WHEN $5 = '' THEN lifecycle_state ELSE $5 END,
		    monitoring_status = CASE WHEN $6 = '' THEN monitoring_status ELSE $6 END
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3`,
		tenantID, projectID, sourceVMID, targetHyperVVMID, lifecycle, monitoring)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateVMRecoveryOutcome sets recovery_outcome_ref on project_vms.
func (s *Store) UpdateVMRecoveryOutcome(ctx context.Context, tenantID, projectID, sourceVMID, artifactID string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE project_vms
		SET recovery_outcome_ref = $4
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3`,
		tenantID, projectID, sourceVMID, artifactID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// InsertRecoveryOutcome records one immutable per-VM recovery outcome row.
func (s *Store) InsertRecoveryOutcome(ctx context.Context, r RecoveryOutcome) (RecoveryOutcome, error) {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	err := s.q.QueryRow(ctx, `
		INSERT INTO recovery_outcomes (id, tenant_id, project_id, project_vm_id, source_vm_id, artifact_id, final_status)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING created_at`,
		r.ID, r.TenantID, r.ProjectID, r.ProjectVMID, r.SourceVMID, r.ArtifactID, r.FinalStatus).Scan(&r.CreatedAt)
	return r, err
}

// LatestRecoveryOutcome returns the most recent recovery outcome for a VM.
func (s *Store) LatestRecoveryOutcome(ctx context.Context, tenantID, projectID, sourceVMID string) (RecoveryOutcome, error) {
	var r RecoveryOutcome
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, project_vm_id, source_vm_id, artifact_id, final_status, created_at
		FROM recovery_outcomes
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3
		ORDER BY created_at DESC LIMIT 1`,
		tenantID, projectID, sourceVMID).Scan(
		&r.ID, &r.TenantID, &r.ProjectID, &r.ProjectVMID, &r.SourceVMID, &r.ArtifactID, &r.FinalStatus, &r.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecoveryOutcome{}, ErrNotFound
	}
	return r, err
}

// ListMigrationAttempts returns attempts for one migration record in order.
func (s *Store) ListMigrationAttempts(ctx context.Context, tenantID, projectID, recordID string) ([]MigrationAttempt, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, migration_record_id, attempt_no, stage, action, status,
		       payload_sha256, COALESCE(request_artifact_id::text,''), COALESCE(result_artifact_id::text,''),
		       COALESCE(diagnosis_artifact_id::text,''), error_message
		FROM migration_attempts
		WHERE tenant_id = $1 AND project_id = $2 AND migration_record_id = $3
		ORDER BY created_at ASC`, tenantID, projectID, recordID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MigrationAttempt
	for rows.Next() {
		var a MigrationAttempt
		if err := rows.Scan(
			&a.ID, &a.TenantID, &a.ProjectID, &a.MigrationRecordID, &a.AttemptNo, &a.Stage, &a.Action, &a.Status,
			&a.PayloadSHA256, &a.RequestArtifactID, &a.ResultArtifactID, &a.DiagnosisArtifactID, &a.ErrorMessage,
		); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// NextMigrationAttemptNo returns the next attempt number for a record+stage.
func (s *Store) NextMigrationAttemptNo(ctx context.Context, recordID, stage string) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `
		SELECT COALESCE(MAX(attempt_no), 0) + 1
		FROM migration_attempts WHERE migration_record_id = $1 AND stage = $2`, recordID, stage).Scan(&n)
	return n, err
}

// InsertMigrationAttempt stores one immutable attempt.
func (s *Store) InsertMigrationAttempt(ctx context.Context, a MigrationAttempt) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO migration_attempts (
			id, tenant_id, project_id, migration_record_id, attempt_no, stage, action, status,
			payload_sha256, request_artifact_id, result_artifact_id, diagnosis_artifact_id, error_message
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,'')::uuid,NULLIF($11,'')::uuid,NULLIF($12,'')::uuid,$13)`,
		a.ID, a.TenantID, a.ProjectID, a.MigrationRecordID, a.AttemptNo, a.Stage, a.Action, a.Status,
		a.PayloadSHA256, a.RequestArtifactID, a.ResultArtifactID, a.DiagnosisArtifactID, a.ErrorMessage)
	return err
}

// InsertMigrationObservation stores a poll observation.
func (s *Store) InsertMigrationObservation(ctx context.Context, tenantID, projectID, recordID, status, monitoring, stage string, raw json.RawMessage, conflict bool) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO migration_observations (
			id, tenant_id, project_id, migration_record_id, normalized_status, monitoring_status, stage, raw_json, conflict
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), tenantID, projectID, recordID, status, monitoring, stage, raw, conflict)
	return err
}

// InsertValidation stores one validation report.
func (s *Store) InsertValidation(ctx context.Context, v Validation) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO stage_validations (
			id, tenant_id, project_id, stage_id, execution_id, artifact_id, artifact_sha256,
			validator_version, policy_version, verdict, acceptance, report
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		v.ID, v.TenantID, v.ProjectID, v.StageID, v.ExecutionID, v.ArtifactID, v.ArtifactSHA256,
		v.ValidatorVersion, v.PolicyVersion, v.Verdict, v.Acceptance, v.Report)
	return err
}

// LatestValidation returns the newest validation for an execution.
func (s *Store) LatestValidation(ctx context.Context, tenantID, executionID string) (Validation, error) {
	var v Validation
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, stage_id, execution_id, artifact_id, artifact_sha256,
		       validator_version, policy_version, verdict, acceptance, report, created_at
		FROM stage_validations WHERE tenant_id = $1 AND execution_id = $2
		ORDER BY created_at DESC LIMIT 1`, tenantID, executionID).Scan(
		&v.ID, &v.TenantID, &v.ProjectID, &v.StageID, &v.ExecutionID, &v.ArtifactID, &v.ArtifactSHA256,
		&v.ValidatorVersion, &v.PolicyVersion, &v.Verdict, &v.Acceptance, &v.Report, &v.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Validation{}, ErrNotFound
	}
	return v, err
}

// InsertAudit appends one history event.
func (s *Store) InsertAudit(ctx context.Context, e AuditEvent) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO audit_events (
			id, tenant_id, project_id, actor, action, target, decision, reason,
			approval_id, checksums, correlation_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		e.ID, e.TenantID, e.ProjectID, e.Actor, e.Action, e.Target, e.Decision, e.Reason,
		e.ApprovalID, nullableJSON(e.Checksums), e.CorrelationID)
	return err
}

// ListAudit returns audit events oldest first.
func (s *Store) ListAudit(ctx context.Context, tenantID, projectID string) ([]AuditEvent, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, actor, action, target, decision, reason,
		       approval_id, checksums, correlation_id, created_at
		FROM audit_events WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at, id`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEvent
	for rows.Next() {
		var e AuditEvent
		if err := rows.Scan(&e.ID, &e.TenantID, &e.ProjectID, &e.Actor, &e.Action, &e.Target, &e.Decision, &e.Reason,
			&e.ApprovalID, &e.Checksums, &e.CorrelationID, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Escalation is one engineering referral.
type Escalation struct {
	ID                      string
	TenantID                string
	ProjectID               string
	SourceStage             string
	AffectedResourceIDs     json.RawMessage
	Category                string
	Description             string
	Reason                  string
	EvidenceRefs            json.RawMessage
	ProposedResolution      *string
	AssignedEngineeringRole string
	Status                  string
	EngineerDecision        *string
	ResolutionArtifactRef   *string
}

// InsertEscalation writes one OPEN engineering escalation.
func (s *Store) InsertEscalation(ctx context.Context, e Escalation) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO engineering_escalations (
			id, tenant_id, project_id, source_stage, affected_resource_ids, category,
			description, reason, evidence_refs, proposed_resolution, assigned_engineering_role,
			status, engineer_decision, resolution_artifact_ref
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		e.ID, e.TenantID, e.ProjectID, e.SourceStage, jsonOrEmpty(e.AffectedResourceIDs), e.Category,
		e.Description, e.Reason, jsonOrEmpty(e.EvidenceRefs), e.ProposedResolution, e.AssignedEngineeringRole,
		e.Status, e.EngineerDecision, e.ResolutionArtifactRef)
	return err
}

// ListEscalations returns escalations oldest first for a tenant project.
func (s *Store) ListEscalations(ctx context.Context, tenantID, projectID string) ([]Escalation, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id FROM engineering_escalations
		WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at, id`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Escalation, 0, len(ids))
	for _, id := range ids {
		row, err := s.GetEscalation(ctx, tenantID, projectID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// GetEscalation loads one tenant-scoped escalation.
func (s *Store) GetEscalation(ctx context.Context, tenantID, projectID, escalationID string) (Escalation, error) {
	var e Escalation
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, source_stage, affected_resource_ids, category,
		       description, reason, evidence_refs, proposed_resolution, assigned_engineering_role,
		       status, engineer_decision, resolution_artifact_ref
		FROM engineering_escalations
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`,
		tenantID, projectID, escalationID).Scan(
		&e.ID, &e.TenantID, &e.ProjectID, &e.SourceStage, &e.AffectedResourceIDs, &e.Category,
		&e.Description, &e.Reason, &e.EvidenceRefs, &e.ProposedResolution, &e.AssignedEngineeringRole,
		&e.Status, &e.EngineerDecision, &e.ResolutionArtifactRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return Escalation{}, ErrNotFound
	}
	return e, err
}

// UpdateEscalation writes engineer decision fields.
func (s *Store) UpdateEscalation(ctx context.Context, e Escalation) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE engineering_escalations
		SET status = $4, engineer_decision = $5, proposed_resolution = $6, updated_at = now()
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`,
		e.TenantID, e.ProjectID, e.ID, e.Status, e.EngineerDecision, e.ProposedResolution)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ExecSQL is a test helper for statements that must fail, such as artifact mutation.
func (s *Store) ExecSQL(ctx context.Context, sql string, args ...any) error {
	_, err := s.q.Exec(ctx, sql, args...)
	return err
}

func jsonOrEmpty(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte("[]")
	}
	return raw
}

func nullableJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

// ListMigrationRecords returns per-VM Rsync logical records for a project.
func (s *Store) ListMigrationRecords(ctx context.Context, tenantID, projectID string) ([]MigrationRecord, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, source_vm_id, target_vsi_id, rsync_workload_id,
		       current_stage, status, rsync_cutover_confirmed, monitoring_status, readiness,
		       COALESCE(rsync_source,'{}'::jsonb), COALESCE(rsync_destination,'{}'::jsonb),
		       COALESCE(rsync_sync_options,'{}'::jsonb), COALESCE(rsync_recovery_enabled, true),
		       COALESCE(rsync_warnings,'[]'::jsonb), COALESCE(rsync_failure_reason,''),
		       COALESCE(rsync_progress_percent, 0)
		FROM migration_records WHERE tenant_id = $1 AND project_id = $2
		ORDER BY source_vm_id`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MigrationRecord
	for rows.Next() {
		var rec MigrationRecord
		var src, dst, opts, warns []byte
		if err := rows.Scan(
			&rec.ID, &rec.TenantID, &rec.ProjectID, &rec.SourceVMID, &rec.TargetVSIID, &rec.RsyncWorkloadID,
			&rec.CurrentStage, &rec.Status, &rec.RsyncCutoverConfirmed, &rec.MonitoringStatus, &rec.Readiness,
			&src, &dst, &opts, &rec.RsyncRecoveryEnabled, &warns, &rec.RsyncFailureReason, &rec.RsyncProgressPercent,
		); err != nil {
			return nil, err
		}
		rec.RsyncSource = src
		rec.RsyncDestination = dst
		rec.RsyncSyncOptions = opts
		rec.RsyncWarnings = warns
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListOpenRsyncMigrationRecords returns all in-flight Rsync migration records
// across projects for background reconciliation.
func (s *Store) ListOpenRsyncMigrationRecords(ctx context.Context) ([]MigrationRecord, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, source_vm_id, target_vsi_id, rsync_workload_id,
		       current_stage, status, rsync_cutover_confirmed, monitoring_status, readiness
		FROM migration_records
		WHERE rsync_workload_id <> ''
		  AND UPPER(status) IN ('PENDING', 'RUNNING', 'ACCEPTED', 'IN_PROGRESS', 'PAUSED', 'UNKNOWN')
		ORDER BY updated_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MigrationRecord
	for rows.Next() {
		var rec MigrationRecord
		if err := rows.Scan(
			&rec.ID, &rec.TenantID, &rec.ProjectID, &rec.SourceVMID, &rec.TargetVSIID, &rec.RsyncWorkloadID,
			&rec.CurrentStage, &rec.Status, &rec.RsyncCutoverConfirmed, &rec.MonitoringStatus, &rec.Readiness,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListMigrationObservations returns recent observations for a migration record.
func (s *Store) ListMigrationObservations(ctx context.Context, tenantID, recordID string, limit int) ([]MigrationObservation, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, migration_record_id, normalized_status, monitoring_status,
		       stage, raw_json, conflict, created_at
		FROM migration_observations
		WHERE tenant_id = $1 AND migration_record_id = $2
		ORDER BY created_at DESC LIMIT $3`, tenantID, recordID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MigrationObservation
	for rows.Next() {
		var o MigrationObservation
		if err := rows.Scan(
			&o.ID, &o.TenantID, &o.ProjectID, &o.MigrationRecordID, &o.NormalizedStatus, &o.MonitoringStatus,
			&o.Stage, &o.RawJSON, &o.Conflict, &o.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// MigrationObservation is one Echo poll observation.
type MigrationObservation struct {
	ID                 string
	TenantID           string
	ProjectID          string
	MigrationRecordID  string
	NormalizedStatus   string
	MonitoringStatus   string
	Stage              string
	RawJSON            json.RawMessage
	Conflict           bool
	CreatedAt          time.Time
}

// ListValidationsForStage returns validations for a stage newest first.
func (s *Store) ListValidationsForStage(ctx context.Context, tenantID, stageID string) ([]Validation, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, stage_id, execution_id, artifact_id, artifact_sha256,
		       validator_version, policy_version, verdict, acceptance, report, created_at
		FROM stage_validations WHERE tenant_id = $1 AND stage_id = $2
		ORDER BY created_at DESC`, tenantID, stageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Validation
	for rows.Next() {
		var v Validation
		if err := rows.Scan(
			&v.ID, &v.TenantID, &v.ProjectID, &v.StageID, &v.ExecutionID, &v.ArtifactID, &v.ArtifactSHA256,
			&v.ValidatorVersion, &v.PolicyVersion, &v.Verdict, &v.Acceptance, &v.Report, &v.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ReportSnapshot is one immutable report-ready snapshot row.
type ReportSnapshot struct {
	ID             string
	TenantID       string
	ProjectID      string
	ProjectVersion int
	SnapshotJSON   json.RawMessage
	CreatedBy      string
	CreatedAt      time.Time
}

// ReportVersion is one generated JSON/PDF output from a snapshot.
type ReportVersion struct {
	ID           string
	TenantID     string
	ProjectID    string
	SnapshotID   string
	Format       string
	ArtifactID   string
	SHA256       string
	Status       string
	ErrorMessage string
	CreatedAt    time.Time
}

// InsertReportSnapshot stores a report snapshot.
func (s *Store) InsertReportSnapshot(ctx context.Context, snap ReportSnapshot) error {
	if snap.ID == "" {
		snap.ID = uuid.NewString()
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO report_snapshots (id, tenant_id, project_id, project_version, snapshot_json, created_by)
		VALUES ($1,$2,$3,$4,$5,NULLIF($6,''))`,
		snap.ID, snap.TenantID, snap.ProjectID, snap.ProjectVersion, snap.SnapshotJSON, snap.CreatedBy)
	return err
}

// InsertReportVersion stores one report output attempt.
func (s *Store) InsertReportVersion(ctx context.Context, v ReportVersion) error {
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO report_versions (
			id, tenant_id, project_id, snapshot_id, format, artifact_id, sha256, status, error_message
		) VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9)`,
		v.ID, v.TenantID, v.ProjectID, v.SnapshotID, v.Format, v.ArtifactID, v.SHA256, v.Status, v.ErrorMessage)
	return err
}

// GetReportSnapshot loads one snapshot by id.
func (s *Store) GetReportSnapshot(ctx context.Context, tenantID, projectID, snapshotID string) (ReportSnapshot, error) {
	var snap ReportSnapshot
	var createdBy *string
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, project_version, snapshot_json, created_by, created_at
		FROM report_snapshots WHERE tenant_id = $1 AND project_id = $2 AND id = $3`,
		tenantID, projectID, snapshotID).Scan(
		&snap.ID, &snap.TenantID, &snap.ProjectID, &snap.ProjectVersion, &snap.SnapshotJSON, &createdBy, &snap.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReportSnapshot{}, ErrNotFound
	}
	if createdBy != nil {
		snap.CreatedBy = *createdBy
	}
	return snap, err
}

// ListReportVersions returns versions for a snapshot.
func (s *Store) ListReportVersions(ctx context.Context, tenantID, snapshotID string) ([]ReportVersion, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, snapshot_id, format, COALESCE(artifact_id::text,''), sha256, status, error_message, created_at
		FROM report_versions WHERE tenant_id = $1 AND snapshot_id = $2
		ORDER BY created_at`, tenantID, snapshotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReportVersion
	for rows.Next() {
		var v ReportVersion
		if err := rows.Scan(
			&v.ID, &v.TenantID, &v.ProjectID, &v.SnapshotID, &v.Format, &v.ArtifactID, &v.SHA256, &v.Status, &v.ErrorMessage, &v.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetLatestReportSnapshot returns the newest snapshot for a project.
func (s *Store) GetLatestReportSnapshot(ctx context.Context, tenantID, projectID string) (ReportSnapshot, error) {
	var snap ReportSnapshot
	var createdBy *string
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, project_version, snapshot_json, created_by, created_at
		FROM report_snapshots WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at DESC LIMIT 1`, tenantID, projectID).Scan(
		&snap.ID, &snap.TenantID, &snap.ProjectID, &snap.ProjectVersion, &snap.SnapshotJSON, &createdBy, &snap.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReportSnapshot{}, ErrNotFound
	}
	if createdBy != nil {
		snap.CreatedBy = *createdBy
	}
	return snap, err
}

// GetArtifactByID loads one tenant-scoped artifact by ID (used by toolgateway bridge).
func (s *Store) GetArtifactByID(ctx context.Context, tenantID, artifactID string) (Artifact, error) {
	var a Artifact
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, kind, version, content_type, sha256, schema_name,
		       payload_json, payload_bytes, sensitivity, origin, parent_artifact_id,
		       created_by_execution_id, created_at
		FROM artifacts WHERE tenant_id = $1 AND id = $2`,
		tenantID, artifactID).Scan(
		&a.ID, &a.TenantID, &a.ProjectID, &a.Kind, &a.Version, &a.ContentType, &a.SHA256, &a.SchemaName,
		&a.PayloadJSON, &a.PayloadBytes, &a.Sensitivity, &a.Origin, &a.ParentArtifactID,
		&a.CreatedByExecutionID, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Artifact{}, ErrNotFound
	}
	return a, err
}

// GetArtifactByKindVersion loads one artifact by project, kind, and version.
func (s *Store) GetArtifactByKindVersion(ctx context.Context, tenantID, projectID, kind string, version int) (Artifact, error) {
	var a Artifact
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, kind, version, content_type, sha256, schema_name,
		       payload_json, payload_bytes, sensitivity, origin, parent_artifact_id,
		       created_by_execution_id, created_at
		FROM artifacts WHERE tenant_id = $1 AND project_id = $2 AND kind = $3 AND version = $4`,
		tenantID, projectID, kind, version).Scan(
		&a.ID, &a.TenantID, &a.ProjectID, &a.Kind, &a.Version, &a.ContentType, &a.SHA256, &a.SchemaName,
		&a.PayloadJSON, &a.PayloadBytes, &a.Sensitivity, &a.Origin, &a.ParentArtifactID,
		&a.CreatedByExecutionID, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Artifact{}, ErrNotFound
	}
	return a, err
}

// NextArtifactVersion returns the next version number for (project_id, kind).
func (s *Store) NextArtifactVersion(ctx context.Context, projectID, kind string) (int, error) {
	var version int
	err := s.q.QueryRow(ctx, `
		SELECT COALESCE(MAX(version), 0) + 1 FROM artifacts
		WHERE project_id = $1 AND kind = $2`, projectID, kind).Scan(&version)
	return version, err
}

// InsertArtifactWithID stores an immutable artifact using a caller-supplied ID and version.
func (s *Store) InsertArtifactWithID(ctx context.Context, a Artifact) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	if a.ContentType == "" {
		a.ContentType = "application/json"
	}
	if a.Sensitivity == "" {
		a.Sensitivity = "normal"
	}
	if a.Origin == "" {
		a.Origin = "AGENT"
	}
	payloadBytes := a.PayloadBytes
	if len(payloadBytes) == 0 {
		payloadBytes = a.PayloadJSON
	}
	var payloadJSON any
	if len(a.PayloadJSON) > 0 && json.Valid(a.PayloadJSON) {
		payloadJSON = a.PayloadJSON
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO artifacts (
			id, tenant_id, project_id, kind, version, content_type, sha256, schema_name,
			payload_json, payload_bytes, sensitivity, origin, parent_artifact_id, created_by_execution_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		a.ID, a.TenantID, a.ProjectID, a.Kind, a.Version, a.ContentType, a.SHA256, a.SchemaName,
		payloadJSON, payloadBytes, a.Sensitivity, a.Origin, a.ParentArtifactID, a.CreatedByExecutionID)
	return err
}
