-- Immutable plan revisions, revision changes, approval impacts, and failure routes.

CREATE TABLE IF NOT EXISTS plan_revisions (
  revision_id TEXT PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  revision_number INT NOT NULL,
  parent_revision_id TEXT,
  changed_stage TEXT NOT NULL,
  change_type TEXT,
  reason TEXT NOT NULL,
  approval_status TEXT NOT NULL,
  superseded_revision_id TEXT,
  actor_id TEXT NOT NULL DEFAULT '',
  artifact_id UUID,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (project_id, revision_number)
);

CREATE TABLE IF NOT EXISTS plan_revision_changes (
  id UUID PRIMARY KEY,
  revision_id TEXT NOT NULL REFERENCES plan_revisions(revision_id),
  changed_stage TEXT NOT NULL,
  changed_entity_ids JSONB NOT NULL DEFAULT '[]',
  dependency_keys JSONB NOT NULL DEFAULT '[]',
  artifact_id UUID,
  artifact_sha256 TEXT,
  impacted_stages JSONB NOT NULL DEFAULT '[]'
);

CREATE TABLE IF NOT EXISTS approval_impacts (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  approval_id UUID,
  stage TEXT NOT NULL,
  dependency_keys JSONB NOT NULL DEFAULT '[]',
  status TEXT NOT NULL,
  invalidating_revision_id TEXT REFERENCES plan_revisions(revision_id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS failure_routes (
  id TEXT PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL,
  failure_id TEXT NOT NULL,
  source_stage TEXT,
  responsible_stage TEXT NOT NULL,
  affected_entity_ids JSONB NOT NULL DEFAULT '[]',
  finding_category TEXT,
  required_correction TEXT,
  human_input_required BOOLEAN NOT NULL DEFAULT TRUE,
  payload JSONB NOT NULL DEFAULT '{}',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE approvals ADD COLUMN IF NOT EXISTS stage TEXT;
ALTER TABLE approvals ADD COLUMN IF NOT EXISTS dependency_keys JSONB NOT NULL DEFAULT '[]';
ALTER TABLE approvals ADD COLUMN IF NOT EXISTS invalidating_revision_id TEXT;

CREATE INDEX IF NOT EXISTS plan_revisions_project_idx ON plan_revisions (project_id, revision_number);
CREATE INDEX IF NOT EXISTS approval_impacts_project_idx ON approval_impacts (project_id, stage, status);
CREATE INDEX IF NOT EXISTS failure_routes_project_idx ON failure_routes (project_id, created_at);
