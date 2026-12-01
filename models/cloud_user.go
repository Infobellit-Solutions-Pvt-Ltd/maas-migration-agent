package models

import "time"

type CloudUserRegistrationStatus string

const (
	CloudUserPending    CloudUserRegistrationStatus = "pending"
	CloudUserRegistered CloudUserRegistrationStatus = "registered"
	CloudUserFailed     CloudUserRegistrationStatus = "failed"
)

// CloudUser is IBM cloud-user metadata. It never contains plaintext credentials
// or ciphertext. Region is stored in cloud_connections.configuration.region.
type CloudUser struct {
	ID                 string
	Name               string
	Provider           string
	Region             string
	RMMFriendlyName    *string
	RegistrationStatus CloudUserRegistrationStatus
	LastVerifiedAt     *time.Time
	ArchivedAt         *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
	HasAPIKey          bool
}

type CreateCloudUser struct {
	ID     string
	Name   string
	Region string
	APIKey string `json:"-"`
}

// UpdateCloudUser replaces name and region. A nil APIKey preserves the stored
// credential; a non-nil APIKey replaces it and must not be blank.
type UpdateCloudUser struct {
	Name   string
	Region string
	APIKey *string `json:"-"`
}

// UpdateCloudUserRegistration replaces registration fields. Nil optional fields
// clear their stored values. The caller decides the outcome and timestamp.
type UpdateCloudUserRegistration struct {
	RegistrationStatus CloudUserRegistrationStatus
	RMMFriendlyName    *string
	LastVerifiedAt     *time.Time
}
