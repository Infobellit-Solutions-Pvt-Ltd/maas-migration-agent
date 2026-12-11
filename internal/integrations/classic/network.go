package classic

import (
	"reflect"
	"sort"
	"strconv"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

// subnetQuery is opt-in. It reads account subnets with documented scalar fields and
// fixed relations only; subnet IP-address records are not requested.
func subnetQuery() querySpec {
	return querySpec{"subnet", "getSubnets", "mask[id,networkIdentifier,cidr,subnetType,routingTypeKeyName,boundRouterFlag,networkVlanId,datacenter[name],endPointIpAddress[ipAddress]]"}
}

// networkQueries uses documented, read-only SDK methods with explicit safe masks.
func networkQueries() []querySpec {
	return []querySpec{
		{"router", "getRouters", "mask[id,accountId,hostname,datacenter[name]]"},
		{"gateway", "getNetworkGateways", "mask[id,accountId,name,networkSpace,privateVlanId,publicVlanId,insideVlans[networkVlanId],members[id,hardwareId],networkFirewall[" + firewallMaskFields + "]]"},
		{"adc", "getApplicationDeliveryControllers", "mask[id,accountId,name,datacenter[name],managementIpAddress,networkVlan[id]]"},
		{"load_balancer", "getAllObjects", "mask[id,accountId,name,address,operatingStatus,datacenter[name],members[id,address,provisioningStatus]]"},
	}
}

// maxFirewallRules bounds one firewall's observed rule set. Larger sets are never truncated.
const maxFirewallRules = 1000

// firewallMaskFields is shared by every VLAN and gateway firewall read. Rule notes are excluded.
const firewallMaskFields = "id,accountId,fullyQualifiedDomainName,primaryIpAddress,datacenter[name],networkVlan[id],networkVlans[id],networkGateway[id],rules[id,orderValue,action,protocol,version,status,sourceIpAddress,sourceIpSubnetMask,sourceIpCidr,destinationIpAddress,destinationIpSubnetMask,destinationIpCidr,destinationPortRangeStart,destinationPortRangeEnd]"

type providerFirewall struct {
	ID, AccountID                              int64
	FullyQualifiedDomainName, PrimaryIPAddress string
	DataCenter                                 struct{ Name string }
	NetworkVlan                                struct{ ID int64 }
	NetworkVlans                               []struct{ ID int64 }
	NetworkGateway                             struct{ ID int64 }
	Rules                                      []providerFirewallRule
}

type providerFirewallRule struct {
	ID                                            int64
	OrderValue, Version                           *int
	Action, Protocol, Status                      string
	SourceIPAddress, SourceIPSubnetMask           string
	SourceIPCIDR                                  *int
	DestinationIPAddress, DestinationIPSubnetMask string
	DestinationIPCIDR                             *int
	DestinationPortRangeStart                     *int
	DestinationPortRangeEnd                       *int
}

func applyNetworkFacts(r *Resource, p providerResource) error {
	add := func(kind string, id int64, relation string) {
		if id > 0 {
			r.Attachments = append(r.Attachments, ResourceReference{Kind: kind, ID: strconv.FormatInt(id, 10), Relation: relation})
		}
	}
	if r.Kind == "router" {
		r.ProviderManaged = true
		r.OwnerAccountID = p.AccountID
	}
	if r.Kind == "vlan" {
		add("router", p.PrimaryRouter.ID, "primary_router")
		add("gateway", p.AttachedNetworkGateway.ID, "attached_gateway")
	}
	firewall := observedFirewall(p, r.Kind)
	if (r.Kind == "vlan" || r.Kind == "gateway") && firewall != nil {
		if firewall.ID <= 0 || (firewall.AccountID != 0 && firewall.AccountID != r.AccountID) {
			return integrations.Diagnostic("provider_identity_conflict")
		}
		add("firewall", firewall.ID, "protected_by")
	}

	if r.Kind == "gateway" {
		for _, id := range []int64{p.PrivateVlanID, p.PublicVlanID} {
			if id > 0 {
				r.VLANIDs = append(r.VLANIDs, strconv.FormatInt(id, 10))
			}
		}
		for _, v := range p.InsideVlans {
			if v.NetworkVlanID <= 0 {
				return integrations.Diagnostic("provider_identity_conflict")
			}
			add("vlan", v.NetworkVlanID, "gateway_inside_vlan")
		}
		for _, m := range p.Members {
			if m.ID <= 0 || m.HardwareID <= 0 {
				return integrations.Diagnostic("provider_identity_conflict")
			}
			add("hardware", m.HardwareID, "gateway_member")
		}
	}
	if r.Kind == "adc" {
		r.PrivateIP = p.ManagementIPAddress
	}
	if r.Kind == "load_balancer" {
		r.Name = p.Name
		r.Endpoint = p.Address
		r.Status = p.OperatingStatus
		seen := map[int64]bool{}
		for _, m := range p.Members {
			if m.ID <= 0 || seen[m.ID] || m.Address == "" {
				return integrations.Diagnostic("provider_identity_conflict")
			}
			seen[m.ID] = true
			r.BackendMembers = append(r.BackendMembers, BackendMember{ID: strconv.FormatInt(m.ID, 10), Address: m.Address, Status: m.ProvisioningStatus})
		}
	}
	return nil
}

// collectFirewalls extracts VLAN and gateway firewall metadata. Conflicting
// observations mark collection incomplete; they are never silently merged.
func collectFirewalls(inventory *Inventory, resources []Resource, firewallErr error) {
	category := Category{Kind: "firewall", Complete: true}
	for _, c := range inventory.Categories {
		if (c.Kind == "vlan" || c.Kind == "gateway") && !c.Complete {
			category.Complete = false
			category.ErrorCode, category.ErrorDescription = c.ErrorCode, c.ErrorDescription
		}
	}
	if firewallErr != nil && category.Complete {
		category.Complete = false
		category.ErrorCode = errorCode(firewallErr)
		category.ErrorDescription = errorDescription(firewallErr)
	}
	// Multiple VLANs can report the same firewall. Deduplicate only identical facts.
	seen := map[string]Resource{}
	for _, r := range resources {
		if previous, ok := seen[r.ID]; ok {
			if !reflect.DeepEqual(previous, r) {
				category.Complete = false
				category.ErrorCode = "provider_identity_conflict"
				category.ErrorDescription = errorDescription(integrations.Diagnostic(category.ErrorCode))
			}
			continue
		}
		seen[r.ID] = r
		inventory.Resources = append(inventory.Resources, r)
		category.Count++
	}
	inventory.Categories = append(inventory.Categories, category)
}

func observedFirewall(row providerResource, kind string) *providerFirewall {
	switch kind {
	case "vlan":
		return row.NetworkVlanFirewall
	case "gateway":
		return row.NetworkFirewall
	default:
		return nil
	}
}

func normalizeFirewall(f providerFirewall, account int64, apiKey string) (Resource, error) {
	r := Resource{Kind: "firewall", ID: strconv.FormatInt(f.ID, 10), AccountID: account, Name: f.FullyQualifiedDomainName, PublicIP: f.PrimaryIPAddress, DataCenter: f.DataCenter.Name}
	if len(f.Rules) > maxFirewallRules {
		return Resource{}, integrations.ErrLimit
	}
	seen := map[int64]bool{}
	for _, rule := range f.Rules {
		if rule.ID <= 0 || seen[rule.ID] {
			return Resource{}, integrations.Diagnostic("provider_identity_conflict")
		}
		seen[rule.ID] = true
		r.FirewallRules = append(r.FirewallRules, normalizeFirewallRule(rule))
	}
	sort.Slice(r.FirewallRules, func(i, j int) bool { return r.FirewallRules[i].ID < r.FirewallRules[j].ID })
	vlans := map[string]bool{}
	for _, v := range f.NetworkVlans {
		if v.ID > 0 {
			vlans[strconv.FormatInt(v.ID, 10)] = true
		}
	}
	if f.NetworkVlan.ID > 0 {
		vlans[strconv.FormatInt(f.NetworkVlan.ID, 10)] = true
	}
	for id := range vlans {
		r.VLANIDs = append(r.VLANIDs, id)
	}
	sort.Strings(r.VLANIDs)
	if f.NetworkGateway.ID > 0 {
		r.Attachments = append(r.Attachments, ResourceReference{Kind: "gateway", ID: strconv.FormatInt(f.NetworkGateway.ID, 10), Relation: "firewall_gateway"})
	}
	redactResource(&r, apiKey)
	return r, nil
}

func normalizeFirewallRule(rule providerFirewallRule) FirewallRule {
	return FirewallRule{
		ID:                      strconv.FormatInt(rule.ID, 10),
		OrderValue:              rule.OrderValue,
		Action:                  rule.Action,
		Protocol:                rule.Protocol,
		Version:                 rule.Version,
		Status:                  rule.Status,
		SourceIPAddress:         rule.SourceIPAddress,
		SourceIPSubnetMask:      rule.SourceIPSubnetMask,
		SourceIPCIDR:            rule.SourceIPCIDR,
		DestinationIPAddress:    rule.DestinationIPAddress,
		DestinationIPSubnetMask: rule.DestinationIPSubnetMask,
		DestinationIPCIDR:       rule.DestinationIPCIDR,
		DestinationPortStart:    rule.DestinationPortRangeStart,
		DestinationPortEnd:      rule.DestinationPortRangeEnd,
	}
}
