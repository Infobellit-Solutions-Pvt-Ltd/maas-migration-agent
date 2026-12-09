-- Roles and engineer referral for unsupported stage outcomes.

CREATE TABLE IF NOT EXISTS engineering_escalations (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL REFERENCES projects (id),
    source_stage TEXT NOT NULL,
    affected_resource_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    category TEXT NOT NULL,
    description TEXT NOT NULL,
    reason TEXT NOT NULL,
    evidence_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
    proposed_resolution TEXT,
    assigned_engineering_role TEXT NOT NULL,
    status TEXT NOT NULL,
    engineer_decision TEXT,
    resolution_artifact_ref UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS engineering_escalations_tenant_project
    ON engineering_escalations (tenant_id, project_id);
