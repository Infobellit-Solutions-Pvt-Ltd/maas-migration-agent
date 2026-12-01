package models

import (
	"encoding/json"
	"time"
)

type HostOSType string

const (
	HostOSLinux   HostOSType = "linux"
	HostOSWindows HostOSType = "windows"
)

type HostDiscoveryStatus string

const (
	HostDiscoveryPending    HostDiscoveryStatus = "pending"
	HostDiscoveryDiscovered HostDiscoveryStatus = "discovered"
	HostDiscoveryFailed     HostDiscoveryStatus = "failed"
)

// Host represents a server's configuration and last observed inventory.
// Source/target roles belong to migrations, not to this record.
type Host struct {
	ID                  string
	DisplayName         string
	RMMFriendlyName     *string
	ManagementIP        *string
	DNSName             *string
	SystemName          *string
	OSType              *HostOSType
	OSVendor            *string
	OSRelease           *string
	Architecture        *string
	AccessUsername      *string
	SSHPort             int
	CredentialSecretRef *string
	DiscoveryStatus     HostDiscoveryStatus
	RMMHostState        *string
	Inventory           json.RawMessage
	LastObservedAt      *time.Time
	ArchivedAt          *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type CreateHost struct {
	ID                  string
	DisplayName         string
	ManagementIP        *string
	RMMFriendlyName     *string
	OSType              *HostOSType
	AccessUsername      *string
	SSHPort             *int
	CredentialSecretRef *string
}

// UpdateHostDiscovery replaces all observed fields on successful discovery.
// Nil observed fields clear previous values; omitted inventory becomes {}.
// Pending and failed results change only DiscoveryStatus and ignore observations.
type UpdateHostDiscovery struct {
	DiscoveryStatus HostDiscoveryStatus
	RMMFriendlyName *string
	DNSName         *string
	SystemName      *string
	OSType          *HostOSType
	OSVendor        *string
	OSRelease       *string
	Architecture    *string
	RMMHostState    *string
	Inventory       json.RawMessage
	LastObservedAt  *time.Time
}
