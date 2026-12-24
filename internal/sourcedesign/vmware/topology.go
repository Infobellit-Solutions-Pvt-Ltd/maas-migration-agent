package vmware

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
)

// Key returns the resource key kind:id.
func Key(kind, id string) string { return kind + ":" + id }

// CloneInventory returns a deep copy so overlay edits cannot change the source.
func CloneInventory(inv inventory.CanonicalInventory) inventory.CanonicalInventory {
	b, err := json.Marshal(inv)
	if err != nil {
		return inv
	}
	var out inventory.CanonicalInventory
	if err := json.Unmarshal(b, &out); err != nil {
		return inv
	}
	return out
}

func normalizeVMRef(id string) string {
	id = strings.TrimSpace(id)
	for _, p := range []string{"virtual_guest:", "vm:"} {
		id = strings.TrimPrefix(id, p)
	}
	return id
}

func vmMatches(e inventory.CanonicalEntity, selected string) bool {
	want := normalizeVMRef(selected)
	if want == "" {
		return false
	}
	if e.ID == want || e.Name == want {
		return true
	}
	for _, a := range e.Aliases {
		if a == want {
			return true
		}
	}
	return false
}

// BuildTopology builds the VMware topology for the selected VM set.
func BuildTopology(inv inventory.CanonicalInventory, selectedVMIDs []string, extra []Finding) Topology {
	inv = withReferencedInfrastructure(inv)
	byID := map[string]inventory.CanonicalEntity{}
	byNameKind := map[string][]string{}
	for _, e := range inv.Entities {
		byID[e.ID] = e
		byNameKind[e.Kind+"\x00"+e.Name] = append(byNameKind[e.Kind+"\x00"+e.Name], e.ID)
	}

	selected := map[string]bool{}
	missingSelected := []string{}
	if len(selectedVMIDs) == 0 {
		for _, e := range inv.Entities {
			if e.Kind == inventory.KindVM && !e.Template {
				selected[e.ID] = true
			}
		}
	} else {
		for _, id := range selectedVMIDs {
			found := false
			for _, e := range inv.Entities {
				if e.Kind == inventory.KindVM && vmMatches(e, id) {
					selected[e.ID] = true
					found = true
				}
			}
			if !found {
				missingSelected = append(missingSelected, id)
			}
		}
	}

	keep := map[string]bool{}
	for id := range selected {
		keep[id] = true
	}

	nicOwner := map[string]string{}
	diskOwner := map[string]string{}
	for _, e := range inv.Entities {
		if e.Kind != inventory.KindVM {
			continue
		}
		for _, n := range e.NICs {
			nicOwner[n.ID] = e.ID
		}
		for _, d := range e.Disks {
			diskOwner[d.ID] = e.ID
		}
	}

	// Follow relationships from selected VMs and their NICs/disks.
	changed := true
	for changed {
		changed = false
		for _, rel := range inv.Relationships {
			fromOwner := rel.From
			if owner, ok := nicOwner[rel.From]; ok {
				fromOwner = owner
			}
			if owner, ok := diskOwner[rel.From]; ok {
				fromOwner = owner
			}
			if !keep[fromOwner] && !keep[rel.From] {
				continue
			}
			if _, ok := byID[rel.To]; ok && !keep[rel.To] {
				// Do not pull unselected VMs through shared infrastructure.
				if byID[rel.To].Kind == inventory.KindVM && !selected[rel.To] {
					continue
				}
				keep[rel.To] = true
				changed = true
			}
			if rel.Type == inventory.RelHostInCluster && keep[rel.From] {
				if _, ok := byID[rel.To]; ok && !keep[rel.To] {
					keep[rel.To] = true
					changed = true
				}
			}
		}
	}

	// Include hosts, clusters and datacenters named on selected VMs.
	for id := range selected {
		vm := byID[id]
		addNamed := func(kind, name, dc string) {
			if name == "" {
				return
			}
			ids := byNameKind[kind+"\x00"+name]
			matched := false
			for _, cid := range ids {
				if dc == "" || byID[cid].Datacenter == "" || byID[cid].Datacenter == dc || kind == inventory.KindDatacenter {
					keep[cid] = true
					matched = true
				}
			}
			_ = matched
		}
		addNamed(inventory.KindHost, vm.Host, vm.Datacenter)
		addNamed(inventory.KindCluster, vm.Cluster, vm.Datacenter)
		addNamed(inventory.KindDatacenter, vm.Datacenter, "")
		for _, d := range vm.Disks {
			addNamed(inventory.KindDatastore, d.Datastore, vm.Datacenter)
		}
		for _, n := range vm.NICs {
			addNamed(inventory.KindNetwork, n.Network, vm.Datacenter)
		}
	}
	for _, e := range inv.Entities {
		if e.Kind == inventory.KindHost && keep[e.ID] {
			for _, cid := range byNameKind[inventory.KindCluster+"\x00"+e.Cluster] {
				keep[cid] = true
			}
			for _, cid := range byNameKind[inventory.KindDatacenter+"\x00"+e.Datacenter] {
				keep[cid] = true
			}
		}
		if (e.Kind == inventory.KindCluster || e.Kind == inventory.KindDatastore || e.Kind == inventory.KindNetwork) && keep[e.ID] && e.Datacenter != "" {
			for _, cid := range byNameKind[inventory.KindDatacenter+"\x00"+e.Datacenter] {
				keep[cid] = true
			}
		}
		// User-added components stay visible.
		if hasUserTag(e) {
			keep[e.ID] = true
		}
	}

	// Switches related to kept hosts or port groups.
	switchIDsByName := map[string][]string{}
	for _, e := range inv.Entities {
		if e.Kind == inventory.KindSwitch {
			switchIDsByName[e.Name] = append(switchIDsByName[e.Name], e.ID)
		}
	}
	switchLinks := []Relationship{}
	if inv.Extensions.VMware != nil {
		for _, h := range inv.Extensions.VMware.Hosts {
			hostID := ""
			for _, id := range byNameKind[inventory.KindHost+"\x00"+h.Name] {
				if keep[id] {
					hostID = id
				}
			}
			if hostID == "" || h.Network == nil {
				continue
			}
			for _, sw := range h.Network.VSwitches {
				for _, sid := range switchIDsByName[sw.Name] {
					swEnt := byID[sid]
					if sw.Type != "distributed" && swEnt.Host != "" && swEnt.Host != h.Name {
						continue
					}
					keep[sid] = true
					switchLinks = append(switchLinks, Relationship{From: Key(KindHost, hostID), To: Key(KindSwitch, sid), Kind: RelHostUsesSwitch})
				}
			}
			for _, pg := range h.Network.PortGroups {
				netID := ""
				for _, id := range byNameKind[inventory.KindNetwork+"\x00"+pg.Name] {
					if keep[id] || byID[id].Datacenter == h.Datacenter {
						netID = id
					}
				}
				if netID == "" || !keep[netID] {
					continue
				}
				for _, sid := range switchIDsByName[pg.VSwitch] {
					swEnt := byID[sid]
					if swEnt.Host != "" && swEnt.Host != h.Name {
						continue
					}
					keep[sid] = true
					switchLinks = append(switchLinks, Relationship{From: Key(KindNetwork, netID), To: Key(KindSwitch, sid), Kind: RelPortGroupOnSwitch})
				}
			}
		}
		for _, n := range inv.Extensions.VMware.Networks {
			if n.Type != "distributed" {
				continue
			}
			netID := ""
			for _, id := range byNameKind[inventory.KindNetwork+"\x00"+n.Name] {
				netID = id
			}
			if netID == "" || !keep[netID] {
				continue
			}
			for _, sw := range inv.Extensions.VMware.Switches {
				if sw.Type != "distributed" {
					continue
				}
				for _, sid := range switchIDsByName[sw.Name] {
					if sw.UUID != "" && byID[sid].ID != sid {
						continue
					}
					keep[sid] = true
					switchLinks = append(switchLinks, Relationship{From: Key(KindNetwork, netID), To: Key(KindSwitch, sid), Kind: RelPortGroupOnSwitch})
				}
			}
		}
	}
	// User relationships stored as tags "rel:<type>|<target-key>".
	for _, e := range inv.Entities {
		if !keep[e.ID] {
			continue
		}
		for _, tag := range e.Tags {
			if !strings.HasPrefix(tag, "rel:") {
				continue
			}
			parts := strings.SplitN(strings.TrimPrefix(tag, "rel:"), "|", 2)
			if len(parts) != 2 {
				continue
			}
			switchLinks = append(switchLinks, Relationship{From: Key(e.Kind, e.ID), To: parts[1], Kind: parts[0], Origin: "USER"})
			if k, id, ok := splitKey(parts[1]); ok {
				_ = k
				if _, exists := byID[id]; exists {
					keep[id] = true
				}
			}
		}
	}

	topo := Topology{
		Platform: Platform, SourceKind: inv.SourceKind,
		Entities: []Entity{}, Resources: []classic.Resource{}, Categories: []classic.Category{},
		Relationships: []Relationship{}, Findings: []Finding{},
	}
	if inv.Extensions.VMware != nil {
		topo.VCenter = firstNonEmpty(inv.Extensions.VMware.VCenter.Name, inv.Extensions.VMware.VCenter.FullName, inv.Extensions.VMware.VCenter.InstanceUUID)
	}
	vcID := ""
	if topo.VCenter != "" || inv.Extensions.VMware != nil {
		vcID = "vcenter/" + firstNonEmpty(topo.VCenter, "vsphere")
		topo.Entities = append(topo.Entities, Entity{ID: vcID, Kind: KindVCenter, Name: firstNonEmpty(topo.VCenter, "vCenter")})
	}

	switchType := map[string]string{}
	if inv.Extensions.VMware != nil {
		for _, sw := range inv.Extensions.VMware.Switches {
			switchType[sw.Name+"\x00"+sw.Host] = sw.Type
			switchType[sw.Name] = sw.Type
		}
	}

	keyOf := map[string]string{}
	for _, e := range inv.Entities {
		if !keep[e.ID] {
			continue
		}
		if e.Kind == inventory.KindVM && !selected[e.ID] && !hasUserTag(e) {
			continue
		}
		ent := entityFromCanonical(e)
		if e.Kind == inventory.KindVM && !ent.VMwareFactsKnown && inv.Extensions.VMware != nil {
			carryExtensionFacts(&ent, e, inv.Extensions.VMware)
		}
		if e.Kind == inventory.KindSwitch {
			ent.SwitchType = firstNonEmpty(switchType[e.Name+"\x00"+e.Host], switchType[e.Name])
		}
		topo.Entities = append(topo.Entities, ent)
		keyOf[e.ID] = Key(e.Kind, e.ID)

		if e.Kind == inventory.KindVM {
			for _, d := range e.Disks {
				de := Entity{
					ID: d.ID, Kind: KindDisk, Name: firstNonEmpty(d.Label, d.ID), ParentVM: e.ID,
					Datastore: d.Datastore, CapacityGB: d.CapacityGB, Origin: ent.Origin,
				}
				topo.Entities = append(topo.Entities, de)
				keyOf[d.ID] = Key(KindDisk, d.ID)
				topo.Relationships = append(topo.Relationships, Relationship{From: Key(KindVM, e.ID), To: Key(KindDisk, d.ID), Kind: RelVMHasDisk})
				if d.Datastore != "" {
					target := ""
					for _, id := range byNameKind[inventory.KindDatastore+"\x00"+d.Datastore] {
						target = id
					}
					if target == "" {
						target = d.Datastore
					}
					topo.Relationships = append(topo.Relationships, Relationship{From: Key(KindDisk, d.ID), To: Key(KindDatastore, target), Kind: RelDiskOnDatastore})
				}
			}
			for _, n := range e.NICs {
				ne := Entity{
					ID: n.ID, Kind: KindNIC, Name: firstNonEmpty(n.Label, n.ID), ParentVM: e.ID,
					Network: n.Network, VLANID: n.VLANID, Origin: ent.Origin,
				}
				topo.Entities = append(topo.Entities, ne)
				keyOf[n.ID] = Key(KindNIC, n.ID)
				topo.Relationships = append(topo.Relationships, Relationship{From: Key(KindVM, e.ID), To: Key(KindNIC, n.ID), Kind: RelVMHasNIC})
			}
		}
	}

	endpointKey := func(id string) string {
		if k, ok := keyOf[id]; ok {
			return k
		}
		if e, ok := byID[id]; ok {
			return Key(e.Kind, e.ID)
		}
		// Dangling NIC or disk endpoint.
		if _, ok := nicOwner[id]; ok || strings.Contains(id, "/nic/") {
			return Key(KindNIC, id)
		}
		if _, ok := diskOwner[id]; ok || strings.Contains(id, "/disk/") {
			return Key(KindDisk, id)
		}
		return id
	}

	for _, rel := range inv.Relationships {
		from := rel.From
		if owner, ok := nicOwner[from]; ok && !selected[owner] && !keep[owner] {
			continue
		}
		if e, ok := byID[from]; ok && e.Kind == inventory.KindVM && !keep[from] {
			continue
		}
		if owner, ok := nicOwner[from]; ok && !keep[owner] {
			continue
		}
		if _, ok := byID[from]; ok && !keep[from] {
			if _, nic := nicOwner[from]; !nic {
				continue
			}
		}
		if e, ok := byID[rel.To]; ok && e.Kind == inventory.KindVM && !selected[rel.To] {
			continue
		}
		origin := ""
		if e, ok := byID[from]; ok && hasUserTag(e) {
			origin = "USER"
		}
		topo.Relationships = append(topo.Relationships, Relationship{
			From: endpointKey(rel.From), To: endpointKey(rel.To), Kind: rel.Type, Origin: origin,
		})
	}
	topo.Relationships = append(topo.Relationships, switchLinks...)

	if vcID != "" {
		for _, e := range topo.Entities {
			if e.Kind == KindDatacenter {
				topo.Relationships = append(topo.Relationships, Relationship{From: Key(KindDatacenter, e.ID), To: Key(KindVCenter, vcID), Kind: RelDCInVCenter})
			}
		}
	}
	for _, e := range topo.Entities {
		if e.Kind != KindCluster || e.Datacenter == "" {
			continue
		}
		for _, dc := range topo.Entities {
			if dc.Kind == KindDatacenter && dc.Name == e.Datacenter {
				topo.Relationships = append(topo.Relationships, Relationship{From: Key(KindCluster, e.ID), To: Key(KindDatacenter, dc.ID), Kind: RelClusterInDC})
			}
		}
	}

	topo.Relationships = dedupeRelationships(topo.Relationships)

	for _, f := range inv.Findings {
		topo.Findings = append(topo.Findings, Finding{Code: f.Code, Severity: f.Severity, ResourceKey: f.EntityID, Message: f.Message})
	}
	topo.Findings = append(topo.Findings, extra...)
	for _, id := range missingSelected {
		topo.Findings = append(topo.Findings, Finding{
			Code: "selected_vm_missing", Severity: "blocker", ResourceKey: id,
			Message: fmt.Sprintf("selected VM %s is not present in the VMware inventory", id),
		})
	}
	for _, id := range selectedVMIDs {
		topo.SelectedVMIDs = append(topo.SelectedVMIDs, id)
	}
	if len(selectedVMIDs) == 0 {
		ids := make([]string, 0, len(selected))
		for id := range selected {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		topo.SelectedVMIDs = ids
	}

	topo.Validation = ValidateRelationships(topo)
	topo.Findings = append(topo.Findings, topo.Validation.Findings...)

	sort.SliceStable(topo.Entities, func(i, j int) bool {
		if topo.Entities[i].Kind != topo.Entities[j].Kind {
			return kindOrder(topo.Entities[i].Kind) < kindOrder(topo.Entities[j].Kind)
		}
		return topo.Entities[i].ID < topo.Entities[j].ID
	})
	projectResources(&topo)
	for _, e := range topo.Entities {
		if e.Kind == KindVM {
			topo.DiagramCoverage = append(topo.DiagramCoverage, Key(KindVM, e.ID))
		}
	}
	return topo
}

// withReferencedInfrastructure adds clusters and switches that relationships or
// port groups name when the source export omitted the cluster or switch sheet.
// It works on a copy and leaves the discovery inventory unchanged.
func withReferencedInfrastructure(inv inventory.CanonicalInventory) inventory.CanonicalInventory {
	inv = CloneInventory(inv)
	known := map[string]bool{}
	clusterNames := map[string]bool{}
	switchNames := map[string]bool{}
	for _, e := range inv.Entities {
		known[e.ID] = true
		if e.Kind == inventory.KindCluster {
			clusterNames[e.Name+"\x00"+e.Datacenter] = true
		}
		if e.Kind == inventory.KindSwitch {
			switchNames[e.Name] = true
		}
	}
	addCluster := func(id, name, dc string) {
		if id == "" || known[id] {
			return
		}
		if name == "" {
			name = id
			if i := strings.LastIndex(id, "/"); i >= 0 {
				name = id[i+1:]
			}
		}
		inv.Entities = append(inv.Entities, inventory.CanonicalEntity{
			ID: id, Kind: inventory.KindCluster, Name: name, Datacenter: dc,
		})
		known[id] = true
		clusterNames[name+"\x00"+dc] = true
	}
	for _, rel := range inv.Relationships {
		if rel.Type == inventory.RelHostInCluster || rel.Type == inventory.RelVMInCluster {
			dc := ""
			name := ""
			for _, e := range inv.Entities {
				if e.ID == rel.From {
					dc = e.Datacenter
					name = e.Cluster
				}
			}
			addCluster(rel.To, name, dc)
		}
	}

	if inv.Extensions.VMware != nil {
		for _, h := range inv.Extensions.VMware.Hosts {
			if h.Network == nil {
				continue
			}
			for _, pg := range h.Network.PortGroups {
				if pg.VSwitch == "" || switchNames[pg.VSwitch] {
					continue
				}
				host := h.Name
				kind := "standard"
				for _, sw := range h.Network.VSwitches {
					if sw.Name == pg.VSwitch && sw.Type != "" {
						kind = sw.Type
					}
				}
				id := "switch/" + kind + "/" + pg.VSwitch + "/" + host
				if kind == "distributed" {
					id = "switch/" + kind + "/" + pg.VSwitch
					host = ""
				}
				if known[id] {
					switchNames[pg.VSwitch] = true
					continue
				}
				inv.Entities = append(inv.Entities, inventory.CanonicalEntity{
					ID: id, Kind: inventory.KindSwitch, Name: pg.VSwitch, Host: host, Datacenter: h.Datacenter,
				})
				inv.Extensions.VMware.Switches = append(inv.Extensions.VMware.Switches, inventory.Switch{
					Name: pg.VSwitch, Type: kind, Host: host,
				})
				known[id] = true
				switchNames[pg.VSwitch] = true
			}
		}
	}
	return inv
}

func entityFromCanonical(e inventory.CanonicalEntity) Entity {
	origin := ""
	notes := ""
	if hasUserTag(e) {
		origin = "USER"
	}
	for _, t := range e.Tags {
		if strings.HasPrefix(t, "notes:") {
			notes = strings.TrimPrefix(t, "notes:")
		}
	}
	ent := Entity{
		ID: e.ID, Kind: e.Kind, Name: e.Name, Origin: origin, Notes: notes,
		CPU: e.CPU, MemoryMiB: e.MemoryMiB, GuestOS: e.GuestOS, Firmware: e.Firmware,
		PowerState: e.PowerState, Datacenter: e.Datacenter, Cluster: e.Cluster, Host: e.Host,
		VLANID: e.VLANID, CapacityGB: e.CapacityGB, Disks: e.Disks, NICs: e.NICs,
		Aliases:  append([]string(nil), e.Aliases...),
		Template: e.Template, BootDiskSource: e.BootDiskSource,
	}
	if f := e.VMware; f != nil {
		ent.VMwareFactsKnown = true
		ent.GuestID, ent.Architecture = f.GuestID, f.Architecture
		ent.SecureBoot, ent.SecureBootKnown = f.SecureBoot, f.SecureBootKnown
		ent.HardwareVersion = f.HardwareVersion
		ent.ToolsStatus, ent.ToolsRunningStatus = f.ToolsStatus, f.ToolsRunningStatus
		ent.SnapshotCount, ent.PassthroughDevices = f.SnapshotCount, f.PassthroughDevices
		ent.CoresPerSocket = f.CoresPerSocket
	}
	return ent
}

// carryExtensionFacts fills compatibility facts for inventories collected
// before canonical entities stored VMware VM facts.
func carryExtensionFacts(ent *Entity, e inventory.CanonicalEntity, ext *inventory.VMwareInventoryExtension) {
	for _, vm := range ext.VMs {
		matched := false
		for _, a := range e.Aliases {
			if a != "" && (a == vm.Key || a == vm.InstanceUUID) {
				matched = true
				break
			}
		}
		if !matched && vm.Name != "" && vm.Name == e.Name && (vm.Datacenter == "" || e.Datacenter == "" || vm.Datacenter == e.Datacenter) {
			matched = true
		}
		if !matched {
			continue
		}
		ent.VMwareFactsKnown = true
		ent.GuestID, ent.Architecture = vm.GuestID, strings.ToLower(vm.Architecture)
		ent.HardwareVersion = vm.HardwareVersion
		ent.ToolsStatus, ent.ToolsRunningStatus = vm.ToolsStatus, vm.ToolsRunningStatus
		if vm.SecureBootKnown || vm.SecureBoot {
			sb := vm.SecureBoot
			ent.SecureBoot, ent.SecureBootKnown = &sb, true
		}
		if vm.SnapshotCount > 0 || vm.SnapshotsKnown {
			n := vm.SnapshotCount
			ent.SnapshotCount = &n
		}
		if vm.PassthroughDevices > 0 || vm.PassthroughKnown {
			n := vm.PassthroughDevices
			ent.PassthroughDevices = &n
		}
		if vm.CoresPerSocket > 0 {
			n := vm.CoresPerSocket
			ent.CoresPerSocket = &n
		}
		disks := append([]inventory.Disk(nil), ent.Disks...)
		for i := range disks {
			for _, d := range vm.Disks {
				if disks[i].ID == fmt.Sprintf("%s/disk/%d", e.ID, d.Key) && disks[i].RDMCompatibility == "" {
					disks[i].RDMCompatibility = d.RDMCompatibility
				}
			}
		}
		ent.Disks = disks
		nics := append([]inventory.NIC(nil), ent.NICs...)
		for i := range nics {
			for _, n := range vm.NICs {
				if nics[i].ID != fmt.Sprintf("%s/nic/%d", e.ID, n.Key) {
					continue
				}
				nics[i].Opaque = nics[i].Opaque || n.Opaque
				if n.Path != nil {
					nics[i].Trunk = nics[i].Trunk || n.Path.Trunk
					nics[i].PrivateVLAN = nics[i].PrivateVLAN || n.Path.PrivateVLAN
				}
			}
		}
		ent.NICs = nics
		return
	}
}

func hasUserTag(e inventory.CanonicalEntity) bool {
	for _, t := range e.Tags {
		if t == "origin:USER" {
			return true
		}
	}
	return false
}

func projectResources(topo *Topology) {
	counts := map[string]int{}
	for _, e := range topo.Entities {
		r := classic.Resource{
			ID: e.ID, Kind: e.Kind, Name: e.Name, Origin: e.Origin,
			OS: e.GuestOS, DataCenter: e.Datacenter, CPU: e.CPU, MemoryMB: e.MemoryMiB,
			CapacityGB: e.CapacityGB, Network: e.Network, VLANNumber: e.VLANID,
		}
		if e.VLANID != nil {
			r.VLANIDs = []string{fmt.Sprintf("%d", *e.VLANID)}
		}
		for _, n := range e.NICs {
			if n.VLANID != nil {
				r.VLANIDs = append(r.VLANIDs, fmt.Sprintf("%d", *n.VLANID))
			}
			if len(n.Addresses) > 0 && r.PrivateIP == "" {
				r.PrivateIP = strings.Split(n.Addresses[0], "/")[0]
			}
		}
		topo.Resources = append(topo.Resources, r)
		counts[e.Kind]++
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		topo.Categories = append(topo.Categories, classic.Category{Kind: k, Complete: true, Count: counts[k]})
	}
}

func dedupeRelationships(in []Relationship) []Relationship {
	seen := map[string]bool{}
	out := make([]Relationship, 0, len(in))
	for _, r := range in {
		k := r.From + "|" + r.To + "|" + r.Kind
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		return out[i].To < out[j].To
	})
	return out
}

func splitKey(key string) (string, string, bool) {
	i := strings.Index(key, ":")
	if i <= 0 || i == len(key)-1 {
		return "", "", false
	}
	return key[:i], key[i+1:], true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func kindOrder(kind string) int {
	order := []string{KindVCenter, KindDatacenter, KindCluster, KindHost, KindVM, KindDisk, KindDatastore, KindSwitch, KindNetwork, KindNIC}
	for i, k := range order {
		if k == kind {
			return i
		}
	}
	return len(order)
}
