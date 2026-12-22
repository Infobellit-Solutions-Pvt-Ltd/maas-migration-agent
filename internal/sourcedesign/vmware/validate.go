package vmware

import (
	"fmt"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
)

// ValidateRelationships checks VMware topology edges and selected VM membership.
func ValidateRelationships(topo Topology) ValidationResult {
	res := ValidationResult{Valid: true, Findings: []Finding{}, Checked: len(topo.Relationships)}
	known := map[string]Entity{}
	for _, e := range topo.Entities {
		known[Key(e.Kind, e.ID)] = e
	}
	add := func(code, severity, key, msg string) {
		res.Findings = append(res.Findings, Finding{Code: code, Severity: severity, ResourceKey: key, Message: msg})
		if severity == "blocker" {
			res.Valid = false
		}
	}
	seen := map[string]bool{}
	for _, rel := range topo.Relationships {
		dup := rel.From + "|" + rel.To + "|" + rel.Kind
		if seen[dup] {
			add("duplicate_relationship", "blocker", rel.From, fmt.Sprintf("relationship %s -> %s (%s) is duplicated", rel.From, rel.To, rel.Kind))
		}
		seen[dup] = true

		_, fromOK := known[rel.From]
		_, toOK := known[rel.To]
		if !fromOK || !toOK {
			missing := rel.From
			if fromOK {
				missing = rel.To
			}
			code := "dangling_relationship"
			switch rel.Kind {
			case inventory.RelNICOnNetwork:
				code = "nic_network_missing"
			case inventory.RelVMOnHost:
				code = "vm_host_missing"
			case inventory.RelVMUsesDatastore, RelDiskOnDatastore:
				code = "disk_datastore_missing"
			}
			severity := "warning"
			if rel.Origin == "USER" {
				severity = "blocker"
			}
			if rel.Kind == inventory.RelVMOnHost && !toOK {
				severity = "blocker"
			}
			add(code, severity, rel.From, fmt.Sprintf("relationship %s -> %s (%s) references unknown endpoint %s", rel.From, rel.To, rel.Kind, missing))
		}
	}

	for _, id := range topo.SelectedVMIDs {
		found := false
		want := normalizeVMRef(id)
		for _, e := range topo.Entities {
			if e.Kind != KindVM {
				continue
			}
			if e.ID == want || e.Name == want {
				found = true
				break
			}
			for _, a := range e.Aliases {
				if a == want {
					found = true
				}
			}
		}
		if !found && !strings.Contains(id, " ") {
			already := false
			for _, f := range topo.Findings {
				if f.Code == "selected_vm_missing" && f.ResourceKey == id {
					already = true
				}
			}
			if !already {
				// Missing selected VMs are also reported by the builder; only add if absent there.
				presentInInventoryFinding := false
				_ = presentInInventoryFinding
				add("selected_vm_missing", "blocker", id, fmt.Sprintf("selected VM %s is absent from the VMware topology", id))
			}
		}
	}
	return res
}
