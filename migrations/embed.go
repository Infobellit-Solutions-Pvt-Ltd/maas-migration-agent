// Package migrations embeds Orchestrator PostgreSQL schema files.
package migrations

import _ "embed"

// SQL is the orchestration schema applied at process start.
//
//go:embed 001_orchestration.sql
var SQL string

// SQLRBAC is the roles and escalation schema applied after 001_orchestration.
//
//go:embed 002_rbac_escalation.sql
var SQLRBAC string

// SQLRsync is Rsync/Echo MEA tables and project_vms denorm columns.
//
//go:embed 003_rsync_mea.sql
var SQLRsync string

// SQLReports is immutable project report snapshot tables.
//
//go:embed 004_reports.sql
var SQLReports string

// SQLReportsCreatedByText widens report_snapshots.created_by to TEXT.
//
//go:embed 005_reports_created_by_text.sql
var SQLReportsCreatedByText string

// SQLNotificationOutbox is the Teams notification delivery outbox.
//
//go:embed 006_notification_outbox.sql
var SQLNotificationOutbox string

// SQLUnifiedAgentWorkflow makes agent-stage tables compatible with the orchestrator database.
//
//go:embed 007_unified_agent_workflow.sql
var SQLUnifiedAgentWorkflow string

// SQLPhase2HyperVPilot adds Phase 2 migration_path, VM selection, Hyper-V fields, and recovery_outcomes.
//
//go:embed 008_phase2_hyperv_pilot.sql
var SQLPhase2HyperVPilot string

// SQLPhase2Waves adds wave_plans, waves, wave_vms, concurrency, and LOCKED_COMPLETED support.
//
//go:embed 009_phase2_waves.sql
var SQLPhase2Waves string

// SQLPhase2Exceptions adds the exceptions table and landing-zone apply tracking.
//
//go:embed 010_phase2_exceptions.sql
var SQLPhase2Exceptions string

// SQLRsyncEchoV12 adds Echo v1.2 endpoints, sync_options, warnings, failure_reason, and progress columns.
//
//go:embed 011_rsync_echo_v12.sql
var SQLRsyncEchoV12 string
