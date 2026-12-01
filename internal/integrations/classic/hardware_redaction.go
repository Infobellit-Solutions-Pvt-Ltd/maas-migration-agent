package classic

import (
	"strings"
	"unicode/utf8"
)

// RedactHardwareDetails removes credential echoes from typed hardware metadata.
// Both provider collection and the Discovery service apply it before graph entry.
func RedactHardwareDetails(r *Resource, secret string) {
	clean := func(value string) string {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[REDACTED]")
		}
		if len(value) > 512 {
			value = value[:512]
			for !utf8.ValidString(value) {
				value = value[:len(value)-1]
			}
		}
		return value
	}
	for i := range r.Processors {
		p := &r.Processors[i]
		p.ID, p.Model, p.ModelID, p.Manufacturer, p.Version = clean(p.ID), clean(p.Model), clean(p.ModelID), clean(p.Manufacturer), clean(p.Version)
	}
	for i := range r.Disks {
		d := &r.Disks[i]
		d.ModelID, d.Model, d.Manufacturer, d.Version = clean(d.ModelID), clean(d.Model), clean(d.Manufacturer), clean(d.Version)
	}
	h := r.Hardware
	if h == nil {
		return
	}
	h.Domain, h.SerialNumber, h.ManufacturerSerialNumber, h.OSReferenceCode = clean(h.Domain), clean(h.SerialNumber), clean(h.ManufacturerSerialNumber), clean(h.OSReferenceCode)
	for _, components := range [][]HardwareComponent{h.MemoryModules, h.RAIDControllers} {
		for i := range components {
			c := &components[i]
			c.ID, c.ModelID, c.Model, c.Manufacturer, c.Version, c.RAIDMode = clean(c.ID), clean(c.ModelID), clean(c.Model), clean(c.Manufacturer), clean(c.Version), clean(c.RAIDMode)
		}
	}
	for i := range h.NetworkInterfaces {
		n := &h.NetworkInterfaces[i]
		n.ID, n.Name, n.MACAddress, n.PrimaryIP, n.Status, n.VLANID = clean(n.ID), clean(n.Name), clean(n.MACAddress), clean(n.PrimaryIP), clean(n.Status), clean(n.VLANID)
	}
	for i := range h.AllowedNetworkStorageIDs {
		h.AllowedNetworkStorageIDs[i] = clean(h.AllowedNetworkStorageIDs[i])
	}
}
