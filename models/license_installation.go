package models

import (
	"encoding/json"
	"time"
)

type LicenseApplicationStatus string

const (
	LicensePending  LicenseApplicationStatus = "pending"
	LicenseApplying LicenseApplicationStatus = "applying"
	LicenseApplied  LicenseApplicationStatus = "applied"
	LicenseVerified LicenseApplicationStatus = "verified"
	LicenseFailed   LicenseApplicationStatus = "failed"
)

// LicenseInstallation records license metadata, application results, and observed
// usage. IsCurrent alone does not authorize operations: the license service must
// also evaluate application status, expiry, and terms. PayloadSecretRef is a
// reference to protected license material, never the payload itself.
type LicenseInstallation struct {
	ID                 string
	MLSLicenseGrantRef string
	ExternalLicenseID  *string
	PayloadSecretRef   string
	PayloadChecksum    string
	ApplicationStatus  LicenseApplicationStatus
	IsCurrent          bool
	Terms              json.RawMessage
	ObservedUsage      json.RawMessage
	AppliedAt          *time.Time
	ExpiresAt          *time.Time
	LastVerifiedAt     *time.Time
	FailureCode        *string
	FailureMessage     *string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type CreateLicenseInstallation struct {
	ID                 string
	MLSLicenseGrantRef string
	ExternalLicenseID  *string
	PayloadSecretRef   string
	PayloadChecksum    string
	Terms              json.RawMessage
	ExpiresAt          *time.Time
}

// UpdateLicenseApplication replaces application result fields only when the
// expected status matches. Nil optional fields clear previous values. It does
// not alter license identity, terms, expiry, usage, or the current selection.
type UpdateLicenseApplication struct {
	ExpectedStatus    LicenseApplicationStatus
	ApplicationStatus LicenseApplicationStatus
	AppliedAt         *time.Time
	LastVerifiedAt    *time.Time
	FailureCode       *string
	FailureMessage    *string
}

type ListLicenseInstallations struct {
	Limit  int
	Offset int
}
