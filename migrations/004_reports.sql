-- Phase 1 immutable project report snapshots (Task 11 / Workstream J).

CREATE TABLE IF NOT EXISTS report_snapshots (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  project_version INT NOT NULL DEFAULT 1,
  snapshot_json JSONB NOT NULL,
  created_by TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS report_versions (
  id UUID PRIMARY KEY,
  tenant_id UUID NOT NULL,
  project_id UUID NOT NULL REFERENCES projects(id),
  snapshot_id UUID NOT NULL REFERENCES report_snapshots(id),
  format TEXT NOT NULL CHECK (format IN ('JSON', 'PDF')),
  artifact_id UUID,
  sha256 TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('SUCCEEDED', 'FAILED')),
  error_message TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS report_snapshots_project_idx ON report_snapshots (tenant_id, project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS report_versions_snapshot_idx ON report_versions (snapshot_id);
