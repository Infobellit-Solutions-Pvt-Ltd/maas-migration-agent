package classic

import (
	"math"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

// ValidateHardware validates optional hardware metadata at provider and saved-file
// boundaries. Incomplete/mixed observations remain valid facts, not a mapping.
func ValidateHardware(r Resource) error {
	invalid := integrations.Diagnostic("provider_response_decode_failed")
	identity := integrations.Diagnostic("provider_identity_conflict")
	if r.Kind != "hardware" && (r.Hardware != nil || r.ProcessorCount != nil || len(r.Processors) > 0) {
		return invalid
	}
	if r.ProcessorCount != nil && *r.ProcessorCount < 0 {
		return invalid
	}
	seen := map[string]bool{}
	for _, p := range r.Processors {
		if !hardwareID(p.ID, false) || seen[p.ID] || !hardwareID(p.ModelID, true) {
			return identity
		}
		seen[p.ID] = true
		if !hardwareText(p.Model, p.Manufacturer, p.Version) {
			return invalid
		}
	}
	for _, d := range r.Disks {
		if !hardwareID(d.ModelID, true) {
			return identity
		}
		if !hardwareText(d.Model, d.Manufacturer, d.Version) || !hardwareCapacity(d.ReportedCapacity) {
			return invalid
		}
	}
	h := r.Hardware
	if h == nil {
		return nil
	}
	if !hardwareText(h.Domain, h.SerialNumber, h.ManufacturerSerialNumber, h.OSReferenceCode) {
		return invalid
	}
	if h.MemoryCapacityGB != nil {
		gb := *h.MemoryCapacityGB
		if gb < 0 || (r.MemoryMB != nil && (*r.MemoryMB%1024 != 0 || *r.MemoryMB/1024 != gb)) {
			return invalid
		}
	}
	for _, components := range [][]HardwareComponent{h.MemoryModules, h.RAIDControllers} {
		seen = map[string]bool{}
		for _, c := range components {
			if !hardwareID(c.ID, false) || seen[c.ID] || !hardwareID(c.ModelID, true) {
				return identity
			}
			seen[c.ID] = true
			if !hardwareText(c.Model, c.Manufacturer, c.Version, c.RAIDMode) || !hardwareCapacity(c.Capacity) || !hardwareCapacity(c.ModelCapacity) {
				return invalid
			}
		}
	}
	seen = map[string]bool{}
	for _, n := range h.NetworkInterfaces {
		if !hardwareID(n.ID, false) || seen[n.ID] || !hardwareID(n.VLANID, true) {
			return identity
		}
		seen[n.ID] = true
		if !hardwareText(n.Name, n.MACAddress, n.PrimaryIP, n.Status) {
			return invalid
		}
		for _, number := range []*int{n.Port, n.SpeedMbps, n.MaxSpeedMbps} {
			if number != nil && *number < 0 {
				return invalid
			}
		}
	}
	for _, id := range h.AllowedNetworkStorageIDs {
		if !hardwareID(id, false) {
			return identity
		}
	}
	return nil
}
func hardwareID(value string, optional bool) bool {
	if value == "" {
		return optional
	}
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}
func hardwareText(values ...string) bool {
	for _, value := range values {
		if !utf8.ValidString(value) {
			return false
		}
		for _, r := range value {
			if unicode.IsControl(r) || r == 0xfffe || r == 0xffff {
				return false
			}
		}
	}
	return true
}
func hardwareCapacity(value *float64) bool {
	return value == nil || (*value >= 0 && !math.IsNaN(*value) && !math.IsInf(*value, 0))
}

func validateProviderHardware(row providerResource, resource Resource) error {
	// normalize skips invalid disk IDs for legacy VM compatibility; physical disk
	// entries must still be validated before treating hardware collection as complete.
	seen := map[int64]bool{}
	for _, disk := range row.HardDrives {
		if disk.ID <= 0 || seen[disk.ID] {
			return integrations.Diagnostic("provider_identity_conflict")
		}
		seen[disk.ID] = true
	}
	// Validate the raw name before the existing whitespace normalization.
	for _, p := range row.Processors {
		if !hardwareText(p.HardwareComponentModel.Name) {
			return integrations.Diagnostic("provider_response_decode_failed")
		}
	}
	return ValidateHardware(resource)
}
