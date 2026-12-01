package classic

import "strconv"

// HardwareDetails contains read-only observations, not operating-system verification.
// Access to network storage does not prove that a volume is attached or mounted.
type HardwareDetails struct {
	Domain                   string              `json:"domain,omitempty"`
	SerialNumber             string              `json:"serial_number,omitempty"`
	ManufacturerSerialNumber string              `json:"manufacturer_serial_number,omitempty"`
	MemoryCapacityGB         *int                `json:"memory_capacity_gb,omitempty"`
	MemoryModules            []HardwareComponent `json:"memory_modules,omitempty"`
	RAIDControllers          []HardwareComponent `json:"raid_controllers,omitempty"`
	NetworkInterfaces        []NetworkInterface  `json:"network_interfaces,omitempty"`
	OSReferenceCode          string              `json:"os_reference_code,omitempty"`
	AllowedNetworkStorageIDs []string            `json:"allowed_network_storage_ids,omitempty"`
}

// HardwareComponent retains model details and native reported capacities.
// Capacity and ModelCapacity have unspecified units; neither is assumed to be GB.
type HardwareComponent struct {
	ID            string   `json:"id"`
	ModelID       string   `json:"model_id,omitempty"`
	Model         string   `json:"model,omitempty"`
	Manufacturer  string   `json:"manufacturer,omitempty"`
	Version       string   `json:"version,omitempty"`
	Capacity      *float64 `json:"capacity,omitempty"`
	ModelCapacity *float64 `json:"model_capacity,omitempty"`
	RAIDMode      string   `json:"raid_mode,omitempty"`
}

// NetworkInterface records observed port/VLAN facts, without claiming traffic flow.
type NetworkInterface struct {
	ID           string `json:"id"`
	Name         string `json:"name,omitempty"`
	Port         *int   `json:"port,omitempty"`
	MACAddress   string `json:"mac_address,omitempty"`
	PrimaryIP    string `json:"primary_ip,omitempty"`
	Status       string `json:"status,omitempty"`
	SpeedMbps    *int   `json:"speed_mbps,omitempty"`
	MaxSpeedMbps *int   `json:"max_speed_mbps,omitempty"`
	VLANID       string `json:"vlan_id,omitempty"`
}

// The provider structs request only documented, allowlisted attributes.
type providerModel struct {
	ID                          int64
	Name, Manufacturer, Version string
	Capacity                    *diskCapacity
}
type providerComponent struct {
	ID                     int64
	Capacity               *diskCapacity
	HardwareComponentModel providerModel
	RAIDMode               string
}
type providerNetworkInterface struct {
	ID, NetworkVlanID                          int64
	Name, MACAddress, PrimaryIPAddress, Status string
	Port, Speed, MaxSpeed                      *int
}

func normalizeHardware(p providerResource) *HardwareDetails {
	h := &HardwareDetails{Domain: p.Domain, SerialNumber: p.SerialNumber, ManufacturerSerialNumber: p.ManufacturerSerialNumber, MemoryCapacityGB: p.MemoryCapacity, OSReferenceCode: p.OperatingSystemReferenceCode}
	for _, m := range p.Memory {
		h.MemoryModules = append(h.MemoryModules, normalizeComponent(m))
	}
	for _, r := range p.RAIDControllers {
		h.RAIDControllers = append(h.RAIDControllers, normalizeComponent(r))
	}
	for _, n := range p.NetworkComponents {
		h.NetworkInterfaces = append(h.NetworkInterfaces, NetworkInterface{ID: optionalID(n.ID), Name: n.Name, Port: n.Port, MACAddress: n.MACAddress, PrimaryIP: n.PrimaryIPAddress, Status: n.Status, SpeedMbps: n.Speed, MaxSpeedMbps: n.MaxSpeed, VLANID: optionalID(n.NetworkVlanID)})
	}
	for _, storage := range p.AllowedNetworkStorage {
		h.AllowedNetworkStorageIDs = append(h.AllowedNetworkStorageIDs, optionalID(storage.ID))
	}
	return h
}
func normalizeComponent(p providerComponent) HardwareComponent {
	m := p.HardwareComponentModel
	return HardwareComponent{ID: optionalID(p.ID), ModelID: optionalID(m.ID), Model: m.Name, Manufacturer: m.Manufacturer, Version: m.Version, Capacity: reportedCapacity(p.Capacity), ModelCapacity: reportedCapacity(m.Capacity), RAIDMode: p.RAIDMode}
}

func optionalID(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}
func reportedCapacity(value *diskCapacity) *float64 {
	if value == nil {
		return nil
	}
	capacity := float64(*value)
	return &capacity
}
