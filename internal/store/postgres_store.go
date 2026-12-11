package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

func (p *Postgres) EnsureNotFrozen(ctx context.Context, tenantID string) error {
	t, err := p.GetTenant(ctx, tenantID)
	if err != nil {
		return err
	}
	if t.Status == TenantFrozen {
		return ErrTenantFrozen
	}
	return nil
}

func (p *Postgres) CreateTenant(ctx context.Context, t Tenant) error {
	if t.Status == "" {
		t.Status = TenantActive
	}
	if t.PolicyVersion == "" {
		t.PolicyVersion = "v1"
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO tenants(id, status, policy_version, created_at) VALUES ($1,$2,$3,$4)`,
		t.ID, t.Status, t.PolicyVersion, t.CreatedAt)
	return mapPGErr(err)
}

func (p *Postgres) GetTenant(ctx context.Context, id string) (Tenant, error) {
	var t Tenant
	err := p.pool.QueryRow(ctx, `
SELECT id::text, status, policy_version, created_at FROM tenants WHERE id=$1`, id).
		Scan(&t.ID, &t.Status, &t.PolicyVersion, &t.CreatedAt)
	if err != nil {
		return Tenant{}, mapPGErr(err)
	}
	return t, nil
}

func (p *Postgres) FreezeTenant(ctx context.Context, id string) error {
	tag, err := p.pool.Exec(ctx, `UPDATE tenants SET status=$2 WHERE id=$1`, id, TenantFrozen)
	if err != nil {
		return mapPGErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) CreateUser(ctx context.Context, u User) error {
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO users(id, subject, created_at) VALUES ($1,$2,$3)`,
		u.ID, u.Subject, u.CreatedAt)
	return mapPGErr(err)
}

func (p *Postgres) CreateMembership(ctx context.Context, m Membership) error {
	_, err := p.pool.Exec(ctx, `
INSERT INTO memberships(id, tenant_id, user_id, role) VALUES ($1,$2,$3,$4)`,
		m.ID, m.TenantID, m.UserID, m.Role)
	return mapPGErr(err)
}

func (p *Postgres) RoleFor(ctx context.Context, tenantID, userID string) (string, error) {
	var role string
	err := p.pool.QueryRow(ctx, `
SELECT role FROM memberships
WHERE tenant_id=$1 AND user_id=$2
ORDER BY CASE role
  WHEN 'Tenant Administrator' THEN 1
  WHEN 'Project Operator' THEN 2
  WHEN 'Engineer' THEN 3
  WHEN 'Approver' THEN 4
  ELSE 5 END
LIMIT 1`, tenantID, userID).Scan(&role)
	if err != nil {
		return "", mapPGErr(err)
	}
	return role, nil
}

func (p *Postgres) HasRole(ctx context.Context, tenantID, userID string, roles ...string) bool {
	if len(roles) == 0 {
		return false
	}
	var ok bool
	err := p.pool.QueryRow(ctx, `
SELECT EXISTS(
  SELECT 1 FROM memberships WHERE tenant_id=$1 AND user_id=$2 AND role = ANY($3)
)`, tenantID, userID, roles).Scan(&ok)
	return err == nil && ok
}

func (p *Postgres) CreateProject(ctx context.Context, proj Project, vms []ProjectVM, stages []Stage) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	now := time.Now().UTC()
	if proj.CreatedAt.IsZero() {
		proj.CreatedAt = now
	}
	proj.UpdatedAt = now
	if proj.ProjectVersion == 0 {
		proj.ProjectVersion = 1
	}
	if proj.Status == "" {
		proj.Status = ProjectCreated
	}
	if len(proj.SourceScope) == 0 {
		proj.SourceScope = json.RawMessage(`{}`)
	}
	if len(proj.TargetScope) == 0 {
		proj.TargetScope = json.RawMessage(`{}`)
	}
	_, err = tx.Exec(ctx, `
INSERT INTO projects(id, tenant_id, name, status, execution_mode, project_version,
  source_scope, target_scope, account_ref, account_id, created_by, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		proj.ID, proj.TenantID, proj.Name, proj.Status, proj.ExecutionMode, proj.ProjectVersion,
		[]byte(proj.SourceScope), []byte(proj.TargetScope), proj.AccountRef, proj.AccountID,
		nullStr(proj.CreatedBy), proj.CreatedAt, proj.UpdatedAt)
	if err != nil {
		return mapPGErr(err)
	}
	for _, vm := range vms {
		if vm.LifecycleState == "" {
			vm.LifecycleState = "SELECTED"
		}
		_, err = tx.Exec(ctx, `
INSERT INTO project_vms(id, tenant_id, project_id, source_vm_id, target_vsi_id, lifecycle_state)
VALUES ($1,$2,$3,$4,$5,$6)`,
			vm.ID, proj.TenantID, proj.ID, vm.SourceVMID, nullStr(vm.TargetVSIID), vm.LifecycleState)
		if err != nil {
			return mapPGErr(err)
		}
	}
	for _, s := range stages {
		if s.State == "" {
			s.State = StageReady
		}
		if s.StateVersion == 0 {
			s.StateVersion = 1
		}
		_, err = tx.Exec(ctx, `
INSERT INTO stages(id, tenant_id, project_id, stage_type, state, state_version,
  current_execution_id, accepted_output_artifact_id, accepted_input_artifact_id,
  latest_input_artifact_id, pause_reason, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			s.ID, proj.TenantID, proj.ID, s.StageType, s.State, s.StateVersion,
			nullStr(s.CurrentExecutionID), nullStr(s.AcceptedOutputArtifactID), nullStr(s.AcceptedInputArtifactID),
			nullStr(s.LatestInputArtifactID), nullStr(s.PauseReason), now, now)
		if err != nil {
			return mapPGErr(err)
		}
	}
	return tx.Commit(ctx)
}

func (p *Postgres) GetProject(ctx context.Context, tenantID, projectID string) (Project, error) {
	var proj Project
	var createdBy *string
	var source, target []byte
	err := p.pool.QueryRow(ctx, `
SELECT id::text, tenant_id::text, name, status, execution_mode, project_version,
  source_scope, target_scope, account_ref, account_id, created_by::text, created_at, updated_at
FROM projects WHERE id=$1 AND tenant_id=$2`, projectID, tenantID).Scan(
		&proj.ID, &proj.TenantID, &proj.Name, &proj.Status, &proj.ExecutionMode, &proj.ProjectVersion,
		&source, &target, &proj.AccountRef, &proj.AccountID, &createdBy, &proj.CreatedAt, &proj.UpdatedAt)
	if err != nil {
		return Project{}, mapPGErr(err)
	}
	proj.CreatedBy = coalesceStr(createdBy)
	proj.SourceScope = source
	proj.TargetScope = target
	return proj, nil
}

func (p *Postgres) UpdateProjectStatus(ctx context.Context, tenantID, projectID, status string) error {
	tag, err := p.pool.Exec(ctx, `
UPDATE projects SET status=$3, updated_at=now(), project_version=project_version+1
WHERE id=$1 AND tenant_id=$2`, projectID, tenantID, status)
	if err != nil {
		return mapPGErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) ListProjectVMs(ctx context.Context, tenantID, projectID string) ([]ProjectVM, error) {
	rows, err := p.pool.Query(ctx, `
SELECT id::text, tenant_id::text, project_id::text, source_vm_id, COALESCE(target_vsi_id,''), lifecycle_state
FROM project_vms WHERE project_id=$1 AND tenant_id=$2 ORDER BY source_vm_id`, projectID, tenantID)
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []ProjectVM{}
	for rows.Next() {
		var vm ProjectVM
		if err := rows.Scan(&vm.ID, &vm.TenantID, &vm.ProjectID, &vm.SourceVMID, &vm.TargetVSIID, &vm.LifecycleState); err != nil {
			return nil, err
		}
		out = append(out, vm)
	}
	return out, rows.Err()
}

func (p *Postgres) GetStage(ctx context.Context, tenantID, projectID, stageType string) (Stage, error) {
	var s Stage
	var cur, accOut, accIn, latest, pause *string
	err := p.pool.QueryRow(ctx, `
SELECT id::text, tenant_id::text, project_id::text, stage_type, state, state_version,
  current_execution_id::text, accepted_output_artifact_id::text, accepted_input_artifact_id::text,
  latest_input_artifact_id::text, pause_reason, created_at, updated_at
FROM stages WHERE tenant_id=$1 AND project_id=$2 AND stage_type=$3`, tenantID, projectID, stageType).Scan(
		&s.ID, &s.TenantID, &s.ProjectID, &s.StageType, &s.State, &s.StateVersion,
		&cur, &accOut, &accIn, &latest, &pause, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return Stage{}, mapPGErr(err)
	}
	s.CurrentExecutionID = coalesceStr(cur)
	s.AcceptedOutputArtifactID = coalesceStr(accOut)
	s.AcceptedInputArtifactID = coalesceStr(accIn)
	s.LatestInputArtifactID = coalesceStr(latest)
	s.PauseReason = coalesceStr(pause)
	return s, nil
}

func (p *Postgres) UpdateStage(ctx context.Context, tenantID string, stage Stage, expectedVersion int) error {
	tag, err := p.pool.Exec(ctx, `
UPDATE stages SET
  state=$4, state_version=$5,
  current_execution_id=$6, accepted_output_artifact_id=$7, accepted_input_artifact_id=$8,
  latest_input_artifact_id=$9, pause_reason=$10, updated_at=now()
WHERE tenant_id=$1 AND project_id=$2 AND stage_type=$3 AND state_version=$11`,
		tenantID, stage.ProjectID, stage.StageType,
		stage.State, expectedVersion+1,
		nullStr(stage.CurrentExecutionID), nullStr(stage.AcceptedOutputArtifactID), nullStr(stage.AcceptedInputArtifactID),
		nullStr(stage.LatestInputArtifactID), nullStr(stage.PauseReason),
		expectedVersion)
	if err != nil {
		return mapPGErr(err)
	}
	if tag.RowsAffected() == 0 {
		// Distinguish missing vs version mismatch.
		var cur int
		err := p.pool.QueryRow(ctx, `
SELECT state_version FROM stages WHERE tenant_id=$1 AND project_id=$2 AND stage_type=$3`,
			tenantID, stage.ProjectID, stage.StageType).Scan(&cur)
		if err != nil {
			return mapPGErr(err)
		}
		return ErrStageVersionMismatch
	}
	return nil
}

func (p *Postgres) NextAttemptNo(ctx context.Context, stageID string) (int, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// Serialize attempt allocation against the stage row.
	if _, err := tx.Exec(ctx, `SELECT id FROM stages WHERE id=$1 FOR UPDATE`, stageID); err != nil {
		return 0, mapPGErr(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(attempt_no), 0) + 1 FROM agent_executions WHERE stage_id=$1`, stageID).Scan(&n); err != nil {
		return 0, mapPGErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return n, nil
}

func (p *Postgres) CreateExecution(ctx context.Context, e AgentExecution) error {
	if e.WorkflowType == "" {
		e.WorkflowType = "STAGE"
	}
	if e.StartedAt.IsZero() {
		e.StartedAt = time.Now().UTC()
	}
	if len(e.Blockers) == 0 {
		e.Blockers = json.RawMessage(`[]`)
	}
	if len(e.Warnings) == 0 {
		e.Warnings = json.RawMessage(`[]`)
	}
	if len(e.InputRefs) == 0 {
		e.InputRefs = json.RawMessage(`{}`)
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO agent_executions(
  id, tenant_id, project_id, stage_id, agent_id, workflow_type, attempt_no, state, trigger,
  outcome, output_schema, blockers, warnings, summary, failure_category, validation_verdict,
  input_refs, output_artifact_id, output_sha256, error, supersedes_execution_id, task_id,
  fencing_token, started_at, completed_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25)`,
		e.ID, e.TenantID, e.ProjectID, e.StageID, e.AgentID, e.WorkflowType, e.AttemptNo, e.State, e.Trigger,
		nullStr(e.Outcome), nullStr(e.OutputSchema), []byte(e.Blockers), []byte(e.Warnings), nullStr(e.Summary),
		nullStr(e.FailureCategory), nullStr(e.ValidationVerdict), []byte(e.InputRefs),
		nullStr(e.OutputArtifactID), nullStr(e.OutputSHA256), jsonOr(e.Error, "null"),
		nullStr(e.SupersedesExecutionID), nullStr(e.TaskID), e.FencingToken, e.StartedAt, nullTime(e.CompletedAt))
	return mapPGErr(err)
}

func (p *Postgres) UpdateExecution(ctx context.Context, e AgentExecution) error {
	if len(e.Blockers) == 0 {
		e.Blockers = json.RawMessage(`[]`)
	}
	if len(e.Warnings) == 0 {
		e.Warnings = json.RawMessage(`[]`)
	}
	if len(e.InputRefs) == 0 {
		e.InputRefs = json.RawMessage(`{}`)
	}
	tag, err := p.pool.Exec(ctx, `
UPDATE agent_executions SET
  state=$3, outcome=$4, output_schema=$5, blockers=$6, warnings=$7, summary=$8,
  failure_category=$9, validation_verdict=$10, input_refs=$11, output_artifact_id=$12,
  output_sha256=$13, error=$14, supersedes_execution_id=$15, task_id=$16, fencing_token=$17,
  completed_at=$18
WHERE id=$1 AND tenant_id=$2`,
		e.ID, e.TenantID, e.State, nullStr(e.Outcome), nullStr(e.OutputSchema),
		[]byte(e.Blockers), []byte(e.Warnings), nullStr(e.Summary), nullStr(e.FailureCategory),
		nullStr(e.ValidationVerdict), []byte(e.InputRefs), nullStr(e.OutputArtifactID),
		nullStr(e.OutputSHA256), jsonOr(e.Error, "null"), nullStr(e.SupersedesExecutionID),
		nullStr(e.TaskID), e.FencingToken, nullTime(e.CompletedAt))
	if err != nil {
		return mapPGErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func scanExecution(row pgx.Row) (AgentExecution, error) {
	var e AgentExecution
	var outcome, outSchema, summary, failCat, verdict, outArt, outSHA, supersede, task *string
	var blockers, warnings, inputRefs, errJSON []byte
	var completedAt *time.Time
	err := row.Scan(
		&e.ID, &e.TenantID, &e.ProjectID, &e.StageID, &e.AgentID, &e.WorkflowType, &e.AttemptNo, &e.State, &e.Trigger,
		&outcome, &outSchema, &blockers, &warnings, &summary, &failCat, &verdict,
		&inputRefs, &outArt, &outSHA, &errJSON, &supersede, &task, &e.FencingToken, &e.StartedAt, &completedAt)
	if err != nil {
		return AgentExecution{}, mapPGErr(err)
	}
	e.Outcome = coalesceStr(outcome)
	e.OutputSchema = coalesceStr(outSchema)
	e.Summary = coalesceStr(summary)
	e.FailureCategory = coalesceStr(failCat)
	e.ValidationVerdict = coalesceStr(verdict)
	e.OutputArtifactID = coalesceStr(outArt)
	e.OutputSHA256 = coalesceStr(outSHA)
	e.SupersedesExecutionID = coalesceStr(supersede)
	e.TaskID = coalesceStr(task)
	e.Blockers = blockers
	e.Warnings = warnings
	e.InputRefs = inputRefs
	if len(errJSON) > 0 && string(errJSON) != "null" {
		e.Error = errJSON
	}
	if completedAt != nil {
		e.CompletedAt = *completedAt
	}
	return e, nil
}

const execCols = `id::text, tenant_id::text, project_id::text, stage_id::text, agent_id, workflow_type, attempt_no, state, trigger,
  outcome, output_schema, blockers, warnings, summary, failure_category, validation_verdict,
  input_refs, output_artifact_id::text, output_sha256, error, supersedes_execution_id::text, task_id::text,
  fencing_token, started_at, completed_at`

func (p *Postgres) GetExecution(ctx context.Context, tenantID, executionID string) (AgentExecution, error) {
	return scanExecution(p.pool.QueryRow(ctx, `SELECT `+execCols+` FROM agent_executions WHERE id=$1 AND tenant_id=$2`, executionID, tenantID))
}

func (p *Postgres) ListExecutions(ctx context.Context, tenantID, stageID string) ([]AgentExecution, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+execCols+` FROM agent_executions WHERE tenant_id=$1 AND stage_id=$2 ORDER BY attempt_no`, tenantID, stageID)
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []AgentExecution{}
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Postgres) NextArtifactVersion(ctx context.Context, projectID, kind string) (int, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT id FROM projects WHERE id=$1 FOR UPDATE`, projectID); err != nil {
		return 0, mapPGErr(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(version), 0) + 1 FROM artifacts WHERE project_id=$1 AND kind=$2`, projectID, kind).Scan(&n); err != nil {
		return 0, mapPGErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return n, nil
}

func (p *Postgres) CreateArtifact(ctx context.Context, a Artifact) error {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	if a.ContentType == "" {
		a.ContentType = "application/json"
	}
	if a.Sensitivity == "" {
		a.Sensitivity = "normal"
	}
	if a.Origin == "" {
		a.Origin = OriginSystem
	}
	// JSONB canonicalizes on write/read and breaks pin-exact sha256 checks.
	// Always persist the exact hashed bytes in payload_bytes.
	if len(a.PayloadJSON) > 0 && len(a.PayloadBytes) == 0 {
		a.PayloadBytes = append([]byte(nil), a.PayloadJSON...)
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO artifacts(id, tenant_id, project_id, kind, version, content_type, sha256, schema_name,
  payload_json, payload_bytes, sensitivity, origin, parent_artifact_id, created_by_execution_id, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		a.ID, a.TenantID, a.ProjectID, a.Kind, a.Version, a.ContentType, a.SHA256, a.SchemaName,
		jsonOr(a.PayloadJSON, "null"), a.PayloadBytes, a.Sensitivity, a.Origin,
		nullStr(a.ParentArtifactID), nullStr(a.CreatedByExecutionID), a.CreatedAt)
	return mapPGErr(err)
}

func scanArtifact(row pgx.Row) (Artifact, error) {
	var a Artifact
	var parent, creator *string
	var payloadJSON, payloadBytes []byte
	err := row.Scan(
		&a.ID, &a.TenantID, &a.ProjectID, &a.Kind, &a.Version, &a.ContentType, &a.SHA256, &a.SchemaName,
		&payloadJSON, &payloadBytes, &a.Sensitivity, &a.Origin, &parent, &creator, &a.CreatedAt)
	if err != nil {
		return Artifact{}, mapPGErr(err)
	}
	// Prefer exact hashed bytes for JSON pins (JSONB can canonicalize).
	// Do not promote XML/binary companions into PayloadJSON — that breaks artifact.read.
	a.PayloadBytes = payloadBytes
	if len(payloadBytes) > 0 && len(payloadJSON) > 0 && json.Valid(payloadJSON) {
		a.PayloadJSON = append([]byte(nil), payloadBytes...)
	} else if len(payloadJSON) > 0 && string(payloadJSON) != "null" {
		a.PayloadJSON = payloadJSON
	}
	a.ParentArtifactID = coalesceStr(parent)
	a.CreatedByExecutionID = coalesceStr(creator)
	return a, nil
}

const artCols = `id::text, tenant_id::text, project_id::text, kind, version, content_type, sha256, schema_name,
  payload_json, payload_bytes, sensitivity, origin, parent_artifact_id::text, created_by_execution_id::text, created_at`

func (p *Postgres) GetArtifact(ctx context.Context, tenantID, artifactID string) (Artifact, error) {
	return scanArtifact(p.pool.QueryRow(ctx, `SELECT `+artCols+` FROM artifacts WHERE id=$1 AND tenant_id=$2`, artifactID, tenantID))
}

func (p *Postgres) GetArtifactByKindVersion(ctx context.Context, tenantID, projectID, kind string, version int) (Artifact, error) {
	return scanArtifact(p.pool.QueryRow(ctx, `
SELECT `+artCols+` FROM artifacts WHERE tenant_id=$1 AND project_id=$2 AND kind=$3 AND version=$4`,
		tenantID, projectID, kind, version))
}

func (p *Postgres) ListArtifacts(ctx context.Context, tenantID, projectID, kind string) ([]Artifact, error) {
	var rows pgx.Rows
	var err error
	if kind == "" {
		rows, err = p.pool.Query(ctx, `SELECT `+artCols+` FROM artifacts WHERE tenant_id=$1 AND project_id=$2 ORDER BY kind, version`, tenantID, projectID)
	} else {
		rows, err = p.pool.Query(ctx, `SELECT `+artCols+` FROM artifacts WHERE tenant_id=$1 AND project_id=$2 AND kind=$3 ORDER BY version`, tenantID, projectID, kind)
	}
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []Artifact{}
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (p *Postgres) CreateHandoff(ctx context.Context, h Handoff) error {
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now().UTC()
	}
	if h.Status == "" {
		h.Status = HandoffActive
	}
	if h.ValidationStatus == "" {
		h.ValidationStatus = "ACCEPTED"
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO handoffs(id, tenant_id, project_id, from_stage, to_stage, source_execution_id, artifact_id,
  version, sha256, contract_schema, validation_status, stage_approval_id, status, superseded_by_handoff_id, selections, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		h.ID, h.TenantID, h.ProjectID, h.FromStage, h.ToStage, h.SourceExecutionID, h.ArtifactID,
		h.Version, h.SHA256, h.ContractSchema, h.ValidationStatus, nullStr(h.StageApprovalID), h.Status,
		nullStr(h.SupersededByHandoffID), jsonOr(h.Selections, "null"), h.CreatedAt)
	return mapPGErr(err)
}

func (p *Postgres) SupersedeHandoffsFrom(ctx context.Context, tenantID, projectID, fromStage string) error {
	_, err := p.pool.Exec(ctx, `
UPDATE handoffs SET status=$4
WHERE tenant_id=$1 AND project_id=$2 AND from_stage=$3 AND status=$5`,
		tenantID, projectID, fromStage, HandoffSuperseded, HandoffActive)
	return mapPGErr(err)
}

func (p *Postgres) ListHandoffs(ctx context.Context, tenantID, projectID string) ([]Handoff, error) {
	rows, err := p.pool.Query(ctx, `
SELECT id::text, tenant_id::text, project_id::text, from_stage, to_stage, source_execution_id::text, artifact_id::text,
  version, sha256, contract_schema, validation_status, stage_approval_id::text, status, superseded_by_handoff_id::text,
  selections, created_at
FROM handoffs WHERE tenant_id=$1 AND project_id=$2 ORDER BY created_at`, tenantID, projectID)
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []Handoff{}
	for rows.Next() {
		var h Handoff
		var approval, superseded *string
		var selections []byte
		if err := rows.Scan(
			&h.ID, &h.TenantID, &h.ProjectID, &h.FromStage, &h.ToStage, &h.SourceExecutionID, &h.ArtifactID,
			&h.Version, &h.SHA256, &h.ContractSchema, &h.ValidationStatus, &approval, &h.Status, &superseded,
			&selections, &h.CreatedAt); err != nil {
			return nil, err
		}
		h.StageApprovalID = coalesceStr(approval)
		h.SupersededByHandoffID = coalesceStr(superseded)
		if len(selections) > 0 && string(selections) != "null" {
			h.Selections = selections
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (p *Postgres) CreateApproval(ctx context.Context, a Approval) error {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	if len(a.ResourceScope) == 0 {
		a.ResourceScope = json.RawMessage(`{}`)
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO approvals(id, tenant_id, project_id, approval_type, action, resource_scope, payload_version,
  payload_sha256, approver_user_id, status, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		a.ID, a.TenantID, a.ProjectID, a.ApprovalType, nullStr(a.Action), []byte(a.ResourceScope),
		a.PayloadVersion, a.PayloadSHA256, a.ApproverUserID, a.Status, a.CreatedAt)
	return mapPGErr(err)
}

func (p *Postgres) GetApproval(ctx context.Context, tenantID, approvalID string) (Approval, error) {
	var a Approval
	var action *string
	var scope []byte
	err := p.pool.QueryRow(ctx, `
SELECT id::text, tenant_id::text, project_id::text, approval_type, action, resource_scope, payload_version,
  payload_sha256, approver_user_id::text, status, created_at
FROM approvals WHERE id=$1 AND tenant_id=$2`, approvalID, tenantID).Scan(
		&a.ID, &a.TenantID, &a.ProjectID, &a.ApprovalType, &action, &scope, &a.PayloadVersion,
		&a.PayloadSHA256, &a.ApproverUserID, &a.Status, &a.CreatedAt)
	if err != nil {
		return Approval{}, mapPGErr(err)
	}
	a.Action = coalesceStr(action)
	a.ResourceScope = scope
	return a, nil
}

func (p *Postgres) CreateValidation(ctx context.Context, v StageValidation) error {
	if v.CreatedAt.IsZero() {
		v.CreatedAt = time.Now().UTC()
	}
	if len(v.Report) == 0 {
		v.Report = json.RawMessage(`{}`)
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO stage_validations(id, tenant_id, project_id, stage_id, execution_id, artifact_id, artifact_sha256,
  validator_version, policy_version, verdict, acceptance, report, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		v.ID, v.TenantID, v.ProjectID, v.StageID, v.ExecutionID, v.ArtifactID, v.ArtifactSHA256,
		v.ValidatorVersion, v.PolicyVersion, v.Verdict, v.Acceptance, []byte(v.Report), v.CreatedAt)
	return mapPGErr(err)
}

func scanValidation(row pgx.Row) (StageValidation, error) {
	var v StageValidation
	var report []byte
	err := row.Scan(
		&v.ID, &v.TenantID, &v.ProjectID, &v.StageID, &v.ExecutionID, &v.ArtifactID, &v.ArtifactSHA256,
		&v.ValidatorVersion, &v.PolicyVersion, &v.Verdict, &v.Acceptance, &report, &v.CreatedAt)
	if err != nil {
		return StageValidation{}, mapPGErr(err)
	}
	v.Report = report
	return v, nil
}

const valCols = `id::text, tenant_id::text, project_id::text, stage_id::text, execution_id::text, artifact_id::text, artifact_sha256,
  validator_version, policy_version, verdict, acceptance, report, created_at`

func (p *Postgres) LatestValidation(ctx context.Context, tenantID, stageID string) (StageValidation, error) {
	return scanValidation(p.pool.QueryRow(ctx, `
SELECT `+valCols+` FROM stage_validations WHERE tenant_id=$1 AND stage_id=$2 ORDER BY created_at DESC LIMIT 1`,
		tenantID, stageID))
}

func (p *Postgres) GetValidationByExecution(ctx context.Context, tenantID, executionID string) (StageValidation, error) {
	return scanValidation(p.pool.QueryRow(ctx, `
SELECT `+valCols+` FROM stage_validations WHERE tenant_id=$1 AND execution_id=$2 ORDER BY created_at DESC LIMIT 1`,
		tenantID, executionID))
}

func (p *Postgres) CreateDecision(ctx context.Context, d StageDecision) error {
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	if d.Status == "" {
		d.Status = DecisionOpen
	}
	if len(d.AnswerSchema) == 0 {
		d.AnswerSchema = json.RawMessage(`{}`)
	}
	var answeredAt any
	if d.AnsweredAt != nil {
		answeredAt = *d.AnsweredAt
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO stage_decisions(id, tenant_id, project_id, stage_id, execution_id, kind, code, prompt,
  answer_schema, resolvable_by, status, answer_artifact_id, answered_by, answered_at, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		d.ID, d.TenantID, d.ProjectID, d.StageID, d.ExecutionID, d.Kind, d.Code, d.Prompt,
		[]byte(d.AnswerSchema), d.ResolvableBy, d.Status, nullStr(d.AnswerArtifactID), nullStr(d.AnsweredBy),
		answeredAt, d.CreatedAt)
	return mapPGErr(err)
}

func scanDecision(row pgx.Row) (StageDecision, error) {
	var d StageDecision
	var schema []byte
	var answerArt, answeredBy *string
	var answeredAt *time.Time
	err := row.Scan(
		&d.ID, &d.TenantID, &d.ProjectID, &d.StageID, &d.ExecutionID, &d.Kind, &d.Code, &d.Prompt,
		&schema, &d.ResolvableBy, &d.Status, &answerArt, &answeredBy, &answeredAt, &d.CreatedAt)
	if err != nil {
		return StageDecision{}, mapPGErr(err)
	}
	d.AnswerSchema = schema
	d.AnswerArtifactID = coalesceStr(answerArt)
	d.AnsweredBy = coalesceStr(answeredBy)
	d.AnsweredAt = answeredAt
	return d, nil
}

const decCols = `id::text, tenant_id::text, project_id::text, stage_id::text, execution_id::text, kind, code, prompt,
  answer_schema, resolvable_by, status, answer_artifact_id::text, answered_by::text, answered_at, created_at`

func (p *Postgres) ListDecisions(ctx context.Context, tenantID, projectID, status string) ([]StageDecision, error) {
	var rows pgx.Rows
	var err error
	if status == "" {
		rows, err = p.pool.Query(ctx, `SELECT `+decCols+` FROM stage_decisions WHERE tenant_id=$1 AND project_id=$2 ORDER BY created_at`, tenantID, projectID)
	} else {
		rows, err = p.pool.Query(ctx, `SELECT `+decCols+` FROM stage_decisions WHERE tenant_id=$1 AND project_id=$2 AND status=$3 ORDER BY created_at`, tenantID, projectID, status)
	}
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []StageDecision{}
	for rows.Next() {
		d, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (p *Postgres) GetDecision(ctx context.Context, tenantID, decisionID string) (StageDecision, error) {
	return scanDecision(p.pool.QueryRow(ctx, `SELECT `+decCols+` FROM stage_decisions WHERE id=$1 AND tenant_id=$2`, decisionID, tenantID))
}

func (p *Postgres) UpdateDecision(ctx context.Context, d StageDecision) error {
	var answeredAt any
	if d.AnsweredAt != nil {
		answeredAt = *d.AnsweredAt
	}
	if len(d.AnswerSchema) == 0 {
		d.AnswerSchema = json.RawMessage(`{}`)
	}
	tag, err := p.pool.Exec(ctx, `
UPDATE stage_decisions SET kind=$3, code=$4, prompt=$5, answer_schema=$6, resolvable_by=$7, status=$8,
  answer_artifact_id=$9, answered_by=$10, answered_at=$11
WHERE id=$1 AND tenant_id=$2`,
		d.ID, d.TenantID, d.Kind, d.Code, d.Prompt, []byte(d.AnswerSchema), d.ResolvableBy, d.Status,
		nullStr(d.AnswerArtifactID), nullStr(d.AnsweredBy), answeredAt)
	if err != nil {
		return mapPGErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) CreateToolInvocation(ctx context.Context, t ToolInvocation) error {
	if t.StartedAt.IsZero() {
		t.StartedAt = time.Now().UTC()
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO tool_invocations(id, tenant_id, project_id, execution_id, agent_id, tool_name, profile, status,
  payload_sha256, payload_ref, result_ref, error_code, duration_ms, started_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		t.ID, t.TenantID, t.ProjectID, t.ExecutionID, t.AgentID, t.ToolName, t.Profile, t.Status,
		t.PayloadSHA256, nullStr(t.PayloadRef), nullStr(t.ResultRef), nullStr(t.ErrorCode), t.DurationMS, t.StartedAt)
	return mapPGErr(err)
}

func (p *Postgres) ListToolInvocations(ctx context.Context, tenantID, projectID, executionID string) ([]ToolInvocation, error) {
	q := `
SELECT id::text, tenant_id::text, project_id::text, execution_id::text, agent_id, tool_name, profile, status,
  payload_sha256, COALESCE(payload_ref,''), COALESCE(result_ref,''), COALESCE(error_code,''), duration_ms, started_at
FROM tool_invocations WHERE tenant_id=$1 AND project_id=$2`
	args := []any{tenantID, projectID}
	if executionID != "" {
		q += ` AND execution_id=$3`
		args = append(args, executionID)
	}
	q += ` ORDER BY started_at ASC`
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []ToolInvocation{}
	for rows.Next() {
		var t ToolInvocation
		if err := rows.Scan(&t.ID, &t.TenantID, &t.ProjectID, &t.ExecutionID, &t.AgentID, &t.ToolName, &t.Profile, &t.Status,
			&t.PayloadSHA256, &t.PayloadRef, &t.ResultRef, &t.ErrorCode, &t.DurationMS, &t.StartedAt); err != nil {
			return nil, mapPGErr(err)
		}
		out = append(out, t)
	}
	return out, mapPGErr(rows.Err())
}

func (p *Postgres) AppendAudit(ctx context.Context, e AuditEvent) error {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	if len(e.Payload) == 0 {
		e.Payload = json.RawMessage(`{}`)
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO audit_events(id, tenant_id, project_id, event_type, actor_id, payload, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		e.ID, e.TenantID, e.ProjectID, e.EventType, e.ActorID, []byte(e.Payload), e.CreatedAt)
	return mapPGErr(err)
}

func (p *Postgres) ListAudit(ctx context.Context, tenantID, projectID string) ([]AuditEvent, error) {
	rows, err := p.pool.Query(ctx, `
SELECT id::text, tenant_id::text, project_id::text, event_type, actor_id, payload, created_at
FROM audit_events WHERE tenant_id=$1 AND project_id=$2 ORDER BY created_at DESC`, tenantID, projectID)
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var e AuditEvent
		var payload []byte
		if err := rows.Scan(&e.ID, &e.TenantID, &e.ProjectID, &e.EventType, &e.ActorID, &payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Payload = payload
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Postgres) CreateEscalation(ctx context.Context, e EngineeringEscalation) error {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	if e.Status == "" {
		e.Status = EscalationOpen
	}
	if e.AssignedEngineeringRole == "" {
		e.AssignedEngineeringRole = RoleEngineer
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO engineering_escalations(id, tenant_id, project_id, source_stage, affected_resource_ids, category,
  description, evidence_refs, assigned_engineering_role, status, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		e.ID, e.TenantID, e.ProjectID, e.SourceStage, jsonOr(e.AffectedResourceIDs, "[]"), e.Category,
		e.Description, jsonOr(e.EvidenceRefs, "[]"), e.AssignedEngineeringRole, e.Status, e.CreatedAt)
	return mapPGErr(err)
}

func (p *Postgres) GetEscalation(ctx context.Context, tenantID, escalationID string) (EngineeringEscalation, error) {
	var e EngineeringEscalation
	var affected, evidence []byte
	err := p.pool.QueryRow(ctx, `
SELECT id, tenant_id, project_id, source_stage, affected_resource_ids, category, description,
  evidence_refs, assigned_engineering_role, status, created_at
FROM engineering_escalations WHERE id=$1 AND tenant_id=$2`, escalationID, tenantID).Scan(
		&e.ID, &e.TenantID, &e.ProjectID, &e.SourceStage, &affected, &e.Category, &e.Description,
		&evidence, &e.AssignedEngineeringRole, &e.Status, &e.CreatedAt)
	if err != nil {
		return EngineeringEscalation{}, mapPGErr(err)
	}
	e.AffectedResourceIDs = affected
	e.EvidenceRefs = evidence
	return e, nil
}

func (p *Postgres) ListEscalations(ctx context.Context, tenantID, projectID string) ([]EngineeringEscalation, error) {
	rows, err := p.pool.Query(ctx, `
SELECT id, tenant_id, project_id, source_stage, affected_resource_ids, category, description,
  evidence_refs, assigned_engineering_role, status, created_at
FROM engineering_escalations WHERE tenant_id=$1 AND project_id=$2 ORDER BY created_at`, tenantID, projectID)
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []EngineeringEscalation{}
	for rows.Next() {
		var e EngineeringEscalation
		var affected, evidence []byte
		if err := rows.Scan(&e.ID, &e.TenantID, &e.ProjectID, &e.SourceStage, &affected, &e.Category, &e.Description,
			&evidence, &e.AssignedEngineeringRole, &e.Status, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.AffectedResourceIDs = affected
		e.EvidenceRefs = evidence
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Postgres) UpdateEscalation(ctx context.Context, e EngineeringEscalation) error {
	ct, err := p.pool.Exec(ctx, `
UPDATE engineering_escalations SET status=$1, description=$2, evidence_refs=$3
WHERE id=$4 AND tenant_id=$5`, e.Status, e.Description, jsonOr(e.EvidenceRefs, "[]"), e.ID, e.TenantID)
	if err != nil {
		return mapPGErr(err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) CreateTask(ctx context.Context, t Task) error {
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO tasks(id, tenant_id, project_id, stage_id, state, lease_owner, lease_expires_at, fencing_token, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		t.ID, t.TenantID, t.ProjectID, nullStr(t.StageID), t.State, nullStr(t.LeaseOwner), t.LeaseExpiresAt, t.FencingToken, t.CreatedAt)
	return mapPGErr(err)
}

func (p *Postgres) UpdateTask(ctx context.Context, t Task) error {
	ct, err := p.pool.Exec(ctx, `
UPDATE tasks SET state=$1, lease_owner=$2, lease_expires_at=$3, fencing_token=$4
WHERE id=$5 AND tenant_id=$6`, t.State, nullStr(t.LeaseOwner), t.LeaseExpiresAt, t.FencingToken, t.ID, t.TenantID)
	if err != nil {
		return mapPGErr(err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) GetTaskByStage(ctx context.Context, tenantID, projectID, stageID string) (Task, error) {
	var t Task
	var stageIDPtr, owner *string
	err := p.pool.QueryRow(ctx, `
SELECT id, tenant_id, project_id, stage_id, state, lease_owner, lease_expires_at, fencing_token, created_at
FROM tasks WHERE tenant_id=$1 AND project_id=$2 AND stage_id=$3
ORDER BY created_at DESC LIMIT 1`, tenantID, projectID, stageID).Scan(
		&t.ID, &t.TenantID, &t.ProjectID, &stageIDPtr, &t.State, &owner, &t.LeaseExpiresAt, &t.FencingToken, &t.CreatedAt)
	if err != nil {
		return Task{}, mapPGErr(err)
	}
	if stageIDPtr != nil {
		t.StageID = *stageIDPtr
	}
	if owner != nil {
		t.LeaseOwner = *owner
	}
	return t, nil
}

func (p *Postgres) ListExpiredLeases(ctx context.Context, now time.Time) ([]Task, error) {
	rows, err := p.pool.Query(ctx, `
SELECT id, tenant_id, project_id, stage_id, state, lease_owner, lease_expires_at, fencing_token, created_at
FROM tasks WHERE state=$1 AND lease_expires_at IS NOT NULL AND lease_expires_at < $2`, TaskRunning, now)
	if err != nil {
		return nil, mapPGErr(err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var t Task
		var stageIDPtr, owner *string
		if err := rows.Scan(&t.ID, &t.TenantID, &t.ProjectID, &stageIDPtr, &t.State, &owner, &t.LeaseExpiresAt, &t.FencingToken, &t.CreatedAt); err != nil {
			return nil, err
		}
		if stageIDPtr != nil {
			t.StageID = *stageIDPtr
		}
		if owner != nil {
			t.LeaseOwner = *owner
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
