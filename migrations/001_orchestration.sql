-- Orchestration Layer slice: two-VM project context, stage executions,
-- versioned artifacts, pinned handoffs, Guided stage approvals, validations,
-- and append-only audit history.

CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS tenants (
    id UUID PRIMARY KEY,
    status TEXT NOT NULL,
    policy_version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS projects (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL UNIQUE REFERENCES tenants (id),
    name TEXT NOT NULL,
    status TEXT NOT NULL,
    execution_mode TEXT NOT NULL,
    project_version INT NOT NULL,
    source_scope JSONB NOT NULL,
    target_scope JSONB NOT NULL,
    account_ref UUID NOT NULL,
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS project_vms (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL REFERENCES projects (id),
    source_vm_id TEXT NOT NULL,
    target_vsi_id TEXT,
    lifecycle_state TEXT NOT NULL,
    UNIQUE (project_id, source_vm_id)
);

CREATE TABLE IF NOT EXISTS stages (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL REFERENCES projects (id),
    stage_type TEXT NOT NULL,
    state TEXT NOT NULL,
    state_version INT NOT NULL,
    current_execution_id UUID,
    accepted_output_artifact_id UUID,
    UNIQUE (project_id, stage_type)
);

CREATE TABLE IF NOT EXISTS agent_executions (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL,
    stage_id UUID NOT NULL REFERENCES stages (id),
    agent_id TEXT NOT NULL,
    workflow_type TEXT NOT NULL,
    attempt_no INT NOT NULL,
    trigger TEXT NOT NULL,
    state TEXT NOT NULL,
    input_refs JSONB NOT NULL,
    output_artifact_id UUID,
    output_sha256 TEXT,
    output_schema TEXT,
    outcome TEXT,
    blockers JSONB NOT NULL DEFAULT '[]'::jsonb,
    warnings JSONB NOT NULL DEFAULT '[]'::jsonb,
    summary TEXT,
    failure_category TEXT,
    validation_verdict TEXT,
    error JSONB,
    fencing_token BIGINT NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ,
    UNIQUE (stage_id, attempt_no)
);

CREATE UNIQUE INDEX IF NOT EXISTS agent_executions_one_running
    ON agent_executions (stage_id)
    WHERE state = 'RUNNING';

CREATE TABLE IF NOT EXISTS artifacts (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL,
    kind TEXT NOT NULL,
    version INT NOT NULL,
    content_type TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    schema_name TEXT NOT NULL,
    payload_json JSONB,
    payload_bytes BYTEA NOT NULL,
    sensitivity TEXT NOT NULL,
    origin TEXT NOT NULL,
    parent_artifact_id UUID,
    created_by_execution_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, kind, version)
);

CREATE OR REPLACE FUNCTION forbid_artifact_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'artifacts are immutable';
END;
$$;

DROP TRIGGER IF EXISTS artifacts_immutable ON artifacts;
CREATE TRIGGER artifacts_immutable
    BEFORE UPDATE OR DELETE ON artifacts
    FOR EACH ROW EXECUTE FUNCTION forbid_artifact_mutation();

CREATE TABLE IF NOT EXISTS handoffs (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL,
    from_stage TEXT NOT NULL,
    to_stage TEXT NOT NULL,
    source_execution_id UUID NOT NULL,
    artifact_id UUID NOT NULL,
    artifact_version INT NOT NULL,
    artifact_sha256 TEXT NOT NULL,
    contract_schema TEXT NOT NULL,
    validation_status TEXT NOT NULL,
    stage_approval_id UUID,
    status TEXT NOT NULL,
    superseded_by_handoff_id UUID,
    selections JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS handoffs_one_active
    ON handoffs (project_id, from_stage, to_stage)
    WHERE status = 'ACTIVE';

CREATE TABLE IF NOT EXISTS approvals (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL,
    approval_type TEXT NOT NULL,
    stage_type TEXT,
    action TEXT,
    resource_scope JSONB,
    payload_version INT NOT NULL,
    payload_sha256 TEXT NOT NULL,
    artifact_id UUID NOT NULL,
    approver_user_id TEXT NOT NULL,
    status TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS stage_validations (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL,
    stage_id UUID NOT NULL,
    execution_id UUID NOT NULL,
    artifact_id UUID NOT NULL,
    artifact_sha256 TEXT NOT NULL,
    validator_version TEXT NOT NULL,
    policy_version TEXT NOT NULL,
    verdict TEXT NOT NULL,
    acceptance TEXT NOT NULL,
    report JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS audit_events (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID,
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT,
    decision TEXT,
    reason TEXT,
    approval_id UUID,
    checksums JSONB,
    correlation_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS project_vms_tenant_project ON project_vms (tenant_id, project_id);
CREATE INDEX IF NOT EXISTS stages_tenant_project ON stages (tenant_id, project_id);
CREATE INDEX IF NOT EXISTS agent_executions_tenant_project ON agent_executions (tenant_id, project_id);
CREATE INDEX IF NOT EXISTS artifacts_tenant_project ON artifacts (tenant_id, project_id);
CREATE INDEX IF NOT EXISTS handoffs_tenant_project ON handoffs (tenant_id, project_id);
CREATE INDEX IF NOT EXISTS audit_events_tenant_project ON audit_events (tenant_id, project_id);
