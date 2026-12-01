package models

import "time"

// ClassicServer is a Classic virtual or bare metal server; nil scalar fields mean unavailable.
type ClassicServer struct {
	ID               *int          `json:"id"`
	Type             string        `json:"type"`
	PhysicalCPUCores *uint         `json:"physical_cpu_cores"`
	HardwareState    string        `json:"hardware_state,omitempty"`
	Name             *string       `json:"name"`
	FQDN             *string       `json:"fqdn"`
	PublicIP         *string       `json:"public_ip"`
	PrivateIP        *string       `json:"private_ip"`
	VCPU             *int          `json:"vcpu"`
	MemoryMB         *int          `json:"memory_mb"`
	StorageGB        *float64      `json:"storage_gb"`
	Disks            []ClassicDisk `json:"disks"`
	Status           string        `json:"status"`
	PowerState       string        `json:"power_state"`
}

// ClassicDisk describes an attached virtual disk or physical drive.
// Virtual CD-ROM and metadata disks are excluded.
type ClassicDisk struct {
	ID         *int     `json:"id"`
	Device     *string  `json:"device"`
	CapacityGB *float64 `json:"capacity_gb"`
}

// ClassicInventoryPage is an offset-based inventory page; NextOffset is nil at the end.
type ClassicInventoryPage struct {
	InventoryPageID string          `json:"inventory_page_id"`
	FetchedAt       time.Time       `json:"fetched_at"`
	Servers         []ClassicServer `json:"servers"`
	Limit           int             `json:"limit"`
	Offset          int             `json:"offset"`
	NextOffset      *int            `json:"next_offset"`
}
