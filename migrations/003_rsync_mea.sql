-- Phase 1 Rsync / Echo MEA state (Tasks 9–10).

ALTER TABLE project_vms
  ADD COLUMN IF NOT EXISTS rsync_workload_id TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS rsync_stage TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS rsync_status TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS rsync_cutover_confirmed BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN IF NOT EXISTS monitoring_status TEXT NOT NULL DEFAULT 'UNKNOWN',
  ADD COLUMN IF NOT EXISTS readiness TEXT NOT NULL DEFAULT 'NOT_STARTED',
  ADD COLUMN IF NOT EXISTS last_diagnosis_ref TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS readiness_report_ref TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS migration_records (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  source_vm_id TEXT NOT NULL,
  target_vsi_id TEXT NOT NULL DEFAULT '',
  rsync_workload_id TEXT NOT NULL DEFAULT '',
  current_stage TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'PENDING',
  rsync_cutover_confirmed BOOLEAN NOT NULL DEFAULT FALSE,
  monitoring_status TEXT NOT NULL DEFAULT 'UNKNOWN',
  readiness TEXT NOT NULL DEFAULT 'NOT_STARTED',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (project_id, source_vm_id)
);

CREATE TABLE IF NOT EXISTS migration_attempts (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  migration_record_id UUID NOT NULL REFERENCES migration_records(id),
  attempt_no INT NOT NULL,
  stage TEXT NOT NULL,
  action TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  payload_sha256 TEXT NOT NULL DEFAULT '',
  request_artifact_id UUID,
  result_artifact_id UUID,
  diagnosis_artifact_id UUID,
  error_message TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (migration_record_id, attempt_no, stage)
);

CREATE TABLE IF NOT EXISTS migration_observations (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  migration_record_id UUID NOT NULL REFERENCES migration_records(id),
  normalized_status TEXT NOT NULL,
  monitoring_status TEXT NOT NULL DEFAULT 'HEALTHY',
  stage TEXT NOT NULL DEFAULT '',
  raw_json JSONB NOT NULL DEFAULT '{}',
  conflict BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS migration_records_project_idx ON migration_records (tenant_id, project_id);
CREATE INDEX IF NOT EXISTS migration_attempts_record_idx ON migration_attempts (migration_record_id);
CREATE INDEX IF NOT EXISTS migration_observations_record_idx ON migration_observations (migration_record_id, created_at DESC);
