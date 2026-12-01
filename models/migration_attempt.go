package models

import (
	"encoding/json"
	"time"
)

type MigrationAttemptKind string

const (
	MigrationAttemptSubmit    MigrationAttemptKind = "submit"
	MigrationAttemptCancel    MigrationAttemptKind = "cancel"
	MigrationAttemptReconcile MigrationAttemptKind = "reconcile"
)

type MigrationAttemptOutcome string

const (
	MigrationAttemptPending   MigrationAttemptOutcome = "pending"
	MigrationAttemptAccepted  MigrationAttemptOutcome = "accepted"
	MigrationAttemptSucceeded MigrationAttemptOutcome = "succeeded"
	MigrationAttemptFailed    MigrationAttemptOutcome = "failed"
	MigrationAttemptUnknown   MigrationAttemptOutcome = "unknown"
)

// MigrationAttempt records a single submission, cancellation, or reconciliation
// attempt. CommandSnapshot and FailureDetails must be sanitized by the caller.
type MigrationAttempt struct {
	ID              string
	MigrationID     string
	AttemptNumber   int
	Kind            MigrationAttemptKind
	CommandSnapshot json.RawMessage
	ExternalJobID   *string
	TransportStatus *int
	Outcome         MigrationAttemptOutcome
	StartedAt       time.Time
	FinishedAt      *time.Time
	FailureCode     *string
	FailureDetails  json.RawMessage
}

// CreateMigrationAttempt supplies the identity, parent, kind, and already
// sanitized command snapshot. The store assigns a number within the migration.
type CreateMigrationAttempt struct {
	ID              string
	MigrationID     string
	Kind            MigrationAttemptKind
	CommandSnapshot json.RawMessage
}

type ListMigrationAttempts struct {
	Limit  int
	Offset int
}

// UpdateMigrationAttemptOutcome replaces outcome fields if ExpectedOutcome still
// matches. Nil fields clear stored values, including optional FailureDetails.
// Transition policy and timestamp selection belong to the service/worker layer.
type UpdateMigrationAttemptOutcome struct {
	ExpectedOutcome MigrationAttemptOutcome
	Outcome         MigrationAttemptOutcome
	ExternalJobID   *string
	TransportStatus *int
	FinishedAt      *time.Time
	FailureCode     *string
	FailureDetails  json.RawMessage
}
