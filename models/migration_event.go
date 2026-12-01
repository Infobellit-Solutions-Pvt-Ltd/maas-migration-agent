package models

import (
	"encoding/json"
	"time"
)

// MigrationEvent is an append-only observation from a migration attempt.
// Vendor status and transfer progress do not determine execution state here.
type MigrationEvent struct {
	ID                      string
	MigrationAttemptID      string
	SequenceNumber          int64
	EventType               string
	VendorMessageID         *string
	VendorStatus            *string
	Checkpoint              *string
	TransferProgressPercent *float64
	Message                 *string
	Payload                 json.RawMessage
	RecordedAt              time.Time
}

// AppendMigrationEvent supplies caller-sanitized message/payload data. The store
// assigns SequenceNumber and PostgreSQL supplies RecordedAt.
type AppendMigrationEvent struct {
	ID                      string
	MigrationAttemptID      string
	EventType               string
	VendorMessageID         *string
	VendorStatus            *string
	Checkpoint              *string
	TransferProgressPercent *float64
	Message                 *string
	Payload                 json.RawMessage
}

// ListMigrationEvents reads the next batch strictly after AfterSequence.
// Zero starts at the beginning. A zero Limit defaults to 50; the maximum is 100.
type ListMigrationEvents struct {
	AfterSequence int64
	Limit         int
}
