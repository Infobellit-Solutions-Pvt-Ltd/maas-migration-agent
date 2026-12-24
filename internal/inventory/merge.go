package inventory

import (
	"fmt"
	"strings"
)

func matchKey(e CanonicalEntity) []string {
	keys := []string{}
	for _, a := range e.Aliases {
		if a != "" && !strings.EqualFold(a, e.Name) {
			keys = append(keys, "id:"+strings.ToLower(a))
		}
	}
	if e.Name != "" {
		keys = append(keys, "name:"+strings.ToLower(e.Name))
	}
	return keys
}

// Merge combines live vCenter inventory with an RVTools import. vCenter wins
// for overlapping fields. RVTools-only entities and fields are retained with
// RVTools provenance, and conflicting values become findings.
func Merge(live, imported CanonicalInventory) CanonicalInventory {
	out := live
	out.SourceKind = SourceMixed
	out.Entities = append([]CanonicalEntity(nil), live.Entities...)
	out.Relationships = append([]CanonicalRel(nil), live.Relationships...)
	out.Findings = append([]Finding(nil), live.Findings...)
	out.Provenance.Sources = append(append([]SourceProvenance(nil), live.Provenance.Sources...), imported.Provenance.Sources...)
	if imported.Completeness == Partial {
		out.Completeness = Partial
	}
	out.Findings = append(out.Findings, imported.Findings...)

	index := map[string]int{}
	for i, e := range out.Entities {
		for _, k := range matchKey(e) {
			index[e.Kind+"|"+k] = i
		}
		index[e.Kind+"|entity:"+e.ID] = i
	}
	idMap := map[string]string{}
	for _, rv := range imported.Entities {
		found := -1
		if i, ok := index[rv.Kind+"|entity:"+rv.ID]; ok {
			found = i
		}
		if found < 0 {
			for _, k := range matchKey(rv) {
				if i, ok := index[rv.Kind+"|"+k]; ok {
					found = i
					break
				}
			}
		}
		if found < 0 {
			copied := rv
			out.Entities = append(out.Entities, copied)
			idMap[rv.ID] = rv.ID
			out.Findings = append(out.Findings, Finding{
				Code: "rvtools_only_entity", Severity: SeverityWarning, EntityID: rv.ID,
				Message: fmt.Sprintf("%s %s is present only in the RVTools export", rv.Kind, rv.Name),
			})
			continue
		}
		idMap[rv.ID] = out.Entities[found].ID
		merged, conflicts := mergeEntity(out.Entities[found], rv)
		out.Entities[found] = merged
		out.Findings = append(out.Findings, conflicts...)
	}

	existing := map[CanonicalRel]bool{}
	for _, r := range out.Relationships {
		existing[r] = true
	}
	for _, r := range imported.Relationships {
		if to, ok := idMap[r.From]; ok {
			r.From = to
		}
		if to, ok := idMap[r.To]; ok {
			r.To = to
		}
		for _, e := range imported.Entities {
			prefix := e.ID + "/"
			if strings.HasPrefix(r.From, prefix) {
				if to, ok := idMap[e.ID]; ok {
					r.From = to + strings.TrimPrefix(r.From, e.ID)
				}
			}
		}
		if !existing[r] {
			existing[r] = true
			out.Relationships = append(out.Relationships, r)
		}
	}
	return out
}

func mergeEntity(live, rv CanonicalEntity) (CanonicalEntity, []Finding) {
	var findings []Finding
	conflict := func(field string, a, b any) {
		findings = append(findings, Finding{
			Code: "source_conflict", Severity: SeverityWarning, EntityID: live.ID,
			Message: fmt.Sprintf("%s %s: %s differs between vCenter (%v) and RVTools (%v); vCenter value kept", live.Kind, live.Name, field, a, b),
		})
	}
	added := false
	fillString := func(field string, dst *string, src string) {
		if src == "" {
			return
		}
		if *dst == "" {
			*dst = src
			added = true
			return
		}
		if !strings.EqualFold(*dst, src) {
			conflict(field, *dst, src)
		}
	}
	fillString("guest_os", &live.GuestOS, rv.GuestOS)
	fillString("power_state", &live.PowerState, rv.PowerState)
	fillString("firmware", &live.Firmware, rv.Firmware)
	fillString("host", &live.Host, rv.Host)
	fillString("cluster", &live.Cluster, rv.Cluster)
	fillString("datacenter", &live.Datacenter, rv.Datacenter)
	if rv.CPU != nil {
		if live.CPU == nil {
			live.CPU = rv.CPU
			added = true
		} else if *live.CPU != *rv.CPU {
			conflict("cpu", *live.CPU, *rv.CPU)
		}
	}
	if rv.MemoryMiB != nil {
		if live.MemoryMiB == nil {
			live.MemoryMiB = rv.MemoryMiB
			added = true
		} else if *live.MemoryMiB != *rv.MemoryMiB {
			conflict("memory_mib", *live.MemoryMiB, *rv.MemoryMiB)
		}
	}
	if len(live.Disks) == 0 && len(rv.Disks) > 0 {
		live.Disks = rv.Disks
		added = true
	} else if len(rv.Disks) > 0 && len(live.Disks) != len(rv.Disks) {
		conflict("disk_count", len(live.Disks), len(rv.Disks))
	}
	if len(live.NICs) == 0 && len(rv.NICs) > 0 {
		live.NICs = rv.NICs
		added = true
	} else if len(rv.NICs) > 0 && len(live.NICs) != len(rv.NICs) {
		conflict("nic_count", len(live.NICs), len(rv.NICs))
	}
	if rv.VLANID != nil {
		if live.VLANID == nil {
			live.VLANID = rv.VLANID
			added = true
		} else if *live.VLANID != *rv.VLANID {
			conflict("vlan_id", *live.VLANID, *rv.VLANID)
		}
	}
	if rv.CapacityGB != nil && live.CapacityGB == nil {
		live.CapacityGB = rv.CapacityGB
		live.FreeGB = rv.FreeGB
		added = true
	}
	if rv.VMware != nil {
		if live.VMware == nil {
			copied := *rv.VMware
			live.VMware = &copied
			added = true
		} else {
			merged := *live.VMware
			if merged.GuestID == "" && rv.VMware.GuestID != "" {
				merged.GuestID = rv.VMware.GuestID
				added = true
			}
			if merged.Architecture == "" && rv.VMware.Architecture != "" {
				merged.Architecture = rv.VMware.Architecture
				added = true
			}
			if !merged.SecureBootKnown && rv.VMware.SecureBootKnown {
				merged.SecureBoot, merged.SecureBootKnown = rv.VMware.SecureBoot, true
				added = true
			}
			if merged.HardwareVersion == "" && rv.VMware.HardwareVersion != "" {
				merged.HardwareVersion = rv.VMware.HardwareVersion
				added = true
			}
			if merged.ToolsStatus == "" && rv.VMware.ToolsStatus != "" {
				merged.ToolsStatus = rv.VMware.ToolsStatus
				added = true
			}
			if merged.ToolsRunningStatus == "" && rv.VMware.ToolsRunningStatus != "" {
				merged.ToolsRunningStatus = rv.VMware.ToolsRunningStatus
				added = true
			}
			if merged.SnapshotCount == nil && rv.VMware.SnapshotCount != nil {
				merged.SnapshotCount = rv.VMware.SnapshotCount
				added = true
			}
			if merged.PassthroughDevices == nil && rv.VMware.PassthroughDevices != nil {
				merged.PassthroughDevices = rv.VMware.PassthroughDevices
				added = true
			}
			if merged.CoresPerSocket == nil && rv.VMware.CoresPerSocket != nil {
				merged.CoresPerSocket = rv.VMware.CoresPerSocket
				added = true
			}
			live.VMware = &merged
		}
	}
	live.Provenance = append(append([]Provenance(nil), live.Provenance...), rv.Provenance...)
	_ = added
	return live, findings
}
