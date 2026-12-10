package targetdesign

import (
	"fmt"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// ConvertFirewallArgs is the tool input for targetdesign.convert_firewall_rules.
type ConvertFirewallArgs struct {
	Resources  []classic.Resource
	Selected   []classic.Resource
	IPMappings []IPMapping
}

// ConvertFirewallResult holds translated SG rules and untranslated refs.
type ConvertFirewallResult struct {
	Rules        []PolicyRule       `json:"rules"`
	Untranslated []UntranslatedRule `json:"untranslated"`
	Warnings     []string           `json:"warnings,omitempty"`
}

// ConvertFirewallRules translates observed Classic firewall allow rules into SG allow rules.
func ConvertFirewallRules(args ConvertFirewallArgs) ConvertFirewallResult {
	ipBySource := map[string]string{}
	sourceByIP := map[string]string{}
	for _, m := range args.IPMappings {
		ipBySource[m.SourceResourceID] = m.TargetIP
		if m.SourceIP != "" {
			sourceByIP[m.SourceIP] = m.SourceResourceID
		}
	}
	selectedVLAN := map[string]bool{}
	for _, r := range args.Selected {
		for _, v := range r.VLANIDs {
			selectedVLAN[v] = true
		}
	}

	out := ConvertFirewallResult{Rules: []PolicyRule{}, Untranslated: []UntranslatedRule{}, Warnings: []string{}}
	for _, r := range args.Resources {
		if r.Kind != "firewall" {
			continue
		}
		attached := false
		for _, v := range r.VLANIDs {
			if selectedVLAN[v] {
				attached = true
				break
			}
		}
		if !attached && len(r.VLANIDs) == 0 {
			// Firewalls without VLAN binding still apply when they carry observed rules.
			attached = len(r.FirewallRules) > 0
		}
		if !attached {
			continue
		}
		for _, rule := range r.FirewallRules {
			ref := fmt.Sprintf("firewall:%s/rule:%s", r.ID, rule.ID)
			status := strings.ToLower(strings.TrimSpace(rule.Status))
			if status != "" && status != "active" {
				out.Warnings = append(out.Warnings, "inactive_firewall_rule_skipped")
				continue
			}
			action := strings.ToLower(strings.TrimSpace(rule.Action))
			if action == "deny" || action == "drop" || action == "reject" {
				out.Untranslated = append(out.Untranslated, UntranslatedRule{Ref: ref, Reason: "deny_not_supported"})
				continue
			}
			if action != "" && action != "allow" && action != "permit" && action != "accept" {
				out.Untranslated = append(out.Untranslated, UntranslatedRule{Ref: ref, Reason: "unknown_action"})
				continue
			}
			direction := inferDirection(rule)
			if direction == "" {
				out.Untranslated = append(out.Untranslated, UntranslatedRule{Ref: ref, Reason: "unknown_direction"})
				continue
			}
			proto := strings.ToLower(strings.TrimSpace(rule.Protocol))
			broadProto := false
			switch proto {
			case "tcp", "udp", "icmp":
			case "", "any", "*":
				proto = "all"
				broadProto = true
			default:
				out.Untranslated = append(out.Untranslated, UntranslatedRule{Ref: ref, Reason: "unsupported_protocol"})
				continue
			}
			srcCIDR := formatCIDR(rule.SourceIPAddress, rule.SourceIPCIDR, rule.SourceIPSubnetMask)
			dstCIDR := formatCIDR(rule.DestinationIPAddress, rule.DestinationIPCIDR, rule.DestinationIPSubnetMask)
			src := remapEndpoint(srcCIDR, ipBySource, sourceByIP)
			dst := remapEndpoint(dstCIDR, ipBySource, sourceByIP)
			portMin, portMax := 0, 0
			if rule.DestinationPortStart != nil {
				portMin = *rule.DestinationPortStart
				portMax = portMin
				if rule.DestinationPortEnd != nil {
					portMax = *rule.DestinationPortEnd
				}
			}
			broad := broadProto || src == "0.0.0.0/0" || dst == "0.0.0.0/0"
			out.Rules = append(out.Rules, PolicyRule{
				Direction: direction, Protocol: proto, PortMin: portMin, PortMax: portMax,
				Source: src, Destination: dst, Reason: "firewall", Origin: OriginFirewallRule,
				SourceRuleRefs: []string{ref}, Broad: broad,
			})
		}
	}
	return out
}

func inferDirection(rule classic.FirewallRule) string {
	// Classic SoftLayer rules are typically inbound filters on VLAN firewalls.
	// Without an explicit direction field, treat present destination ports as ingress.
	if rule.DestinationPortStart != nil || rule.DestinationIPAddress != "" {
		return "ingress"
	}
	if rule.SourceIPAddress != "" {
		return "ingress"
	}
	return ""
}

func remapEndpoint(cidr string, ipBySource, sourceByIP map[string]string) string {
	if cidr == "" {
		return "0.0.0.0/0"
	}
	ip := cidr
	bits := ""
	if i := strings.IndexByte(cidr, '/'); i >= 0 {
		ip, bits = cidr[:i], cidr[i:]
	}
	if key, ok := sourceByIP[ip]; ok {
		if tip := ipBySource[key]; tip != "" {
			if bits == "/32" || bits == "" {
				return "vsi:" + key
			}
			return tip + bits
		}
	}
	return cidr
}
