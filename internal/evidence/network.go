package evidence

import (
	"sort"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func normalizeNetwork(resource *classic.Resource) error {
	if resource.ProviderManaged && resource.Kind != "router" {
		return ErrInvalid
	}
	if resource.OwnerAccountID < 0 {
		return ErrInvalid
	}
	if resource.ManagedService != nil && resource.Kind != "managed_service" {
		return ErrInvalid
	}
	if resource.Kind == "managed_service" {
		m := resource.ManagedService
		if m == nil || m.CloudAccountID == "" || m.CRN == "" || m.ServiceID == "" || m.Type != "service_instance" || resource.AccountID != 0 || resource.DataCenter != "" || len(resource.VLANIDs) > 0 {
			return ErrInvalid
		}
		for _, field := range []string{m.CloudAccountID, m.CRN, m.Region, m.ServiceID, m.PlanID, m.ResourceGroupID, m.State, m.Type, m.DeploymentCRN} {
			if !validXMLText(field) {
				return ErrInvalid
			}
		}
	}
	for _, ref := range resource.Attachments {
		if strings.TrimSpace(ref.ID) == "" || !validXMLText(ref.ID) || !validAttachment(resource.Kind, ref) {
			return ErrInvalid
		}
	}
	sort.Slice(resource.Attachments, func(i, j int) bool {
		a, b := resource.Attachments[i], resource.Attachments[j]
		return a.Kind+"\x00"+a.ID+"\x00"+a.Relation < b.Kind+"\x00"+b.ID+"\x00"+b.Relation
	})
	unique := resource.Attachments[:0]
	for _, ref := range resource.Attachments {
		if len(unique) == 0 || unique[len(unique)-1] != ref {
			unique = append(unique, ref)
		}
	}
	resource.Attachments = unique
	seen := map[string]classic.BackendMember{}
	for _, member := range resource.BackendMembers {
		if resource.Kind != "load_balancer" || member.ID == "" || member.Address == "" || !validXMLText(member.ID+member.Address+member.Status) {
			return ErrInvalid
		}
		if previous, ok := seen[member.ID]; ok && previous != member {
			return ErrInvalid
		}
		seen[member.ID] = member
	}
	resource.BackendMembers = nil
	for _, member := range seen {
		resource.BackendMembers = append(resource.BackendMembers, member)
	}
	sort.Slice(resource.BackendMembers, func(i, j int) bool {
		return resource.BackendMembers[i].ID < resource.BackendMembers[j].ID
	})
	return normalizeFirewallRules(resource)
}

// normalizeFirewallRules validates observed rule metadata. Rules are evidence only;
// they never create VPC policy or establish traffic.
func normalizeFirewallRules(resource *classic.Resource) error {
	if len(resource.FirewallRules) > 0 && resource.Kind != "firewall" {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, rule := range resource.FirewallRules {
		text := rule.ID + rule.Action + rule.Protocol + rule.Status + rule.SourceIPAddress + rule.SourceIPSubnetMask + rule.DestinationIPAddress + rule.DestinationIPSubnetMask
		if strings.TrimSpace(rule.ID) == "" || seen[rule.ID] || !validXMLText(text) || !validPort(rule.DestinationPortStart) || !validPort(rule.DestinationPortEnd) {
			return ErrInvalid
		}
		seen[rule.ID] = true
	}
	sort.Slice(resource.FirewallRules, func(i, j int) bool {
		return resource.FirewallRules[i].ID < resource.FirewallRules[j].ID
	})
	return nil
}

func validPort(port *int) bool {
	return port == nil || (*port >= 0 && *port <= 65535)
}

func validAttachment(source string, ref classic.ResourceReference) bool {
	switch source + "/" + ref.Relation + "/" + ref.Kind {
	case "vlan/primary_router/router", "vlan/attached_gateway/gateway", "vlan/protected_by/firewall", "gateway/protected_by/firewall", "gateway/gateway_member/hardware", "gateway/gateway_inside_vlan/vlan", "firewall/firewall_gateway/gateway",
		// Source Design overlay may record VM↔storage attachments that Classic cannot discover.
		"storage/attached_to/vm", "storage/attached_to/virtual_guest", "storage/attached_to/hardware",
		"vm/attached_to/storage", "virtual_guest/attached_to/storage", "hardware/attached_to/storage":
		return true
	default:
		return false
	}
}

// reconcileNetworkPlacement derives only a unique location from explicit links.
// It never treats a region or deployment CRN as a Classic datacenter.
func reconcileNetworkPlacement(inventory *classic.Inventory, indexes map[string]int) {
	for i := range inventory.Resources {
		r := &inventory.Resources[i]
		if (r.Kind == "gateway" || r.Kind == "firewall" || r.Kind == "adc") && r.PlacementSource == "observed_relationship" {
			r.DataCenter = ""
			r.PlacementSource = ""
		}
	}
	// Gateway placement depends on compute/VLAN facts; firewalls may depend on gateways.
	for _, kind := range []string{"gateway", "adc", "firewall"} {
		for i := range inventory.Resources {
			r := &inventory.Resources[i]
			if r.Kind != kind {
				continue
			}
			if r.DataCenter != "" {
				continue
			}
			location := ""
			consistent := true
			refs := append([]classic.ResourceReference{}, r.Attachments...)
			for _, id := range r.VLANIDs {
				refs = append(refs, classic.ResourceReference{Kind: "vlan", ID: id})
			}
			for _, ref := range refs {
				if r.Kind == "gateway" && ref.Kind == "firewall" {
					continue
				}
				j, ok := indexes[ref.Kind+":"+ref.ID]
				if !ok || inventory.Resources[j].DataCenter == "" {
					consistent = false
					continue
				}
				dc := inventory.Resources[j].DataCenter
				if location != "" && location != dc {
					consistent = false
				}
				location = dc
			}
			if consistent && location != "" {
				r.DataCenter = location
				r.PlacementSource = "observed_relationship"
			}
		}
	}
}

func networkPlacementConflict(resource classic.Resource, known map[string]classic.Resource) bool {
	if resource.Kind != "gateway" && resource.Kind != "firewall" && resource.Kind != "adc" {
		return false
	}
	locations := map[string]bool{}
	if resource.DataCenter != "" {
		locations[resource.DataCenter] = true
	}
	for _, id := range resource.VLANIDs {
		if dc := known["vlan:"+id].DataCenter; dc != "" {
			locations[dc] = true
		}
	}
	for _, ref := range resource.Attachments {
		if resource.Kind == "gateway" && ref.Kind == "firewall" {
			continue
		}
		if dc := known[ref.Kind+":"+ref.ID].DataCenter; dc != "" {
			locations[dc] = true
		}
	}
	return len(locations) > 1
}
