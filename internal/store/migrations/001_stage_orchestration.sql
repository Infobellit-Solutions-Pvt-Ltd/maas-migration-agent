-- Stage orchestration schema for Discovery, Source Design, Profile Mapping, and Target Design (§5.2 + §14).
-- Apply with: psql $DATABASE_URL -f 001_stage_orchestration.sql
-- Legacy name: 001_discovery_orchestration.sql (Migrate treats either as applied).

CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS tenants (
  id UUID PRIMARY KEY,
  status TEXT NOT NULL CHECK (status IN ('ACTIVE', 'FROZEN')),
  policy_version TEXT NOT NULL DEFAULT 'v1',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS users (
  id UUID PRIMARY KEY,
  subject TEXT NOT NULL UNIQUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS memberships (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL REFERENCES tenants(id),
  user_id UUID NOT NULL REFERENCES users(id),
  role TEXT NOT NULL,
  UNIQUE (tenant_id, user_id)
);

CREATE TABLE IF NOT EXISTS projects (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL REFERENCES tenants(id),
  name TEXT NOT NULL,
  status TEXT NOT NULL,
  execution_mode TEXT NOT NULL CHECK (execution_mode IN ('GUIDED', 'AUTONOMOUS')),
  project_version INT NOT NULL DEFAULT 1,
  source_scope JSONB NOT NULL DEFAULT '{}',
  target_scope JSONB NOT NULL DEFAULT '{}',
  account_ref TEXT NOT NULL DEFAULT '',
  account_id BIGINT NOT NULL DEFAULT 0,
  created_by UUID,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS project_vms (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  source_vm_id TEXT NOT NULL,
  target_vsi_id TEXT,
  lifecycle_state TEXT NOT NULL DEFAULT 'SELECTED'
);

CREATE TABLE IF NOT EXISTS stages (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  stage_type TEXT NOT NULL,
  state TEXT NOT NULL,
  state_version INT NOT NULL DEFAULT 1,
  current_execution_id UUID,
  accepted_output_artifact_id UUID,
  accepted_input_artifact_id UUID,
  latest_input_artifact_id UUID,
  pause_reason TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (project_id, stage_type)
);

CREATE TABLE IF NOT EXISTS artifacts (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  kind TEXT NOT NULL,
  version INT NOT NULL,
  content_type TEXT NOT NULL DEFAULT 'application/json',
  sha256 TEXT NOT NULL,
  schema_name TEXT NOT NULL,
  payload_json JSONB,
  payload_bytes BYTEA,
  sensitivity TEXT NOT NULL DEFAULT 'normal',
  origin TEXT NOT NULL DEFAULT 'SYSTEM',
  parent_artifact_id UUID,
  created_by_execution_id UUID,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (project_id, kind, version)
);

CREATE TABLE IF NOT EXISTS agent_executions (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  stage_id UUID NOT NULL REFERENCES stages(id),
  agent_id TEXT NOT NULL,
  workflow_type TEXT NOT NULL DEFAULT 'STAGE',
  attempt_no INT NOT NULL,
  state TEXT NOT NULL,
  trigger TEXT NOT NULL,
  outcome TEXT,
  output_schema TEXT,
  blockers JSONB NOT NULL DEFAULT '[]',
  warnings JSONB NOT NULL DEFAULT '[]',
  summary TEXT,
  failure_category TEXT,
  validation_verdict TEXT,
  input_refs JSONB NOT NULL DEFAULT '{}',
  output_artifact_id UUID,
  output_sha256 TEXT,
  error JSONB,
  supersedes_execution_id UUID,
  task_id UUID,
  fencing_token BIGINT NOT NULL DEFAULT 1,
  started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at TIMESTAMPTZ,
  UNIQUE (stage_id, attempt_no)
);

CREATE UNIQUE INDEX IF NOT EXISTS agent_executions_one_running
  ON agent_executions (stage_id) WHERE state = 'RUNNING';

CREATE TABLE IF NOT EXISTS handoffs (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  from_stage TEXT NOT NULL,
  to_stage TEXT NOT NULL,
  source_execution_id UUID NOT NULL,
  artifact_id UUID NOT NULL,
  version INT NOT NULL,
  sha256 TEXT NOT NULL,
  contract_schema TEXT NOT NULL,
  validation_status TEXT NOT NULL DEFAULT 'ACCEPTED',
  stage_approval_id UUID,
  status TEXT NOT NULL DEFAULT 'ACTIVE',
  superseded_by_handoff_id UUID,
  selections JSONB,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS handoffs_one_active
  ON handoffs (project_id, from_stage, to_stage) WHERE status = 'ACTIVE';

CREATE TABLE IF NOT EXISTS approvals (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  approval_type TEXT NOT NULL,
  action TEXT,
  resource_scope JSONB NOT NULL DEFAULT '{}',
  payload_version INT NOT NULL,
  payload_sha256 TEXT NOT NULL,
  approver_user_id UUID NOT NULL,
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

CREATE TABLE IF NOT EXISTS stage_decisions (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  stage_id UUID NOT NULL,
  execution_id UUID NOT NULL,
  kind TEXT NOT NULL,
  code TEXT NOT NULL,
  prompt TEXT NOT NULL,
  answer_schema JSONB NOT NULL DEFAULT '{}',
  resolvable_by TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'OPEN',
  answer_artifact_id UUID,
  answered_by UUID,
  answered_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS tool_invocations (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  execution_id UUID NOT NULL,
  agent_id TEXT NOT NULL,
  tool_name TEXT NOT NULL,
  profile TEXT NOT NULL,
  status TEXT NOT NULL,
  payload_sha256 TEXT NOT NULL DEFAULT '',
  payload_ref TEXT,
  result_ref TEXT,
  error_code TEXT,
  duration_ms INT NOT NULL DEFAULT 0,
  started_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS audit_events (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  event_type TEXT NOT NULL,
  actor_id TEXT NOT NULL DEFAULT '',
  payload JSONB NOT NULL DEFAULT '{}',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS engineering_escalations (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  source_stage TEXT NOT NULL,
  affected_resource_ids JSONB NOT NULL DEFAULT '[]',
  category TEXT NOT NULL,
  description TEXT NOT NULL,
  evidence_refs JSONB NOT NULL DEFAULT '[]',
  assigned_engineering_role TEXT NOT NULL DEFAULT 'Engineer',
  status TEXT NOT NULL DEFAULT 'OPEN',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS tasks (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  stage_id UUID,
  state TEXT NOT NULL,
  lease_owner TEXT,
  lease_expires_at TIMESTAMPTZ,
  fencing_token BIGINT NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS task_attempts (
  id UUID PRIMARY KEY,
  task_id UUID NOT NULL REFERENCES tasks(id),
  attempt_no INT NOT NULL,
  state TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (task_id, attempt_no)
);

-- RLS helpers (application sets app.tenant_id).
ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE projects ENABLE ROW LEVEL SECURITY;
ALTER TABLE project_vms ENABLE ROW LEVEL SECURITY;
ALTER TABLE stages ENABLE ROW LEVEL SECURITY;
ALTER TABLE artifacts ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_executions ENABLE ROW LEVEL SECURITY;
ALTER TABLE handoffs ENABLE ROW LEVEL SECURITY;
ALTER TABLE approvals ENABLE ROW LEVEL SECURITY;
ALTER TABLE stage_validations ENABLE ROW LEVEL SECURITY;
ALTER TABLE stage_decisions ENABLE ROW LEVEL SECURITY;
ALTER TABLE tool_invocations ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE engineering_escalations ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_projects ON projects
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_stages ON stages
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_artifacts ON artifacts
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_executions ON agent_executions
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_handoffs ON handoffs
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_approvals ON approvals
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_validations ON stage_validations
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_decisions ON stage_decisions
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_tools ON tool_invocations
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_audit ON audit_events
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_escalations ON engineering_escalations
  USING (tenant_id::text = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation_vms ON project_vms
  USING (tenant_id::text = current_setting('app.tenant_id', true));
