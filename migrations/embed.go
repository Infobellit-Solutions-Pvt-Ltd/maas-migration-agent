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
