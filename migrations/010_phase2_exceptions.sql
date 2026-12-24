-- Phase 2 Tasks 13-14: exceptions inbox table and Classic landing-zone apply tracking.

ALTER TABLE projects
  ADD COLUMN IF NOT EXISTS landing_zone_applied BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN IF NOT EXISTS landing_zone_vpc_id TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS exceptions (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  wave_id UUID,
  source_vm_id TEXT NOT NULL DEFAULT '',
  check_or_stage TEXT NOT NULL,
  responsible_stage TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'OPEN',
  summary TEXT NOT NULL DEFAULT '',
  available_action TEXT NOT NULL DEFAULT 'route',
  evidence_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS exceptions_project_idx ON exceptions (tenant_id, project_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS exceptions_vm_idx ON exceptions (tenant_id, project_id, source_vm_id);
