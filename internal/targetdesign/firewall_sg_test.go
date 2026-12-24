package targetdesign

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestConvertFirewallAllowAndDeny(t *testing.T) {
	port := 22
	allow := classic.FirewallRule{ID: "1", Action: "permit", Protocol: "tcp", Status: "active", SourceIPAddress: "203.0.113.0", SourceIPCIDR: ptr(24), DestinationPortStart: &port, DestinationPortEnd: &port}
	deny := classic.FirewallRule{ID: "2", Action: "deny", Protocol: "tcp", Status: "active", DestinationPortStart: &port}
	inactive := classic.FirewallRule{ID: "3", Action: "permit", Protocol: "tcp", Status: "inactive", DestinationPortStart: &port}
	got := ConvertFirewallRules(ConvertFirewallArgs{
		Resources:  []classic.Resource{{Kind: "firewall", ID: "fw1", VLANIDs: []string{"10"}, FirewallRules: []classic.FirewallRule{allow, deny, inactive}}},
		Selected:   []classic.Resource{{Kind: "vm", ID: "1", VLANIDs: []string{"10"}}},
		IPMappings: []IPMapping{{SourceResourceID: "vm:1", SourceIP: "10.1.1.11", TargetIP: "10.240.0.4"}},
	})
	if len(got.Rules) != 1 || len(got.Untranslated) != 1 || len(got.Warnings) == 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestAuthorSGPolicyFromComms(t *testing.T) {
	got := AuthorSGPolicy(AuthorSGPolicyArgs{
		CommunicationRequirements: []stageagent.CommunicationRequirement{
			{From: "vm-1", To: "vm-2", Protocol: "tcp", Port: 8080, Purpose: "api", EvidenceRef: "ev-1"},
		},
	})
	if len(got.Blockers) != 0 || got.Policy.DefaultAction != "deny" || len(got.Policy.Rules) != 1 {
		t.Fatalf("got %+v", got)
	}
	acl := AuthorACLPolicy(AuthorACLPolicyArgs{Policy: got.Policy})
	if len(acl) < 3 {
		t.Fatalf("acl too short: %d", len(acl))
	}
	if acl[len(acl)-1].Action != "deny" {
		t.Fatal("missing default deny")
	}
}

func TestAuthorSGPolicyMissingEvidence(t *testing.T) {
	got := AuthorSGPolicy(AuthorSGPolicyArgs{})
	if len(got.Blockers) == 0 {
		t.Fatal("expected blocker")
	}
}
