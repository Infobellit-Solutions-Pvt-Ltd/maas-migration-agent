package models

import (
	"encoding/json"
	"time"
)

type MigrationTargetMode string

const (
	MigrationTargetExisting      MigrationTargetMode = "existing"
	MigrationTargetAutoprovision MigrationTargetMode = "autoprovision"
)

type MigrationStatus string

const (
	MigrationQueued          MigrationStatus = "queued"
	MigrationSubmitting      MigrationStatus = "submitting"
	MigrationRunning         MigrationStatus = "running"
	MigrationCancelRequested MigrationStatus = "cancel_requested"
	MigrationSucceeded       MigrationStatus = "succeeded"
	MigrationFailed          MigrationStatus = "failed"
	MigrationCancelled       MigrationStatus = "cancelled"
	MigrationUnknown         MigrationStatus = "unknown"
)

// Migration is a direct-sync request and its persisted execution metadata.
// Progress is transfer progress, not proof of overall command completion.
type Migration struct {
	ID                      string
	RequestKey              string
	RequestHash             string
	Name                    string
	SourceHostID            string
	TargetHostID            *string
	TargetMode              MigrationTargetMode
	CloudConnectionID       *string
	TargetConfiguration     json.RawMessage
	SyncOptions             json.RawMessage
	Status                  MigrationStatus
	Checkpoint              *string
	TransferProgressPercent *float64
	RequestedBy             string
	CancelRequestedAt       *time.Time
	NextRunAt               *time.Time
	LeaseOwner              *string
	LeaseExpiresAt          *time.Time
	StartedAt               *time.Time
	FinishedAt              *time.Time
	FailureCode             *string
	FailureMessage          *string
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

// CreateMigration accepts a caller-generated UUID and SHA-256 request hash.
// The service layer is responsible for computing the hash from request content.
type CreateMigration struct {
	ID                  string
	RequestKey          string
	RequestHash         string
	Name                string
	SourceHostID        string
	TargetHostID        *string
	TargetMode          MigrationTargetMode
	CloudConnectionID   *string
	TargetConfiguration json.RawMessage
	SyncOptions         json.RawMessage
	RequestedBy         string
}

type ListMigrations struct {
	Status *MigrationStatus
	Limit  int
	Offset int
}

// UpdateMigrationExecution replaces execution metadata only when ExpectedStatus
// still matches the record. Nil optional fields clear their previous values.
// Status transitions and timestamp selection are service/worker responsibilities.
type UpdateMigrationExecution struct {
	ExpectedStatus          MigrationStatus
	Status                  MigrationStatus
	Checkpoint              *string
	TransferProgressPercent *float64
	CancelRequestedAt       *time.Time
	NextRunAt               *time.Time
	StartedAt               *time.Time
	FinishedAt              *time.Time
	FailureCode             *string
	FailureMessage          *string
}
