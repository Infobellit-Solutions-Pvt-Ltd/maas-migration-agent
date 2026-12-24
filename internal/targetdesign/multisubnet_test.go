package targetdesign

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestMultiSubnetDesignPlacesWorkloadsWithSecurityGroupsAndNACLs(t *testing.T) {
	input := fixture(t, func(resources []classic.Resource) {
		resources[1].VLANIDs = []string{"20"}
	})
	input.Requirements.Controls = ControlsSGAndACL
	input.Requirements.Subnets = []SubnetRequirement{
		{Name: "web", CIDR: "10.100.1.0/24", SourceVLANIDs: []string{"10"}},
		{Name: "db", CIDR: "10.100.2.0/24", SourceVLANIDs: []string{"20"}},
	}
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "PASS" {
		t.Fatalf("status %s rules %+v blockers %v", result.Status, result.Rules, result.Blockers)
	}
	if len(result.Options) == 0 {
		t.Fatal("no options")
	}
	subnetOf := map[string]string{}
	for _, m := range result.IPMappings {
		if m.SubnetID == "" {
			t.Fatalf("mapping missing subnet: %+v", m)
		}
		subnetOf[m.SourceResourceID] = m.TargetIP
	}
	webIP := netip.MustParseAddr(subnetOf["vm:1"])
	dbIP := netip.MustParseAddr(subnetOf["vm:2"])
	if !netip.MustParsePrefix("10.100.1.0/24").Contains(webIP) || !netip.MustParsePrefix("10.100.2.0/24").Contains(dbIP) {
		t.Fatalf("IPs not placed by VLAN: %v", subnetOf)
	}
	sawACL := false
	for _, opt := range result.Options {
		if len(opt.Subnets) != 2 {
			t.Fatalf("%s subnets = %d", opt.ID, len(opt.Subnets))
		}
		if len(opt.SecurityGroupSet) < 2 {
			t.Fatalf("%s security groups = %d", opt.ID, len(opt.SecurityGroupSet))
		}
		groups := map[string]bool{}
		for _, w := range opt.Workloads {
			if w.SubnetID == "" {
				t.Fatalf("workload %s missing subnet", w.SourceKey)
			}
			groups[w.SecurityGroup] = true
		}
		if opt.Controls == ControlsSGAndACL {
			sawACL = true
			for _, s := range opt.Subnets {
				if s.NetworkACL == "" || len(s.ACL) == 0 || s.DefaultACLAction != "deny" {
					t.Fatalf("subnet %s missing NACL: %+v", s.Name, s)
				}
			}
			if opt.Subnets[0].NetworkACL == opt.Subnets[1].NetworkACL {
				t.Fatal("subnets share one NACL id")
			}
			if !strings.Contains(opt.Drawio, "10.100.2.0/24") || !strings.Contains(opt.Diagram, "10.100.2.0/24") {
				t.Fatal("diagram missing second subnet")
			}
			if !strings.Contains(opt.Diagram, "Subnet: web") || !strings.Contains(opt.Diagram, "Subnet: db") {
				t.Fatal("diagram missing nested subnet containers")
			}
			if !strings.Contains(opt.Drawio, "parent=\"vpc\"") {
				t.Fatal("drawio missing nested subnet swimlanes")
			}
		}
	}
	if !sawACL {
		t.Fatal("SG_AND_ACL option missing")
	}
	if !strings.Contains(result.Report, "2 subnet(s)") {
		t.Fatalf("report shape: %s", result.Report)
	}
}

func TestMultiSubnetRejectsOverlapOutsidePrefixAndCapacity(t *testing.T) {
	cases := []struct {
		name    string
		subnets []SubnetRequirement
	}{
		{"overlap", []SubnetRequirement{{Name: "a", CIDR: "10.100.1.0/24", Workloads: []string{"vm:1"}}, {Name: "b", CIDR: "10.100.1.0/25", Workloads: []string{"vm:2"}}}},
		{"outside", []SubnetRequirement{{Name: "a", CIDR: "10.100.1.0/24", Workloads: []string{"vm:1"}}, {Name: "b", CIDR: "10.200.2.0/24", Workloads: []string{"vm:2"}}}},
		{"capacity", []SubnetRequirement{{Name: "a", CIDR: "10.100.1.0/30", Workloads: []string{"vm:1", "vm:2"}}, {Name: "b", CIDR: "10.100.2.0/24"}}},
		{"noncanonical", []SubnetRequirement{{Name: "a", CIDR: "10.100.1.1/24", Workloads: []string{"vm:1"}}, {Name: "b", CIDR: "10.100.2.0/24", Workloads: []string{"vm:2"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := fixture(t)
			input.Requirements.Subnets = tc.subnets
			result, err := agent(t, config()).Generate(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if result.Status != "BLOCK" && result.Status != "NEEDS_INPUT" {
				t.Fatalf("status = %s, want rejection", result.Status)
			}
		})
	}
}

func TestSingleSubnetRequirementsRemainSupported(t *testing.T) {
	input := fixture(t)
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "PASS" {
		t.Fatalf("status = %s", result.Status)
	}
	for _, opt := range result.Options {
		if opt.SubnetCIDR != "10.100.1.0/24" || len(opt.Subnets) != 0 {
			t.Fatalf("single subnet option changed: %+v", opt.Subnets)
		}
		for _, w := range opt.Workloads {
			if w.SecurityGroup != w.ID+"-sg" {
				t.Fatalf("single subnet security group changed: %s", w.SecurityGroup)
			}
		}
	}
}
