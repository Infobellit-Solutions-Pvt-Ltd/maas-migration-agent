package sourcedesign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

const maxOverlayItems = 200

var correctableFields = map[string]bool{
	"os_name": true, "os": true, "os_version": true,
	"public_ip": true, "private_ip": true,
	"disk_capacity": true, "capacity_gb": true,
	"relations": true, "vlan_ids": true, "subnet_ids": true, "storage_volume_ids": true,
}

var identityFields = map[string]bool{
	"id": true, "account": true, "account_id": true, "kind": true,
}

// OverlayResult is the inventory copy after applying user overlay mutations.
type OverlayResult struct {
	Inventory      classic.Inventory
	OverlayApplied []OverlayApplied
	OverlayHash    string
	Blockers       []stageagent.Blocker
	Findings       []Finding
}

// ApplyOverlay copies inventory and applies overlay additions/corrections.
// The source Discovery inventory is never mutated.
func ApplyOverlay(ctx context.Context, inventory classic.Inventory, overlay stageagent.Overlay, selectedVMIDs []string) (OverlayResult, error) {
	if err := ctx.Err(); err != nil {
		return OverlayResult{}, err
	}
	out := OverlayResult{Inventory: cloneInventory(inventory), OverlayApplied: []OverlayApplied{}, Findings: []Finding{}, Blockers: []stageagent.Blocker{}}
	if overlay.OverlayItemCount() > maxOverlayItems {
		out.Blockers = append(out.Blockers, stageagent.Blocker{
			Code: "overlay_conflict", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "overlay exceeds 200 items", ResolvableBy: stageagent.ResolvableOperator,
		})
		return out, nil
	}
	known := map[string]int{}
	for i, r := range out.Inventory.Resources {
		known[ResourceKey(r)] = i
	}
	ovHash, err := HashOverlay(overlay)
	if err != nil {
		return OverlayResult{}, err
	}
	out.OverlayHash = ovHash

	for _, c := range overlay.Corrections {
		if err := ctx.Err(); err != nil {
			return OverlayResult{}, err
		}
		if c.Reason == "" || c.ResourceKey == "" || c.Field == "" {
			out.Blockers = append(out.Blockers, overlayConflict("", "correction missing resource_key, field, or reason"))
			continue
		}
		if identityFields[strings.ToLower(c.Field)] {
			out.Blockers = append(out.Blockers, overlayConflict(c.ResourceKey, "identity fields cannot be corrected"))
			continue
		}
		if !correctableFields[strings.ToLower(c.Field)] {
			out.Blockers = append(out.Blockers, overlayConflict(c.ResourceKey, "field is not correctable"))
			continue
		}
		idx, ok := known[c.ResourceKey]
		if !ok {
			out.Blockers = append(out.Blockers, overlayConflict(c.ResourceKey, "correction references unknown resource"))
			continue
		}
		before := hashResource(out.Inventory.Resources[idx])
		if err := applyCorrection(&out.Inventory.Resources[idx], c); err != nil {
			out.Blockers = append(out.Blockers, overlayConflict(c.ResourceKey, err.Error()))
			continue
		}
		out.Inventory.Resources[idx].Origin = OriginUSER
		after := hashResource(out.Inventory.Resources[idx])
		out.OverlayApplied = append(out.OverlayApplied, OverlayApplied{
			ResourceKey: c.ResourceKey, Field: c.Field, Kind: "correction", Action: "correct",
			Origin: OriginUSER, BeforeHash: before, AfterHash: after, Reason: c.Reason,
		})
	}

	for _, comp := range overlay.AddedComponents {
		if err := ctx.Err(); err != nil {
			return OverlayResult{}, err
		}
		if comp.Reason == "" || comp.ID == "" || comp.Kind == "" {
			out.Blockers = append(out.Blockers, overlayConflict("", "added component missing id, kind, or reason"))
			continue
		}
		if !classic.IsInventoryKind(comp.Kind) && comp.Kind != "network_storage" {
			out.Blockers = append(out.Blockers, overlayConflict(comp.Kind+":"+comp.ID, "unsupported overlay kind"))
			continue
		}
		kind := comp.Kind
		if kind == "network_storage" {
			kind = "storage"
		}
		key := kind + ":" + comp.ID
		if _, exists := known[key]; exists {
			out.Blockers = append(out.Blockers, overlayConflict(key, "overlay component collides with existing resource"))
			continue
		}
		r := classic.Resource{
			ID: keyID(comp.ID), Kind: kind, Name: comp.Name, Origin: OriginUSER,
		}
		if accountIDFromInventory(out.Inventory) > 0 {
			r.AccountID = accountIDFromInventory(out.Inventory)
		}
		applyAttributes(&r, comp.Attributes)
		for _, rel := range comp.Relations {
			// Inherit datacenter from related workload when overlay omits it.
			if r.DataCenter == "" && rel.Target != "" {
				if tidx, ok := known[rel.Target]; ok && out.Inventory.Resources[tidx].DataCenter != "" {
					r.DataCenter = out.Inventory.Resources[tidx].DataCenter
				}
			}
			if rel.Target == "" {
				out.Blockers = append(out.Blockers, overlayConflict(key, "relation missing target"))
				continue
			}
			if _, ok := known[rel.Target]; !ok {
				// Allow relating to another overlay component added earlier in this pass.
				found := false
				for _, a := range out.OverlayApplied {
					if a.ResourceKey == rel.Target && a.Kind == "component" {
						found = true
						break
					}
				}
				if !found {
					out.Blockers = append(out.Blockers, overlayConflict(key, "relation references unknown resource"))
					continue
				}
			}
			parts := strings.SplitN(rel.Target, ":", 2)
			if len(parts) != 2 {
				out.Blockers = append(out.Blockers, overlayConflict(key, "relation target must be kind:id"))
				continue
			}
			relation := rel.Type
			if relation == "" {
				relation = "attached_to"
			}
			r.Attachments = append(r.Attachments, classic.ResourceReference{Kind: parts[0], ID: parts[1], Relation: relation})
			// Mirror attachment onto the target workload (evidence allows vm/attached_to/storage).
			// Do not set StorageVolumeIDs on VMs — Normalize rejects that shape.
			if kind == "storage" && (parts[0] == "vm" || parts[0] == "virtual_guest" || parts[0] == "hardware") {
				if tidx, ok := known[rel.Target]; ok {
					out.Inventory.Resources[tidx].Attachments = append(out.Inventory.Resources[tidx].Attachments, classic.ResourceReference{
						Kind: kind, ID: r.ID, Relation: relation,
					})
				}
			}
		}
		before := ""
		out.Inventory.Resources = append(out.Inventory.Resources, r)
		known[key] = len(out.Inventory.Resources) - 1
		after := hashResource(r)
		out.OverlayApplied = append(out.OverlayApplied, OverlayApplied{
			ResourceKey: key, Kind: "component", Action: "add", Origin: OriginUSER,
			BeforeHash: before, AfterHash: after, Reason: comp.Reason,
		})
	}
	rebuildCategories(&out.Inventory)

	out.Findings = append(out.Findings, storageAttachmentFindings(out.Inventory, selectedVMIDs)...)
	sort.Slice(out.OverlayApplied, func(i, j int) bool {
		if out.OverlayApplied[i].ResourceKey != out.OverlayApplied[j].ResourceKey {
			return out.OverlayApplied[i].ResourceKey < out.OverlayApplied[j].ResourceKey
		}
		return out.OverlayApplied[i].Field < out.OverlayApplied[j].Field
	})
	return out, nil
}

// HashOverlay returns a stable sha256 of the overlay payload.
func HashOverlay(overlay stageagent.Overlay) (string, error) {
	b, err := json.Marshal(overlay)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// ComposeInputHash combines pinned Discovery inventory hash with overlay hash.
func ComposeInputHash(discoveryInventoryHash, overlayHash string) string {
	if overlayHash == "" || overlayHash == emptyOverlayHash() {
		return discoveryInventoryHash
	}
	sum := sha256.Sum256([]byte(discoveryInventoryHash + "\n" + overlayHash))
	return hex.EncodeToString(sum[:])
}

func emptyOverlayHash() string {
	h, _ := HashOverlay(stageagent.Overlay{})
	return h
}

func overlayConflict(resourceKey, message string) stageagent.Blocker {
	return stageagent.Blocker{
		Code: "overlay_conflict", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
		ResourceKey: resourceKey, Message: message, ResolvableBy: stageagent.ResolvableOperator,
	}
}

func applyCorrection(r *classic.Resource, c stageagent.OverlayCorrection) error {
	switch strings.ToLower(c.Field) {
	case "os_name", "os":
		r.OS = fmt.Sprint(c.Value)
	case "os_version":
		r.OSVersion = fmt.Sprint(c.Value)
	case "public_ip":
		r.PublicIP = fmt.Sprint(c.Value)
	case "private_ip":
		r.PrivateIP = fmt.Sprint(c.Value)
	case "capacity_gb":
		f, err := toFloat(c.Value)
		if err != nil {
			return fmt.Errorf("invalid capacity_gb")
		}
		r.CapacityGB = &f
	case "disk_capacity":
		f, err := toFloat(c.Value)
		if err != nil {
			return fmt.Errorf("invalid disk_capacity")
		}
		if len(r.Disks) == 0 {
			r.Disks = []classic.Disk{{ID: "disk-overlay", CapacityGB: &f}}
		} else {
			r.Disks[0].CapacityGB = &f
		}
	case "vlan_ids":
		ids, err := toStringSlice(c.Value)
		if err != nil {
			return err
		}
		r.VLANIDs = ids
	case "subnet_ids":
		ids, err := toStringSlice(c.Value)
		if err != nil {
			return err
		}
		r.SubnetIDs = ids
	case "storage_volume_ids":
		ids, err := toStringSlice(c.Value)
		if err != nil {
			return err
		}
		r.StorageVolumeIDs = ids
	case "relations":
		b, err := json.Marshal(c.Value)
		if err != nil {
			return fmt.Errorf("invalid relations")
		}
		var refs []classic.ResourceReference
		if err := json.Unmarshal(b, &refs); err != nil {
			return fmt.Errorf("invalid relations")
		}
		for i := range refs {
			refs[i].Relation = coalesce(refs[i].Relation, "attached_to")
		}
		r.Attachments = append(r.Attachments, refs...)
	default:
		return fmt.Errorf("field is not correctable")
	}
	return nil
}

func applyAttributes(r *classic.Resource, attrs map[string]any) {
	if attrs == nil {
		return
	}
	if v, ok := attrs["capacity_gb"]; ok {
		if f, err := toFloat(v); err == nil {
			r.CapacityGB = &f
		}
	}
	if v, ok := attrs["datacenter"]; ok {
		r.DataCenter = fmt.Sprint(v)
	}
	if v, ok := attrs["os"]; ok {
		r.OS = fmt.Sprint(v)
	}
	if v, ok := attrs["os_version"]; ok {
		r.OSVersion = fmt.Sprint(v)
	}
	if v, ok := attrs["private_ip"]; ok {
		r.PrivateIP = fmt.Sprint(v)
	}
	if v, ok := attrs["public_ip"]; ok {
		r.PublicIP = fmt.Sprint(v)
	}
}

func storageAttachmentFindings(inv classic.Inventory, selectedVMIDs []string) []Finding {
	findings := []Finding{}
	for _, id := range selectedVMIDs {
		vm := findSelectedVM(inv, id)
		if vm == nil {
			continue
		}
		if len(vm.StorageVolumeIDs) == 0 && !hasStorageAttachment(*vm) {
			findings = append(findings, Finding{
				Code: "storage_attachment_unverified", ResourceKey: ResourceKey(*vm),
				Message: "VM-to-storage attachment is not discoverable; supply via overlay",
				Severity: "warning",
			})
		}
	}
	return findings
}

func hasStorageAttachment(r classic.Resource) bool {
	for _, a := range r.Attachments {
		if a.Kind == "storage" {
			return true
		}
	}
	return false
}

// HasStorageMembership reports whether topology links the VM to storage.
func HasStorageMembership(topo Topology, vm classic.Resource) bool {
	key := ResourceKey(vm)
	if hasStorageAttachment(vm) || len(vm.StorageVolumeIDs) > 0 {
		return true
	}
	for _, rel := range topo.Relationships {
		if rel.From == key && (strings.HasPrefix(rel.To, "storage:") || strings.Contains(rel.Kind, "storage")) {
			return true
		}
		if rel.To == key && strings.HasPrefix(rel.From, "storage:") {
			return true
		}
	}
	return false
}

func findSelectedVM(inv classic.Inventory, vmID string) *classic.Resource {
	want := normalizeVMID(vmID)
	for i := range inv.Resources {
		r := &inv.Resources[i]
		if (r.Kind == "vm" || r.Kind == "virtual_guest") && normalizeVMID(r.ID) == want {
			return r
		}
	}
	return nil
}

func normalizeVMID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "vm-")
	id = strings.TrimPrefix(id, "virtual_guest:")
	id = strings.TrimPrefix(id, "vm:")
	return id
}

// HighlightKeys returns resource keys for selected VMs and their VLAN/subnet/IP/storage neighbors.
func HighlightKeys(inv classic.Inventory, selectedVMIDs []string) []string {
	return sortedKeys(highlightKeySet(inv, selectedVMIDs))
}

// NeighborhoodKeys extends HighlightKeys with datacenter routers, gateways tied to
// selected VLANs, and load balancers linked to selected VMs or VLANs — enough for a
// readable Classic Architecture page without drawing the full inventory.
func NeighborhoodKeys(inv classic.Inventory, selectedVMIDs []string) []string {
	if len(selectedVMIDs) == 0 {
		return nil
	}
	set := highlightKeySet(inv, selectedVMIDs)
	dcs := map[string]bool{}
	vlanIDs := map[string]bool{}
	vmIDs := map[string]bool{}
	for _, id := range selectedVMIDs {
		vm := findSelectedVM(inv, id)
		if vm == nil {
			continue
		}
		vmIDs[vm.ID] = true
		if vm.DataCenter != "" {
			dcs[vm.DataCenter] = true
		}
		for _, vid := range vm.VLANIDs {
			vlanIDs[vid] = true
		}
	}
	for _, r := range inv.Resources {
		switch r.Kind {
		case "router":
			if dcs[r.DataCenter] || routerTouchesVLANs(r, vlanIDs) {
				set[ResourceKey(r)] = true
			}
		case "gateway":
			if gatewayTouchesVLANs(r, vlanIDs) {
				set[ResourceKey(r)] = true
			}
		case "load_balancer", "adc":
			if lbTouchesSelection(r, vmIDs, vlanIDs) {
				set[ResourceKey(r)] = true
			}
		}
	}
	return sortedKeys(set)
}

// TopologyForDiagram returns a topology suitable for Render + validateArtifact when
// SelectedVMIDs is set: Classic neighborhood only (no unrelated managed services).
// The caller's Result.Topology should remain the full inventory for handoff/stagevalidate.
func TopologyForDiagram(ctx context.Context, t Topology) (Topology, error) {
	if len(t.SelectedVMIDs) == 0 {
		return t, nil
	}
	if err := ctx.Err(); err != nil {
		return Topology{}, err
	}
	inv := classic.Inventory{Resources: t.Resources, Categories: t.Categories}
	keep := map[string]bool{}
	for _, k := range NeighborhoodKeys(inv, t.SelectedVMIDs) {
		keep[k] = true
	}
	if len(keep) == 0 {
		return t, nil
	}
	resources := make([]classic.Resource, 0, len(keep))
	complete := map[string]bool{}
	for _, c := range t.Categories {
		complete[c.Kind] = c.Complete
	}
	for _, r := range t.Resources {
		key := ResourceKey(r)
		if !keep[key] {
			continue
		}
		// Tasks Classic view: never pull managed_service onto the diagram scope.
		if r.Kind == "managed_service" || r.ManagedService != nil {
			continue
		}
		resources = append(resources, r)
	}
	counts := map[string]int{}
	for _, r := range resources {
		counts[r.Kind]++
	}
	categories := make([]classic.Category, 0, len(counts))
	for kind, n := range counts {
		categories = append(categories, classic.Category{Kind: kind, Complete: complete[kind] || true, Count: n})
	}
	sort.Slice(categories, func(i, j int) bool { return categories[i].Kind < categories[j].Kind })

	rels, _, err := observedRelationships(ctx, resources)
	if err != nil {
		return Topology{}, err
	}
	findings := make([]Finding, 0, len(t.Findings))
	for _, f := range t.Findings {
		if f.ResourceKey != "" && !keep[f.ResourceKey] {
			continue
		}
		// Drop findings that pointed only at filtered managed/unrelated resources.
		if f.ResourceKey != "" {
			still := false
			for _, r := range resources {
				if ResourceKey(r) == f.ResourceKey {
					still = true
					break
				}
			}
			if !still {
				continue
			}
		}
		findings = append(findings, f)
	}
	highlighted := make([]string, 0, len(t.Highlighted))
	for _, k := range t.Highlighted {
		if keep[k] {
			highlighted = append(highlighted, k)
		}
	}
	return Topology{
		Review:        t.Review,
		Resources:     resources,
		Categories:    categories,
		Relationships: rels,
		Findings:      findings,
		SelectedVMIDs: append([]string(nil), t.SelectedVMIDs...),
		Highlighted:   highlighted,
	}, nil
}

func highlightKeySet(inv classic.Inventory, selectedVMIDs []string) map[string]bool {
	set := map[string]bool{}
	for _, id := range selectedVMIDs {
		vm := findSelectedVM(inv, id)
		if vm == nil {
			continue
		}
		set[ResourceKey(*vm)] = true
		for _, vlan := range vm.VLANIDs {
			set["vlan:"+vlan] = true
		}
		for _, subnet := range vm.SubnetIDs {
			set["subnet:"+subnet] = true
		}
		for _, sid := range vm.StorageVolumeIDs {
			set["storage:"+sid] = true
		}
		for _, a := range vm.Attachments {
			set[a.Kind+":"+a.ID] = true
		}
		for _, r := range inv.Resources {
			if r.Kind != "subnet" {
				continue
			}
			for _, vlan := range r.VLANIDs {
				if set["vlan:"+vlan] {
					set[ResourceKey(r)] = true
				}
			}
		}
	}
	return set
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func routerTouchesVLANs(r classic.Resource, vlanIDs map[string]bool) bool {
	for _, vid := range r.VLANIDs {
		if vlanIDs[vid] {
			return true
		}
	}
	for _, a := range r.Attachments {
		if a.Kind == "vlan" && vlanIDs[a.ID] {
			return true
		}
	}
	return false
}

func gatewayTouchesVLANs(r classic.Resource, vlanIDs map[string]bool) bool {
	return routerTouchesVLANs(r, vlanIDs)
}

func lbTouchesSelection(r classic.Resource, vmIDs, vlanIDs map[string]bool) bool {
	for _, vid := range r.VLANIDs {
		if vlanIDs[vid] {
			return true
		}
	}
	for _, a := range r.Attachments {
		if a.Kind == "vlan" && vlanIDs[a.ID] {
			return true
		}
		if (a.Kind == "vm" || a.Kind == "virtual_guest") && vmIDs[a.ID] {
			return true
		}
	}
	for _, m := range r.BackendMembers {
		if vmIDs[m.ID] {
			return true
		}
	}
	return false
}

func cloneInventory(inv classic.Inventory) classic.Inventory {
	b, _ := json.Marshal(inv)
	var out classic.Inventory
	_ = json.Unmarshal(b, &out)
	if out.Resources == nil {
		out.Resources = []classic.Resource{}
	}
	return out
}

func hashResource(r classic.Resource) string {
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func accountIDFromInventory(inv classic.Inventory) int64 {
	for _, r := range inv.Resources {
		if r.AccountID > 0 {
			return r.AccountID
		}
	}
	return 0
}

func rebuildCategories(inv *classic.Inventory) {
	counts := map[string]int{}
	for _, r := range inv.Resources {
		counts[r.Kind]++
	}
	// Keep prior categories (including complete count=0 kinds from IMPORT).
	// Dropping those makes evidence.Evaluate emit inventory_incomplete blockers.
	seen := map[string]bool{}
	out := make([]classic.Category, 0, len(inv.Categories)+len(counts))
	for _, c := range inv.Categories {
		c.Count = counts[c.Kind]
		out = append(out, c)
		seen[c.Kind] = true
	}
	for kind, n := range counts {
		if seen[kind] {
			continue
		}
		out = append(out, classic.Category{Kind: kind, Complete: true, Count: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	inv.Categories = out
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func keyID(id string) string {
	if i := strings.LastIndex(id, ":"); i >= 0 {
		return id[i+1:]
	}
	return id
}

func toFloat(v any) (float64, error) {
	switch t := v.(type) {
	case float64:
		return t, nil
	case float32:
		return float64(t), nil
	case int:
		return float64(t), nil
	case int64:
		return float64(t), nil
	case json.Number:
		return t.Float64()
	case string:
		return strconv.ParseFloat(t, 64)
	default:
		return 0, fmt.Errorf("not a number")
	}
}

func toStringSlice(v any) ([]string, error) {
	switch t := v.(type) {
	case []string:
		return append([]string(nil), t...), nil
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, fmt.Sprint(x))
		}
		return out, nil
	case string:
		if t == "" {
			return []string{}, nil
		}
		return []string{t}, nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("invalid string list")
		}
		var out []string
		if err := json.Unmarshal(b, &out); err != nil {
			return nil, fmt.Errorf("invalid string list")
		}
		return out, nil
	}
}

func coalesce(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
