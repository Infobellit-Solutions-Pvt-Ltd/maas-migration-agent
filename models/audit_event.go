package models

import (
	"encoding/json"
	"time"
)

// AuditEvent is an immutable record of an action. Entity references are
// descriptive and need not identify a record that still exists.
type AuditEvent struct {
	ID            string
	ActorSubject  string
	Action        string
	EntityType    string
	EntityID      string
	MigrationID   *string
	CorrelationID *string
	Details       json.RawMessage
	RecordedAt    time.Time
}

// AppendAuditEvent contains caller-sanitized details. PostgreSQL supplies the
// recorded timestamp; this store does not audit other operations automatically.
type AppendAuditEvent struct {
	ID            string
	ActorSubject  string
	Action        string
	EntityType    string
	EntityID      string
	MigrationID   *string
	CorrelationID *string
	Details       json.RawMessage
}

// ListAuditEvents combines supplied filters with AND. Nil omits a filter.
// Limit defaults to 50 and cannot exceed 100; Offset must be nonnegative.
type ListAuditEvents struct {
	ActorSubject  *string
	Action        *string
	EntityType    *string
	EntityID      *string
	MigrationID   *string
	CorrelationID *string
	Limit         int
	Offset        int
}
