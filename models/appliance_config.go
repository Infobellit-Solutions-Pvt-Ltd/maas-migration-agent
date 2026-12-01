package models

import "time"

// RegistrationStatus describes the appliance's registration with MLS.
type RegistrationStatus string

const (
	RegistrationPending    RegistrationStatus = "pending"
	RegistrationRegistered RegistrationStatus = "registered"
	RegistrationRejected   RegistrationStatus = "rejected"
)

// ApplianceConfig is the single configuration record for this appliance.
// IdentitySecretRef identifies protected authentication material, not its value.
type ApplianceConfig struct {
	ID                 string
	SingletonKey       int16
	MLSDeploymentRef   *string
	IBMInstanceID      *string
	MLSEndpoint        string
	IdentitySecretRef  *string
	RegistrationStatus RegistrationStatus
	RegisteredAt       *time.Time
	LastMLSContactAt   *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// CreateApplianceConfig supplies the identity and connection configuration.
// The caller generates ID; PostgreSQL supplies the initial status and timestamps.
type CreateApplianceConfig struct {
	ID                string
	MLSDeploymentRef  *string
	IBMInstanceID     *string
	MLSEndpoint       string
	IdentitySecretRef *string
}

// UpdateApplianceRegistration replaces the registration fields. Nil timestamps
// clear their stored values. The caller decides transitions and timestamp values.
type UpdateApplianceRegistration struct {
	RegistrationStatus RegistrationStatus
	RegisteredAt       *time.Time
	LastMLSContactAt   *time.Time
}
