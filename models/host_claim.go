package models

import "time"

type HostClaimRole string

const (
	HostClaimSource HostClaimRole = "source"
	HostClaimTarget HostClaimRole = "target"
)

// HostClaim records exclusive use of a host by a migration. Released claims
// remain as history; claims have no automatic expiry or worker lease.
type HostClaim struct {
	ID          string
	HostID      string
	MigrationID string
	Role        HostClaimRole
	ClaimedAt   time.Time
	ReleasedAt  *time.Time
}

// AcquireHostClaims derives hosts/roles from MigrationID. TargetClaimID is
// required exactly when a target is attached. Supplied IDs are used only for
// new claims; matching active claims retain their existing identities.
type AcquireHostClaims struct {
	MigrationID   string
	SourceClaimID string
	TargetClaimID *string
}

type ListHostClaims struct {
	ActiveOnly bool
	Limit      int
	Offset     int
}
