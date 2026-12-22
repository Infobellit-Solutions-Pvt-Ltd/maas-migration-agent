-- Phase 2 Task 11: dual migration_path, VM selection, Hyper-V pilot state, and recovery_outcomes.

ALTER TABLE projects
  ADD COLUMN IF NOT EXISTS migration_path TEXT NOT NULL DEFAULT 'CLASSIC_TO_VPC',
  ADD COLUMN IF NOT EXISTS collection_mode TEXT NOT NULL DEFAULT 'LIVE',
  ADD COLUMN IF NOT EXISTS selected_vm_ids JSONB NOT NULL DEFAULT '[]';

ALTER TABLE project_vms
  ADD COLUMN IF NOT EXISTS selected BOOLEAN NOT NULL DEFAULT TRUE,
  ADD COLUMN IF NOT EXISTS mapping_readiness TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS target_hyperv_vm_id TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS recovery_outcome_ref TEXT NOT NULL DEFAULT '';

ALTER TABLE migration_records
  ADD COLUMN IF NOT EXISTS starwind_job_id TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS migration_path TEXT NOT NULL DEFAULT 'CLASSIC_TO_VPC';

CREATE TABLE IF NOT EXISTS recovery_outcomes (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  project_vm_id UUID NOT NULL REFERENCES project_vms(id),
  source_vm_id TEXT NOT NULL,
  artifact_id UUID NOT NULL REFERENCES artifacts(id),
  final_status TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS recovery_outcomes_project_vm_idx
  ON recovery_outcomes (tenant_id, project_id, source_vm_id, created_at DESC);
