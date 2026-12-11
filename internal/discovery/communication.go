package discovery

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// CommunicationResult is the derive_communication tool output.
type CommunicationResult struct {
	Requirements []stageagent.CommunicationRequirement `json:"communication_requirements"`
	Blockers     []stageagent.Blocker                  `json:"blockers"`
	Warnings     []stageagent.Blocker                  `json:"warnings"`
	ConfirmedAbsent bool                               `json:"confirmed_absent"`
}

// DeriveCommunication builds requirements from operator inputs and/or observed evidence.
// It never invents flows. With neither evidence nor confirmation → MISSING_INFO blocker.
func DeriveCommunication(
	inputs []stageagent.CommunicationInput,
	noCommunicationConfirmed bool,
	inventory classic.Inventory,
	selectedVMs []string,
) CommunicationResult {
	reqs := []stageagent.CommunicationRequirement{}
	warnings := []stageagent.Blocker{}

	for i, in := range inputs {
		if strings.TrimSpace(in.From) == "" || strings.TrimSpace(in.To) == "" || strings.TrimSpace(in.Protocol) == "" || in.Port <= 0 {
			continue
		}
		reqs = append(reqs, stageagent.CommunicationRequirement{
			From: in.From, To: in.To, Protocol: strings.ToLower(in.Protocol),
			Port: in.Port, Purpose: in.Purpose,
			EvidenceRef: fmt.Sprintf("op-input-%d", i+1),
		})
	}

	// Observed evidence: allow rules between selected VM IPs (metadata only; cited).
	vmIPs := selectedVMIPIndex(inventory, selectedVMs)
	for _, r := range inventory.Resources {
		if r.Kind != "firewall" {
			continue
		}
		for ri, rule := range r.FirewallRules {
			if !strings.EqualFold(rule.Action, "allow") && !strings.EqualFold(rule.Action, "permit") {
				continue
			}
			if strings.EqualFold(rule.Status, "inactive") || strings.EqualFold(rule.Status, "disabled") {
				continue
			}
			proto := strings.ToLower(strings.TrimSpace(rule.Protocol))
			if proto == "" || proto == "any" {
				continue
			}
			port := 0
			if rule.DestinationPortEnd != nil {
				port = *rule.DestinationPortEnd
			}
			if port == 0 && rule.DestinationPortStart != nil {
				port = *rule.DestinationPortStart
			}
			if port <= 0 {
				continue
			}
			fromVM, toVM := matchFlow(vmIPs, rule.SourceIPAddress, rule.DestinationIPAddress)
			if fromVM == "" || toVM == "" || fromVM == toVM {
				continue
			}
			reqs = append(reqs, stageagent.CommunicationRequirement{
				From: fromVM, To: toVM, Protocol: proto, Port: port,
				Purpose:     "observed-firewall",
				EvidenceRef: fmt.Sprintf("fw-%s-rule-%d", r.ID, ri),
			})
		}
	}

	reqs = dedupeRequirements(reqs)

	if len(reqs) > 0 {
		return CommunicationResult{Requirements: reqs, Warnings: warnings}
	}
	if noCommunicationConfirmed {
		warnings = append(warnings, stageagent.Blocker{
			Code: "no_communication_confirmed", Severity: stageagent.SeverityWarning,
			Category: stageagent.CategoryMissingInfo, Message: "operator confirmed no VM communication flows",
			ResolvableBy: stageagent.ResolvableOperator,
		})
		return CommunicationResult{Requirements: []stageagent.CommunicationRequirement{}, Warnings: warnings, ConfirmedAbsent: true}
	}
	return CommunicationResult{
		Requirements: []stageagent.CommunicationRequirement{},
		Blockers: []stageagent.Blocker{{
			Code: "communication_missing", Severity: stageagent.SeverityBlocker,
			Category: stageagent.CategoryMissingInfo,
			Message:  "communication requirements required; supply flows or confirm none",
			ResolvableBy: stageagent.ResolvableOperator,
		}},
	}
}

func selectedVMIPIndex(inv classic.Inventory, selected []string) map[string]string {
	want := map[string]bool{}
	for _, id := range selected {
		want[normalizeVMID(id)] = true
	}
	out := map[string]string{} // ip -> vm id (as in selected list)
	for _, r := range inv.Resources {
		if r.Kind != "vm" && r.Kind != "virtual_guest" {
			continue
		}
		id := normalizeVMID(r.ID)
		if len(want) > 0 && !want[id] {
			continue
		}
		label := "vm-" + id
		for _, sel := range selected {
			if normalizeVMID(sel) == id {
				label = sel
				break
			}
		}
		if r.PrivateIP != "" {
			out[r.PrivateIP] = label
		}
		if r.PublicIP != "" {
			out[r.PublicIP] = label
		}
	}
	return out
}

func normalizeVMID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "vm-")
	id = strings.TrimPrefix(id, "virtual_guest:")
	return id
}

func matchFlow(vmIPs map[string]string, srcCIDR, dstCIDR string) (from, to string) {
	srcHost := hostFromCIDR(srcCIDR)
	dstHost := hostFromCIDR(dstCIDR)
	return vmIPs[srcHost], vmIPs[dstHost]
}

func hostFromCIDR(cidr string) string {
	cidr = strings.TrimSpace(cidr)
	if i := strings.IndexByte(cidr, '/'); i >= 0 {
		return cidr[:i]
	}
	return cidr
}

func dedupeRequirements(in []stageagent.CommunicationRequirement) []stageagent.CommunicationRequirement {
	seen := map[string]bool{}
	out := []stageagent.CommunicationRequirement{}
	for _, r := range in {
		key := r.From + "|" + r.To + "|" + r.Protocol + "|" + strconv.Itoa(r.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}
