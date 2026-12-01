package models

import "time"

// RMMConnectionStatus describes the result of checking the local RMM.
type RMMConnectionStatus string

const (
	RMMConnectionUnknown      RMMConnectionStatus = "unknown"
	RMMConnectionReachable    RMMConnectionStatus = "reachable"
	RMMConnectionUnreachable  RMMConnectionStatus = "unreachable"
	RMMConnectionUnauthorized RMMConnectionStatus = "unauthorized"
)

// RMMConfig is the singleton connection configuration for the local RMM.
// CredentialSecretRef identifies protected credentials, not their values.
type RMMConfig struct {
	ID                  int16
	Endpoint            string
	Username            string
	CredentialSecretRef string
	SoftwareVersion     *string
	APIVersion          *string
	ConnectionStatus    RMMConnectionStatus
	LastCheckedAt       *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// CreateRMMConfig supplies connection settings. PostgreSQL supplies the
// singleton ID, initial unknown status, and creation/update timestamps.
type CreateRMMConfig struct {
	Endpoint            string
	Username            string
	CredentialSecretRef string
}

// UpdateRMMConnectionCheck records caller-supplied check results. LastCheckedAt
// is required; nil versions preserve the previously recorded values.
type UpdateRMMConnectionCheck struct {
	ConnectionStatus RMMConnectionStatus
	LastCheckedAt    time.Time
	SoftwareVersion  *string
	APIVersion       *string
}
