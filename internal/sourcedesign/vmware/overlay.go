package vmware

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

const maxOverlayItems = 200

var identityFields = map[string]bool{
	"id": true, "moref": true, "uuid": true, "instance_uuid": true, "instanceuuid": true,
	"bios_uuid": true, "biosuuid": true, "kind": true, "identity": true,
}

var vmwareAddedKinds = map[string]string{
	"switch":     KindSwitch,
	"network":    KindNetwork,
	"port_group": KindNetwork,
	"portgroup":  KindNetwork,
	"datastore":  KindDatastore,
}

// ApplyOverlay copies the canonical inventory and applies user corrections.
// The input inventory is never modified.
func ApplyOverlay(inv inventory.CanonicalInventory, overlay stageagent.Overlay) OverlayResult {
	out := OverlayResult{
		Inventory: CloneInventory(inv), OverlayApplied: []OverlayApplied{},
		Blockers: []stageagent.Blocker{}, Findings: []Finding{}, DependencyKeys: []string{},
	}
	if b, err := json.Marshal(overlay); err == nil {
		sum := sha256.Sum256(b)
		out.OverlayHash = hex.EncodeToString(sum[:])
	}
	if overlay.OverlayItemCount() > maxOverlayItems {
		out.Blockers = append(out.Blockers, conflict("", "overlay exceeds 200 items"))
		return out
	}

	for _, c := range overlay.Corrections {
		if strings.TrimSpace(c.Reason) == "" || c.ResourceKey == "" || c.Field == "" {
			out.Blockers = append(out.Blockers, conflict(c.ResourceKey, "correction missing resource_key, field, or reason"))
			continue
		}
		field := strings.ToLower(strings.TrimSpace(c.Field))
		if identityFields[field] {
			out.Blockers = append(out.Blockers, stageagent.Blocker{
				Code: "identity_change", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				ResourceKey: c.ResourceKey, Message: "identity fields (MoRef, UUID, stable ID) cannot be rewritten; identity change rejected",
				ResolvableBy: stageagent.ResolvableOperator,
			})
			out.Findings = append(out.Findings, Finding{
				Code: "identity_change", Severity: "blocker", ResourceKey: c.ResourceKey,
				Message: fmt.Sprintf("identity change requested for %s on %s; stable identity was preserved", field, c.ResourceKey),
			})
			continue
		}
		applyCorrection(&out, c, field)
	}

	known := indexEntities(out.Inventory)
	for _, comp := range overlay.AddedComponents {
		if strings.TrimSpace(comp.Reason) == "" || comp.ID == "" || comp.Kind == "" {
			out.Blockers = append(out.Blockers, conflict("", "added component missing id, kind, or reason"))
			continue
		}
		kind, ok := vmwareAddedKinds[strings.ToLower(comp.Kind)]
		if !ok {
			out.Blockers = append(out.Blockers, conflict(comp.Kind+":"+comp.ID, "unsupported VMware overlay kind; use switch, port_group, network, or datastore"))
			continue
		}
		id := comp.ID
		key := Key(kind, id)
		if _, exists := known[key]; exists {
			out.Blockers = append(out.Blockers, conflict(key, "overlay component collides with existing resource"))
			continue
		}
		if _, exists := known[id]; exists {
			out.Blockers = append(out.Blockers, conflict(key, "overlay component collides with existing resource"))
			continue
		}
		e := inventory.CanonicalEntity{
			ID: id, Kind: kind, Name: firstNonEmpty(comp.Name, comp.ID),
			Tags:       []string{"origin:USER"},
			Provenance: []inventory.Provenance{{Source: "USER", Detail: comp.Reason}},
		}
		if v, ok := comp.Attributes["datacenter"].(string); ok {
			e.Datacenter = v
		}
		if v, ok := comp.Attributes["notes"].(string); ok && v != "" {
			e.Tags = append(e.Tags, "notes:"+v)
		}
		if v, ok := numberValue(comp.Attributes["vlan_id"]); ok {
			n := int(v)
			e.VLANID = &n
		}
		if v, ok := numberValue(comp.Attributes["capacity_gb"]); ok {
			e.CapacityGB = &v
		}
		if v, ok := comp.Attributes["switch_type"].(string); ok && v != "" {
			e.Tags = append(e.Tags, "switch_type:"+v)
		}
		for _, rel := range comp.Relations {
			if rel.Target == "" {
				out.Blockers = append(out.Blockers, conflict(key, "relation missing target"))
				continue
			}
			target := rel.Target
			if _, exists := known[target]; !exists {
				if k, exists := known[normalizeTarget(target, known)]; exists {
					target = k
				} else {
					out.Blockers = append(out.Blockers, conflict(key, "relation references unknown resource"))
					continue
				}
			}
			typ := rel.Type
			if typ == "" {
				switch kind {
				case KindNetwork:
					typ = RelPortGroupOnSwitch
				case KindSwitch:
					typ = RelHostUsesSwitch
				default:
					typ = "attached_to"
				}
			}
			e.Tags = append(e.Tags, "rel:"+typ+"|"+target)
		}
		before := ""
		out.Inventory.Entities = append(out.Inventory.Entities, e)
		known[key] = key
		known[id] = key
		deps := []string{"network:" + id}
		if kind == KindDatastore {
			deps = []string{"storage:" + id}
		}
		out.OverlayApplied = append(out.OverlayApplied, OverlayApplied{
			ResourceKey: key, Kind: "component", Action: "add", Origin: "USER",
			BeforeHash: before, AfterHash: hashEntity(e), Reason: comp.Reason, DependencyKeys: deps,
		})
		out.DependencyKeys = append(out.DependencyKeys, deps...)
		if kind == KindSwitch && out.Inventory.Extensions.VMware != nil {
			typ := "standard"
			if v, ok := comp.Attributes["switch_type"].(string); ok && v != "" {
				typ = v
			}
			out.Inventory.Extensions.VMware.Switches = append(out.Inventory.Extensions.VMware.Switches, inventory.Switch{Name: e.Name, Type: typ})
		}
	}

	sort.Slice(out.OverlayApplied, func(i, j int) bool {
		if out.OverlayApplied[i].ResourceKey != out.OverlayApplied[j].ResourceKey {
			return out.OverlayApplied[i].ResourceKey < out.OverlayApplied[j].ResourceKey
		}
		return out.OverlayApplied[i].Field < out.OverlayApplied[j].Field
	})
	out.DependencyKeys = uniqueSorted(out.DependencyKeys)
	return out
}

func applyCorrection(out *OverlayResult, c stageagent.OverlayCorrection, field string) {
	idx, kind, subID, ok := locate(out.Inventory, c.ResourceKey)
	if !ok {
		out.Blockers = append(out.Blockers, conflict(c.ResourceKey, "correction references unknown resource"))
		return
	}
	e := &out.Inventory.Entities[idx]
	before := hashEntity(*e)
	deps := []string{}
	vmID := e.ID

	fail := func(msg string) {
		out.Blockers = append(out.Blockers, conflict(c.ResourceKey, msg))
	}

	switch field {
	case "name", "display_label", "label":
		s, ok := c.Value.(string)
		if !ok || strings.TrimSpace(s) == "" {
			fail("display label must be a non-empty string")
			return
		}
		if kind == KindNIC && subID != "" {
			for i := range e.NICs {
				if e.NICs[i].ID == subID {
					e.NICs[i].Label = s
				}
			}
		} else if kind == KindDisk && subID != "" {
			for i := range e.Disks {
				if e.Disks[i].ID == subID {
					e.Disks[i].Label = s
				}
			}
		} else {
			e.Name = s
		}
		deps = append(deps, "label:"+vmID)
	case "notes":
		s, _ := c.Value.(string)
		tags := []string{}
		for _, t := range e.Tags {
			if !strings.HasPrefix(t, "notes:") {
				tags = append(tags, t)
			}
		}
		e.Tags = append(tags, "notes:"+s)
		deps = append(deps, "label:"+vmID)
	case "cpu":
		v, ok := numberValue(c.Value)
		if !ok || v <= 0 || v != float64(int(v)) {
			fail("cpu must be a positive integer")
			return
		}
		n := int(v)
		e.CPU = &n
		deps = append(deps, "compute:"+vmID)
	case "memory_mib", "memory", "memory_mb":
		v, ok := numberValue(c.Value)
		if !ok || v <= 0 {
			fail("memory must be a positive number of MiB")
			return
		}
		n := int(v)
		e.MemoryMiB = &n
		deps = append(deps, "compute:"+vmID)
	case "guest_os", "os", "os_name":
		s, ok := c.Value.(string)
		if !ok {
			fail("guest OS must be a string")
			return
		}
		e.GuestOS = s
		deps = append(deps, "compute:"+vmID)
	case "firmware", "boot_mode":
		s, ok := c.Value.(string)
		if !ok || e.Kind != inventory.KindVM || subID != "" {
			fail("firmware correction must identify a VM and be bios or efi")
			return
		}
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "bios", "legacy":
			e.Firmware = "bios"
		case "efi", "uefi":
			e.Firmware = "efi"
		default:
			fail("firmware must be bios or efi")
			return
		}
		deps = append(deps, "compute:"+vmID)
	case "boot_disk_id", "boot_disk":
		s, ok := c.Value.(string)
		if !ok || strings.TrimSpace(s) == "" || e.Kind != inventory.KindVM {
			fail("boot disk correction must identify a VM and name one of its disks")
			return
		}
		want := strings.TrimPrefix(strings.TrimSpace(s), KindDisk+":")
		found := false
		for i := range e.Disks {
			if e.Disks[i].ID == want || (e.Disks[i].Label != "" && e.Disks[i].Label == want) {
				found = true
			}
		}
		if !found {
			fail("boot disk is not attached to this VM")
			return
		}
		for i := range e.Disks {
			e.Disks[i].Boot = e.Disks[i].ID == want || (e.Disks[i].Label != "" && e.Disks[i].Label == want)
		}
		e.BootDiskSource = "operator"
		deps = append(deps, "storage:"+vmID)
	case "disk_capacity", "capacity_gb":
		v, ok := numberValue(c.Value)
		if !ok || v <= 0 {
			fail("disk capacity must be a positive number")
			return
		}
		if kind == KindDisk && subID != "" {
			found := false
			for i := range e.Disks {
				if e.Disks[i].ID == subID {
					cap := v
					e.Disks[i].CapacityGB = &cap
					found = true
				}
			}
			if !found {
				fail("disk not found")
				return
			}
		} else if e.Kind == inventory.KindDatastore {
			cap := v
			e.CapacityGB = &cap
		} else if len(e.Disks) == 1 {
			cap := v
			e.Disks[0].CapacityGB = &cap
		} else {
			fail("disk capacity correction must identify a disk as disk:<disk-id>")
			return
		}
		deps = append(deps, "storage:"+vmID)
	case "network", "port_group", "nic_network":
		s, ok := c.Value.(string)
		if !ok || strings.TrimSpace(s) == "" {
			fail("port group must be a non-empty string")
			return
		}
		if kind != KindNIC || subID == "" {
			fail("port-group correction must identify a NIC as nic:<nic-id>")
			return
		}
		targetID, targetName, found := findNetwork(out.Inventory, s)
		if !found {
			fail("port group does not exist in the inventory")
			out.Findings = append(out.Findings, Finding{Code: "invalid_network_correction", Severity: "blocker", ResourceKey: c.ResourceKey, Message: "NIC port-group correction references unknown network " + s})
			return
		}
		for i := range e.NICs {
			if e.NICs[i].ID == subID {
				e.NICs[i].Network = targetName
				for _, n := range out.Inventory.Entities {
					if n.ID == targetID && n.VLANID != nil {
						v := *n.VLANID
						e.NICs[i].VLANID = &v
					}
				}
			}
		}
		rewireNIC(out, subID, targetID)
		deps = append(deps, "network:"+vmID)
	case "vlan_id", "vlan":
		v, ok := numberValue(c.Value)
		if !ok || v < 0 || v > 4094 {
			fail("VLAN ID must be between 0 and 4094")
			return
		}
		n := int(v)
		if kind == KindNIC && subID != "" {
			for i := range e.NICs {
				if e.NICs[i].ID == subID {
					e.NICs[i].VLANID = &n
				}
			}
		} else if e.Kind == inventory.KindNetwork {
			e.VLANID = &n
		} else {
			fail("VLAN correction must identify a NIC or port group")
			return
		}
		deps = append(deps, "network:"+vmID)
	default:
		fail("field is not correctable")
		return
	}

	if !hasUserTag(*e) {
		e.Tags = append(e.Tags, "origin:USER")
	}
	out.OverlayApplied = append(out.OverlayApplied, OverlayApplied{
		ResourceKey: c.ResourceKey, Field: c.Field, Kind: "correction", Action: "correct", Origin: "USER",
		BeforeHash: before, AfterHash: hashEntity(*e), Reason: c.Reason, DependencyKeys: deps,
	})
	out.DependencyKeys = append(out.DependencyKeys, deps...)
}

// locate finds the owning entity for a resource key.
// NIC and disk keys resolve to the VM that owns them, with subID set.
func locate(inv inventory.CanonicalInventory, key string) (idx int, kind string, subID string, ok bool) {
	k, id, hasKind := splitKey(key)
	if !hasKind {
		id = key
	}
	for i, e := range inv.Entities {
		if hasKind && (k == KindNIC || k == KindDisk) {
			if k == KindNIC {
				for _, n := range e.NICs {
					if n.ID == id {
						return i, KindNIC, n.ID, true
					}
				}
			} else {
				for _, d := range e.Disks {
					if d.ID == id {
						return i, KindDisk, d.ID, true
					}
				}
			}
			continue
		}
		if e.ID == id && (!hasKind || e.Kind == k) {
			return i, e.Kind, "", true
		}
		if e.Kind == inventory.KindVM && (Key(e.Kind, e.ID) == key) {
			return i, e.Kind, "", true
		}
	}
	if !hasKind {
		for i, e := range inv.Entities {
			for _, n := range e.NICs {
				if n.ID == id {
					return i, KindNIC, n.ID, true
				}
			}
			for _, d := range e.Disks {
				if d.ID == id {
					return i, KindDisk, d.ID, true
				}
			}
		}
	}
	return 0, "", "", false
}

func findNetwork(inv inventory.CanonicalInventory, ref string) (string, string, bool) {
	ref = strings.TrimPrefix(ref, KindNetwork+":")
	for _, e := range inv.Entities {
		if e.Kind != inventory.KindNetwork {
			continue
		}
		if e.ID == ref || e.Name == ref {
			return e.ID, e.Name, true
		}
		for _, a := range e.Aliases {
			if a == ref {
				return e.ID, e.Name, true
			}
		}
	}
	return "", "", false
}

func rewireNIC(out *OverlayResult, nicID, networkID string) {
	rels := make([]inventory.CanonicalRel, 0, len(out.Inventory.Relationships))
	for _, r := range out.Inventory.Relationships {
		if r.Type == inventory.RelNICOnNetwork && r.From == nicID {
			continue
		}
		rels = append(rels, r)
	}
	rels = append(rels, inventory.CanonicalRel{Type: inventory.RelNICOnNetwork, From: nicID, To: networkID})
	out.Inventory.Relationships = rels
}

func indexEntities(inv inventory.CanonicalInventory) map[string]string {
	known := map[string]string{}
	for _, e := range inv.Entities {
		key := Key(e.Kind, e.ID)
		known[key] = key
		known[e.ID] = key
	}
	return known
}

func normalizeTarget(target string, known map[string]string) string {
	if k, ok := known[target]; ok {
		return k
	}
	return target
}

func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

func hashEntity(e inventory.CanonicalEntity) string {
	b, _ := json.Marshal(e)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func conflict(key, msg string) stageagent.Blocker {
	return stageagent.Blocker{
		Code: "overlay_conflict", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
		ResourceKey: key, Message: msg, ResolvableBy: stageagent.ResolvableOperator,
	}
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
