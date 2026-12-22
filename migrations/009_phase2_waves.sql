-- Phase 2 Task 12: wave plans, waves, wave_vms, configurable concurrency, and completed-VM locking.

ALTER TABLE projects
  ADD COLUMN IF NOT EXISTS concurrency INT NOT NULL DEFAULT 1,
  ADD COLUMN IF NOT EXISTS approved_wave_plan_id UUID,
  ADD COLUMN IF NOT EXISTS wave_inputs JSONB NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE project_vms
  ADD COLUMN IF NOT EXISTS wave_id UUID;

CREATE TABLE IF NOT EXISTS wave_plans (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  plan_version INT NOT NULL,
  artifact_id UUID NOT NULL REFERENCES artifacts(id),
  sha256 TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'PENDING_APPROVAL',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (project_id, plan_version)
);

CREATE TABLE IF NOT EXISTS waves (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  wave_plan_id UUID NOT NULL REFERENCES wave_plans(id),
  name TEXT NOT NULL,
  sequence INT NOT NULL,
  state TEXT NOT NULL DEFAULT 'PLANNED',
  window_start TIMESTAMPTZ,
  window_end TIMESTAMPTZ,
  concurrency INT NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (wave_plan_id, sequence)
);

CREATE TABLE IF NOT EXISTS wave_vms (
  wave_id UUID NOT NULL REFERENCES waves(id),
  project_vm_id UUID NOT NULL REFERENCES project_vms(id),
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  source_vm_id TEXT NOT NULL,
  membership_status TEXT NOT NULL DEFAULT 'PLANNED',
  PRIMARY KEY (wave_id, project_vm_id)
);

CREATE INDEX IF NOT EXISTS wave_plans_project_idx ON wave_plans (tenant_id, project_id, plan_version DESC);
CREATE INDEX IF NOT EXISTS waves_plan_idx ON waves (tenant_id, project_id, wave_plan_id, sequence ASC);
CREATE INDEX IF NOT EXISTS wave_vms_project_idx ON wave_vms (tenant_id, project_id, source_vm_id);
