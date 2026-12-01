package models

import "time"

// ApplicationKeys contains internal startup secrets, never an API response.
// Do not log individual fields or export this table to unprotected backups.
type ApplicationKeys struct {
	JWTSigningKey           []byte    `json:"-"`
	CredentialEncryptionKey []byte    `json:"-"`
	CreatedAt               time.Time `json:"-"`
}

func (ApplicationKeys) String() string   { return "application security keys [redacted]" }
func (ApplicationKeys) GoString() string { return "application security keys [redacted]" }
