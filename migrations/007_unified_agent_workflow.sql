-- Additive compatibility so agent-stage workflow tables share the
-- Main Orchestrator database. Existing rows are preserved.
-- The legacy Agents API database is not modified or deleted by this migration.

ALTER TABLE projects ALTER COLUMN account_ref TYPE TEXT USING account_ref::text;
ALTER TABLE projects ADD COLUMN IF NOT EXISTS account_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE projects ALTER COLUMN created_by DROP NOT NULL;
ALTER TABLE projects DROP CONSTRAINT IF EXISTS projects_tenant_id_key;

ALTER TABLE stages ADD COLUMN IF NOT EXISTS accepted_input_artifact_id UUID;
ALTER TABLE stages ADD COLUMN IF NOT EXISTS latest_input_artifact_id UUID;
ALTER TABLE stages ADD COLUMN IF NOT EXISTS pause_reason TEXT;
ALTER TABLE stages ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE stages ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

ALTER TABLE agent_executions ADD COLUMN IF NOT EXISTS supersedes_execution_id UUID;
ALTER TABLE agent_executions ADD COLUMN IF NOT EXISTS task_id UUID;

ALTER TABLE handoffs ADD COLUMN IF NOT EXISTS version INT;
ALTER TABLE handoffs ADD COLUMN IF NOT EXISTS sha256 TEXT;
ALTER TABLE handoffs ADD COLUMN IF NOT EXISTS superseded_by_handoff_id UUID;
ALTER TABLE handoffs ALTER COLUMN artifact_version DROP NOT NULL;
ALTER TABLE handoffs ALTER COLUMN artifact_sha256 DROP NOT NULL;

UPDATE handoffs SET version = artifact_version WHERE version IS NULL;
UPDATE handoffs SET sha256 = artifact_sha256 WHERE sha256 IS NULL;

CREATE OR REPLACE FUNCTION sync_handoff_version_columns() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.artifact_version IS NULL THEN
        NEW.artifact_version := NEW.version;
    END IF;
    IF NEW.version IS NULL THEN
        NEW.version := NEW.artifact_version;
    END IF;
    IF NEW.artifact_sha256 IS NULL THEN
        NEW.artifact_sha256 := NEW.sha256;
    END IF;
    IF NEW.sha256 IS NULL THEN
        NEW.sha256 := NEW.artifact_sha256;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS handoffs_sync_version_columns ON handoffs;
CREATE TRIGGER handoffs_sync_version_columns
    BEFORE INSERT OR UPDATE ON handoffs
    FOR EACH ROW EXECUTE FUNCTION sync_handoff_version_columns();

ALTER TABLE approvals ALTER COLUMN artifact_id DROP NOT NULL;

ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS event_type TEXT;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS actor_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS payload JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE audit_events ALTER COLUMN actor DROP NOT NULL;
ALTER TABLE audit_events ALTER COLUMN action DROP NOT NULL;

UPDATE audit_events SET event_type = action WHERE event_type IS NULL;
UPDATE audit_events SET actor_id = actor WHERE actor_id = '' AND actor IS NOT NULL;
UPDATE audit_events SET payload = checksums WHERE checksums IS NOT NULL AND payload = '{}'::jsonb;

CREATE OR REPLACE FUNCTION sync_audit_event_columns() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.action IS NULL THEN
        NEW.action := COALESCE(NEW.event_type, 'EVENT');
    END IF;
    IF NEW.event_type IS NULL THEN
        NEW.event_type := NEW.action;
    END IF;
    IF NEW.actor IS NULL THEN
        NEW.actor := COALESCE(NULLIF(NEW.actor_id, ''), 'system');
    END IF;
    IF NEW.actor_id IS NULL OR NEW.actor_id = '' THEN
        NEW.actor_id := COALESCE(NEW.actor, '');
    END IF;
    IF (NEW.payload IS NULL OR NEW.payload = '{}'::jsonb) AND NEW.checksums IS NOT NULL THEN
        NEW.payload := NEW.checksums;
    END IF;
    IF NEW.checksums IS NULL AND NEW.payload IS NOT NULL THEN
        NEW.checksums := NEW.payload;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS audit_events_sync_columns ON audit_events;
CREATE TRIGGER audit_events_sync_columns
    BEFORE INSERT OR UPDATE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION sync_audit_event_columns();

ALTER TABLE engineering_escalations ALTER COLUMN reason SET DEFAULT '';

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
  UNIQUE (tenant_id, user_id, role)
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

CREATE TABLE IF NOT EXISTS notification_settings (
  id INT PRIMARY KEY CHECK (id = 1),
  enabled BOOLEAN NOT NULL DEFAULT false,
  console_base_url TEXT NOT NULL DEFAULT 'http://127.0.0.1:3000',
  event_filter TEXT NOT NULL DEFAULT ''
);

INSERT INTO notification_settings (id, enabled)
VALUES (1, false)
ON CONFLICT (id) DO NOTHING;

CREATE OR REPLACE FUNCTION notification_event_allowed(event_name TEXT) RETURNS boolean
LANGUAGE plpgsql AS $$
DECLARE
    cfg notification_settings%ROWTYPE;
BEGIN
    SELECT * INTO cfg FROM notification_settings WHERE id = 1;
    IF NOT FOUND OR NOT cfg.enabled THEN
        RETURN false;
    END IF;
    IF btrim(cfg.event_filter) = '' THEN
        RETURN true;
    END IF;
    RETURN event_name = ANY (string_to_array(replace(cfg.event_filter, ' ', ''), ','));
END;
$$;

CREATE OR REPLACE FUNCTION enqueue_lifecycle_notification(
    p_event TEXT,
    p_tenant UUID,
    p_project UUID,
    p_stage TEXT,
    p_execution UUID,
    p_attempt INT,
    p_escalation UUID,
    p_description TEXT,
    p_severity TEXT,
    p_action TEXT,
    p_associated JSONB
) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    p_name TEXT;
    p_key TEXT;
    base_url TEXT;
    payload JSONB;
BEGIN
    IF NOT notification_event_allowed(p_event) THEN
        RETURN;
    END IF;
    SELECT name INTO p_name FROM projects WHERE id = p_project;
    SELECT console_base_url INTO base_url FROM notification_settings WHERE id = 1;

    IF p_event = 'ENGINEER_DECISION_REQUIRED' THEN
        p_key := p_tenant::text || ':TEAMS_WORKFLOWS:' || p_event || ':' || p_escalation::text || ':OPEN';
    ELSIF p_event = 'MANUAL_INTERVENTION_REQUIRED' THEN
        p_key := p_tenant::text || ':TEAMS_WORKFLOWS:' || p_event || ':' || p_escalation::text || ':NEEDS_INFORMATION';
    ELSE
        p_key := p_tenant::text || ':TEAMS_WORKFLOWS:' || p_event || ':' || COALESCE(p_execution::text, '');
    END IF;

    payload := jsonb_build_object(
        'schema_version', 'maas-notification.v1',
        'event_type', p_event,
        'severity', p_severity,
        'tenant_id', p_tenant::text,
        'project_id', p_project::text,
        'project_name', COALESCE(p_name, ''),
        'stage', COALESCE(p_stage, ''),
        'execution_id', COALESCE(p_execution::text, ''),
        'attempt_no', COALESCE(p_attempt, 0),
        'escalation_id', COALESCE(p_escalation::text, ''),
        'description', COALESCE(p_description, ''),
        'error_summary', COALESCE(p_description, ''),
        'required_action', p_action,
        'investigation_url', CASE WHEN COALESCE(base_url, '') = '' THEN '' ELSE base_url || '/?project=' || p_project::text END,
        'occurred_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
    );
    IF p_associated IS NOT NULL THEN
        payload := payload || jsonb_build_object('associated_events', p_associated);
    END IF;

    INSERT INTO notification_outbox (
        id, tenant_id, project_id, stage_type, execution_id, escalation_id,
        event_type, severity, provider, idempotency_key, payload, status,
        attempt_count, next_attempt_at
    ) VALUES (
        gen_random_uuid(), p_tenant, p_project, NULLIF(p_stage, ''), p_execution, p_escalation,
        p_event, p_severity, 'TEAMS_WORKFLOWS', p_key, payload, 'PENDING',
        0, now()
    )
    ON CONFLICT (idempotency_key) DO NOTHING;
END;
$$;

CREATE OR REPLACE FUNCTION notify_stage_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    exec_id UUID;
    attempt INT;
    mode TEXT;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.state IS NOT DISTINCT FROM OLD.state
       AND NEW.current_execution_id IS NOT DISTINCT FROM OLD.current_execution_id THEN
        RETURN NEW;
    END IF;
    exec_id := NEW.current_execution_id;
    SELECT attempt_no INTO attempt FROM agent_executions WHERE id = exec_id;
    SELECT execution_mode INTO mode FROM projects WHERE id = NEW.project_id;

    IF NEW.state = 'FAILED' THEN
        PERFORM enqueue_lifecycle_notification(
            'STAGE_EXECUTION_FAILED', NEW.tenant_id, NEW.project_id, NEW.stage_type,
            exec_id, attempt, NULL, 'agent execution failed', 'high',
            'Inspect execution; fix inputs; operator Retry', NULL);
    ELSIF NEW.state = 'VALIDATION_FAILED' THEN
        PERFORM enqueue_lifecycle_notification(
            'VALIDATION_FAILED', NEW.tenant_id, NEW.project_id, NEW.stage_type,
            exec_id, attempt, NULL, 'stage validation failed', 'high',
            'Fix inputs/artifacts; Retry', NULL);
    ELSIF NEW.state = 'AWAITING_APPROVAL' AND mode = 'GUIDED' THEN
        PERFORM enqueue_lifecycle_notification(
            'GUIDED_APPROVAL_REQUIRED', NEW.tenant_id, NEW.project_id, NEW.stage_type,
            exec_id, attempt, NULL, 'guided stage approval required', 'medium',
            'Approve pinned artifact in MaaS', NULL);
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS stages_notify_transition ON stages;
CREATE TRIGGER stages_notify_transition
    AFTER INSERT OR UPDATE OF state, current_execution_id ON stages
    FOR EACH ROW EXECUTE FUNCTION notify_stage_transition();

CREATE OR REPLACE FUNCTION notify_escalation_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status = 'OPEN' THEN
        PERFORM enqueue_lifecycle_notification(
            'ENGINEER_DECISION_REQUIRED', NEW.tenant_id, NEW.project_id, NEW.source_stage,
            NULL, 0, NEW.id, COALESCE(NEW.description, NEW.reason), 'critical',
            'Engineer decision required in MaaS', '["ENGINEER_HANDOFF_CREATED"]'::jsonb);
    ELSIF NEW.status = 'NEEDS_INFORMATION'
          AND (TG_OP = 'INSERT' OR OLD.status IS DISTINCT FROM NEW.status) THEN
        PERFORM enqueue_lifecycle_notification(
            'MANUAL_INTERVENTION_REQUIRED', NEW.tenant_id, NEW.project_id, NEW.source_stage,
            NULL, 0, NEW.id, 'engineer requested more information', 'high',
            'Provide requested information / intervene in MaaS', NULL);
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS escalations_notify_transition ON engineering_escalations;
CREATE TRIGGER escalations_notify_transition
    AFTER INSERT OR UPDATE OF status ON engineering_escalations
    FOR EACH ROW EXECUTE FUNCTION notify_escalation_transition();
