package targetdesign

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// EffectiveSubnets returns requested subnets, or the legacy single subnet.
func EffectiveSubnets(req Requirements) []SubnetRequirement {
	if len(req.Subnets) > 0 {
		out := make([]SubnetRequirement, len(req.Subnets))
		copy(out, req.Subnets)
		for i := range out {
			if out[i].ID == "" {
				out[i].ID = plannedID("subnet:" + req.Name + ":" + out[i].Name + ":" + out[i].CIDR)
			}
			if out[i].Name == "" {
				out[i].Name = fmt.Sprintf("subnet-%d", i+1)
			}
		}
		return out
	}
	if req.SubnetCIDR == "" {
		return nil
	}
	return []SubnetRequirement{{
		ID: plannedID("subnet:" + req.Name + ":" + req.SubnetCIDR), Name: req.Name + "-subnet",
		CIDR: req.SubnetCIDR, Zone: req.Placement.Zone,
	}}
}

func normalizeWorkloadKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" || strings.Contains(key, ":") {
		return key
	}
	return "vm:" + key
}

// AssignWorkloads maps each selected workload to a subnet.
// Explicit assignments win, then source VLAN membership, then the only subnet.
func AssignWorkloads(req Requirements, selected []classic.Resource) (map[string]string, []string) {
	subnets := EffectiveSubnets(req)
	assign := map[string]string{}
	problems := []string{}
	if len(subnets) == 0 {
		return assign, []string{"subnet_missing"}
	}
	ids := map[string]bool{}
	for _, s := range subnets {
		ids[s.ID] = true
		for _, w := range s.Workloads {
			key := normalizeWorkloadKey(w)
			if prev, ok := assign[key]; ok && prev != s.ID {
				problems = append(problems, "workload_assigned_twice:"+key)
			}
			assign[key] = s.ID
		}
	}
	byKey := map[string]classic.Resource{}
	keys := []string{}
	for _, r := range selected {
		key := r.Kind + ":" + r.ID
		byKey[key] = r
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		for _, key := range req.Selected {
			keys = append(keys, normalizeWorkloadKey(key))
		}
	}
	for _, key := range keys {
		if _, ok := assign[key]; ok {
			continue
		}
		if len(subnets) == 1 {
			assign[key] = subnets[0].ID
			continue
		}
		r := byKey[key]
		matched := ""
		matches := 0
		for _, s := range subnets {
			for _, vlan := range r.VLANIDs {
				if slices.Contains(s.SourceVLANIDs, vlan) {
					if matched != s.ID {
						matches++
					}
					matched = s.ID
				}
			}
			if r.VLANNumber != nil && slices.Contains(s.SourceVLANIDs, fmt.Sprintf("%d", *r.VLANNumber)) && matched != s.ID {
				matched = s.ID
				matches++
			}
		}
		if matches == 1 {
			assign[key] = matched
			continue
		}
		problems = append(problems, "workload_unassigned:"+key)
	}
	for key, subnetID := range assign {
		if !ids[subnetID] {
			problems = append(problems, "subnet_unknown:"+key)
		}
		if len(keys) > 0 && !slices.Contains(keys, key) {
			problems = append(problems, "assignment_unknown_workload:"+key)
		}
	}
	slices.Sort(problems)
	return assign, problems
}

// ValidateSubnets checks containment, overlap, canonical form, and capacity.
func ValidateSubnets(req Requirements, selected []classic.Resource) []string {
	if len(req.Subnets) == 0 {
		return nil
	}
	problems := []string{}
	parent, parentOK := prefix(req.AddressPrefix)
	subnets := EffectiveSubnets(req)
	prefixes := make([]netip.Prefix, len(subnets))
	valid := make([]bool, len(subnets))
	names := map[string]bool{}
	for i, s := range subnets {
		p, ok := prefix(s.CIDR)
		if !ok {
			problems = append(problems, "subnet_cidr_invalid:"+s.Name)
			continue
		}
		prefixes[i], valid[i] = p, true
		if parentOK && (parent.Bits() > p.Bits() || !parent.Contains(p.Addr())) {
			problems = append(problems, "subnet_outside_prefix:"+s.Name)
		}
		if names[s.Name] {
			problems = append(problems, "subnet_name_duplicate:"+s.Name)
		}
		names[s.Name] = true
		if s.Zone != "" && req.Placement.Zone != "" && s.Zone != req.Placement.Zone && !strings.HasPrefix(s.Zone, req.Placement.Region+"-") {
			problems = append(problems, "subnet_zone_invalid:"+s.Name)
		}
	}
	for i := range subnets {
		for j := i + 1; j < len(subnets); j++ {
			if valid[i] && valid[j] && prefixes[i].Overlaps(prefixes[j]) {
				problems = append(problems, "subnet_overlap:"+subnets[i].Name+","+subnets[j].Name)
			}
		}
	}
	assign, assignProblems := AssignWorkloads(req, selected)
	problems = append(problems, assignProblems...)
	counts := map[string]int{}
	for _, subnetID := range assign {
		counts[subnetID]++
	}
	for i, s := range subnets {
		if !valid[i] {
			continue
		}
		capacity := int64(1) << (32 - prefixes[i].Bits())
		if capacity-reservedSubnetAddresses < int64(counts[s.ID]) {
			problems = append(problems, "subnet_capacity:"+s.Name)
		}
	}
	return problems
}

// MapIPsMultiSubnet assigns addresses inside each workload's subnet.
func MapIPsMultiSubnet(req Requirements, selected []classic.Resource) MapIPsResult {
	if len(req.Subnets) == 0 {
		return MapIPs(MapIPsArgs{SubnetCIDR: req.SubnetCIDR, Selected: selected, Overrides: req.IPOverrides, SelectedIDs: req.Selected})
	}
	assign, problems := AssignWorkloads(req, selected)
	if len(problems) > 0 {
		return MapIPsResult{Blockers: []string{"ip_unmappable"}}
	}
	subnets := EffectiveSubnets(req)
	out := MapIPsResult{}
	for _, s := range subnets {
		ids := []string{}
		for _, key := range req.Selected {
			k := normalizeWorkloadKey(key)
			if assign[k] == s.ID {
				ids = append(ids, k)
			}
		}
		if len(ids) == 0 {
			for _, r := range selected {
				k := r.Kind + ":" + r.ID
				if assign[k] == s.ID && !slices.Contains(ids, k) {
					ids = append(ids, k)
				}
			}
		}
		overrides := []IPOverride{}
		for _, o := range req.IPOverrides {
			if assign[normalizeWorkloadKey(o.SourceResourceID)] == s.ID {
				overrides = append(overrides, o)
			}
		}
		part := MapIPs(MapIPsArgs{SubnetCIDR: s.CIDR, Selected: selected, Overrides: overrides, SelectedIDs: ids})
		if len(ids) == 0 {
			continue
		}
		if len(part.Blockers) > 0 {
			return MapIPsResult{Blockers: part.Blockers}
		}
		for i := range part.Mappings {
			part.Mappings[i].SubnetID = s.ID
		}
		out.Mappings = append(out.Mappings, part.Mappings...)
	}
	slices.SortFunc(out.Mappings, func(a, b IPMapping) int { return strings.Compare(a.SourceResourceID, b.SourceResourceID) })
	return out
}

func subnetACLFor(req Requirements, subnet SubnetRequirement) string {
	return plannedID("acl:" + req.Name + ":" + subnet.Name + ":" + subnet.CIDR)
}

// securityGroupFor returns the security group attached to a workload.
func securityGroupFor(req Requirements, key, subnetID string, multi bool) string {
	for _, g := range req.SecurityGroups {
		for _, w := range g.Workloads {
			if normalizeWorkloadKey(w) == key {
				return plannedID("sg:" + req.Name + ":" + g.Name)
			}
		}
	}
	if multi && len(req.SecurityGroups) == 0 {
		return plannedID("sg:" + req.Name + ":" + subnetID)
	}
	return plannedID(key) + "-sg"
}

func attachMultiSubnet(work *designWork, option *DesignSpec, aclRules []ACLRule) {
	req := work.result.Requirements
	multi := len(req.Subnets) > 1
	subnets := EffectiveSubnets(req)
	if len(req.Subnets) == 0 && len(req.SecurityGroups) == 0 {
		return
	}
	assign, _ := AssignWorkloads(req, work.selected)
	subnetByID := map[string]SubnetRequirement{}
	for _, s := range subnets {
		subnetByID[s.ID] = s
	}
	members := map[string][]string{}
	for i := range option.Workloads {
		w := &option.Workloads[i]
		w.SubnetID = assign[w.SourceKey]
		w.SecurityGroup = securityGroupFor(req, w.SourceKey, w.SubnetID, multi)
		members[w.SecurityGroup] = append(members[w.SecurityGroup], w.SourceKey)
	}
	option.Subnets = nil
	aclCount := 0
	for _, s := range subnets {
		sd := SubnetDesign{
			ID: s.ID, Name: s.Name, CIDR: s.CIDR, Zone: s.Zone,
			NetworkACL: subnetACLFor(req, s), Workloads: []string{},
			SourceVLANIDs: append([]string(nil), s.SourceVLANIDs...),
		}
		if sd.Zone == "" {
			sd.Zone = req.Placement.Zone
		}
		for _, w := range option.Workloads {
			if w.SubnetID == s.ID {
				sd.Workloads = append(sd.Workloads, w.SourceKey)
			}
		}
		if option.Controls == ControlsSGAndACL {
			sd.DefaultACLAction = "deny"
			sd.ACL = subnetACLRules(aclRules, s, subnets)
			aclCount += len(sd.ACL)
		}
		option.Subnets = append(option.Subnets, sd)
	}
	if len(option.Subnets) > 0 {
		option.SubnetCIDR = option.Subnets[0].CIDR
		option.NetworkACL = option.Subnets[0].NetworkACL
	}
	if option.Controls == ControlsSGAndACL {
		option.ACL = nil
		for _, s := range option.Subnets {
			option.ACL = append(option.ACL, s.ACL...)
		}
		_ = aclCount
	}
	groupIDs := make([]string, 0, len(members))
	for id := range members {
		groupIDs = append(groupIDs, id)
	}
	slices.Sort(groupIDs)
	option.SecurityGroupSet = nil
	for _, id := range groupIDs {
		name := id
		for _, g := range req.SecurityGroups {
			if plannedID("sg:"+req.Name+":"+g.Name) == id {
				name = g.Name
			}
		}
		for _, s := range subnets {
			if plannedID("sg:"+req.Name+":"+s.ID) == id {
				name = s.Name + "-sg"
			}
		}
		sg := SecurityGroupDesign{ID: id, Name: name, Workloads: members[id]}
		if work.sgPolicy != nil {
			sg.Rules = slices.Clone(work.sgPolicy.Rules)
		}
		option.SecurityGroupSet = append(option.SecurityGroupSet, sg)
	}
}

// subnetACLRules copies authored ACL rules and permits allowed traffic between subnets.
func subnetACLRules(base []ACLRule, subnet SubnetRequirement, all []SubnetRequirement) []ACLRule {
	out := make([]ACLRule, 0, len(base)+2*len(all))
	for i, r := range base {
		r.ID = fmt.Sprintf("%s-acl-%d", subnet.Name, i+1)
		out = append(out, r)
	}
	if len(all) < 2 {
		return out
	}
	n := len(out)
	for _, other := range all {
		if other.ID == subnet.ID {
			continue
		}
		allowed := false
		for _, r := range base {
			if r.Action == "deny" {
				continue
			}
			if cidrTouches(r.Source, other.CIDR) || cidrTouches(r.Destination, other.CIDR) || cidrTouches(r.Source, subnet.CIDR) || cidrTouches(r.Destination, subnet.CIDR) {
				allowed = true
			}
		}
		if !allowed {
			continue
		}
		n++
		out = append(out, ACLRule{
			ID: fmt.Sprintf("%s-acl-%d", subnet.Name, n), Action: "allow", Direction: "ingress", Protocol: "all",
			Source: other.CIDR, Destination: subnet.CIDR, Origin: "inter_subnet",
		})
		n++
		out = append(out, ACLRule{
			ID: fmt.Sprintf("%s-acl-%d", subnet.Name, n), Action: "allow", Direction: "egress", Protocol: "all",
			Source: subnet.CIDR, Destination: other.CIDR, Origin: "inter_subnet",
		})
	}
	// Keep default deny rules last.
	deny := []ACLRule{}
	rest := []ACLRule{}
	for _, r := range out {
		if r.Action == "deny" && r.Protocol == "all" && r.Source == "0.0.0.0/0" {
			deny = append(deny, r)
		} else {
			rest = append(rest, r)
		}
	}
	return append(rest, deny...)
}

func cidrTouches(value, cidr string) bool {
	if value == "" || cidr == "" {
		return false
	}
	p, ok := prefix(cidr)
	if !ok {
		return false
	}
	if other, ok := prefix(value); ok {
		return p.Overlaps(other)
	}
	addr, err := netip.ParseAddr(strings.Split(value, "/")[0])
	return err == nil && p.Contains(addr)
}
