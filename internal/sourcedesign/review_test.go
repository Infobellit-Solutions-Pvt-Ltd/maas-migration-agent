package sourcedesign_test

import (
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func completeDiscovery() discovery.Result {
	input := discovery.Result{AccountID: 77, AnalysisStatus: discovery.AnalysisFailed, RequiresReview: false, Review: evidence.Review{Status: evidence.Accepted, InputHash: "tampered"}}
	input.Inventory.Resources = []classic.Resource{
		{Kind: "vm", ID: "1", AccountID: 77, DataCenter: "dal10", OS: "Linux", OSVersion: "9", VLANIDs: []string{"2"}},
		{Kind: "vlan", ID: "2", AccountID: 77, DataCenter: "dal10", SubnetIDs: []string{"3"}},
		{Kind: "subnet", ID: "3", AccountID: 77, CIDR: "10.0.0.0/24"},
	}
	for _, kind := range append(classic.InventoryKinds(), "subnet") {
		count := 0
		for _, r := range input.Inventory.Resources {
			if r.Kind == kind {
				count++
			}
		}
		input.Inventory.Categories = append(input.Inventory.Categories, classic.Category{Kind: kind, Count: count, Complete: true})
	}
	return input
}
func TestReviewRecomputedAndBoundToArtifact(t *testing.T) {
	for _, mode := range []evidence.Mode{evidence.Autonomous, evidence.Assisted} {
		cfg := config()
		cfg.Mode = mode
		agent := newAgent(t, defaultDependencies(), cfg)
		input := completeDiscovery()
		result, err := agent.Generate(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		expected := evidence.Accepted
		label := "Test checks passed"
		if mode == evidence.Assisted {
			expected = evidence.Pending
			label = "Awaiting review"
		}
		if result.Review.Status != expected || result.Review.InputHash != result.InputHash || result.Review.ArtifactHash != result.Artifact.SHA256 || result.Review.PolicyVersion != evidence.PolicyVersion {
			t.Fatal("decision not rebound to actual facts/artifact")
		}
		if result.RequiresReview != (mode == evidence.Assisted) || !strings.Contains(result.Artifact.XML, label) {
			t.Fatal("incorrect banner/review compatibility field")
		}
		input.Inventory.Resources[0].DataCenter = "different"
		result, err = agent.Generate(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		if mode == evidence.Autonomous && (result.Review.Status != evidence.Blocked || !result.RequiresReview || !strings.Contains(result.Artifact.XML, "Evidence incomplete")) {
			t.Fatal("tampered saved acceptance bypassed blockers")
		}
	}
}
func TestStorageEvidenceAppearsWithoutSelectingConflictingPlacement(t *testing.T) {
	t.Parallel()
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "agreement", true: "conflict"}[conflict], func(t *testing.T) {
			t.Parallel()
			input := completeDiscovery()
			billingDC := "dal10"
			if conflict {
				billingDC = "tor01"
			}
			input.Inventory.Resources = append(input.Inventory.Resources, classic.Resource{Kind: "storage", ID: "9", AccountID: 77, DataCenter: "dal10", StorageType: "FILE_STORAGE", PlacementEvidence: []classic.PlacementEvidence{{Source: "service_resource", DataCenter: "dal10"}, {Source: "billing_location", DataCenter: billingDC}}})
			for i := range input.Inventory.Categories {
				if input.Inventory.Categories[i].Kind == "storage" {
					input.Inventory.Categories[i].Count = 1
				}
			}
			cfg := config()
			cfg.Mode = evidence.Autonomous
			agent := newAgent(t, defaultDependencies(), cfg)
			result, err := agent.Generate(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if (result.Review.Status == evidence.Blocked) != conflict {
				t.Fatal("incorrect conflict outcome")
			}
			for _, text := range []string{"Placement evidence: service_resource / dal10", "Placement evidence: billing_location / " + billingDC} {
				if !strings.Contains(result.Artifact.XML, text) {
					t.Fatal("missing placement observations")
				}
			}
			storage := &input.Inventory.Resources[len(input.Inventory.Resources)-1]
			storage.PlacementEvidence[0], storage.PlacementEvidence[1] = storage.PlacementEvidence[1], storage.PlacementEvidence[0]
			repeated, err := agent.Generate(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if result.Artifact.XML != repeated.Artifact.XML || result.InputHash != repeated.InputHash {
				t.Fatal("evidence order changed diagram/hash")
			}
		})
	}
}

func TestContainerLUNTopologyAndProvenance(t *testing.T) {
	t.Parallel()
	input := completeDiscovery()
	input.Inventory.Resources = append(input.Inventory.Resources,
		classic.Resource{Kind: "storage", ID: "10", AccountID: 77, StorageType: "BLOCK_STORAGE_CONTAINER", StorageVolumeIDs: []string{"11"}},
		classic.Resource{Kind: "storage", ID: "11", AccountID: 77, Network: "ISCSI", DataCenter: "dal10"},
	)
	for i := range input.Inventory.Categories {
		if input.Inventory.Categories[i].Kind == "storage" {
			input.Inventory.Categories[i].Count = 2
		}
	}
	cfg := config()
	cfg.Mode = evidence.Autonomous
	agent := newAgent(t, defaultDependencies(), cfg)
	result, err := agent.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if result.Review.Status != evidence.Accepted {
		t.Fatalf("unexpected review: %+v", result.Findings)
	}
	if !strings.Contains(result.Artifact.XML, "iscsi_lun (11) / dal10") || !strings.Contains(result.Artifact.XML, "containers retain observed LUN membership") {
		t.Fatal("container provenance not rendered")
	}
	found := false
	for _, edge := range result.Topology.Relationships {
		if edge.From == "storage:10" && edge.To == "storage:11" && edge.Kind == "storage_volume_membership" {
			found = true
		}
	}
	if !found {
		t.Fatal("explicit LUN relationship missing")
	}
	input.Inventory.Resources[len(input.Inventory.Resources)-1].DataCenter = ""
	result, err = agent.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if result.Review.Status != evidence.Blocked {
		t.Fatal("unknown child placement was accepted")
	}
}

func TestLegacySubnetsExcludedFromDesign(t *testing.T) {
	input := completeDiscovery()
	input.Inventory.Resources[2].CIDR = "invalid legacy subnet"
	input.Inventory.Resources[2].DataCenter = ""
	for i := range input.Inventory.Categories {
		if input.Inventory.Categories[i].Kind == "subnet" {
			input.Inventory.Categories[i].Complete = false
		}
	}
	cfg := config()
	cfg.Mode = evidence.Autonomous
	agent := newAgent(t, defaultDependencies(), cfg)
	result, err := agent.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if result.Review.Status != evidence.Accepted || len(result.Topology.Resources) != 2 || len(result.Topology.Relationships) != 1 {
		t.Fatalf("subnets affected current scope: %s", result.Review.Status)
	}
	for _, r := range result.Topology.Resources {
		if r.Kind == "subnet" || len(r.SubnetIDs) != 0 {
			t.Fatal("subnet leaked into topology")
		}
	}
	if strings.Contains(result.Artifact.XML, "SUBNET:") {
		t.Fatal("subnet card rendered")
	}
	input.Inventory = input.Inventory.WithoutSubnets()
	repeated, err := agent.Generate(t.Context(), input)
	if err != nil || result.InputHash != repeated.InputHash || result.Artifact.XML != repeated.Artifact.XML {
		t.Fatal("legacy subnet facts changed current artifact")
	}
}

func TestNetworkAndManagedServicesRenderDeterministically(t *testing.T) {
	input := completeDiscovery()
	input.Inventory = input.Inventory.WithoutSubnets()
	input.Inventory.Resources = append(input.Inventory.Resources,
		classic.Resource{Kind: "router", ID: "20", AccountID: 77, OwnerAccountID: 999, ProviderManaged: true, DataCenter: "dal10"},
		classic.Resource{Kind: "gateway", ID: "21", AccountID: 77, VLANIDs: []string{"2"}},
		classic.Resource{Kind: "firewall", ID: "22", AccountID: 77, Attachments: []classic.ResourceReference{{Kind: "gateway", ID: "21", Relation: "firewall_gateway"}}},
		classic.Resource{Kind: "load_balancer", ID: "23", AccountID: 77, DataCenter: "dal10", BackendMembers: []classic.BackendMember{{ID: "1", Address: "10.0.0.1", Status: "ACTIVE"}}},
		classic.Resource{Kind: "managed_service", ID: "24", Name: "database", ManagedService: &classic.ManagedService{CloudAccountID: "cloud-account", CRN: "crn-service", Region: "us-south", ServiceID: "database-service", Type: "service_instance", State: "active"}},
	)
	input.Inventory.Resources[1].Attachments = []classic.ResourceReference{{Kind: "router", ID: "20", Relation: "primary_router"}, {Kind: "gateway", ID: "21", Relation: "attached_gateway"}, {Kind: "firewall", ID: "22", Relation: "protected_by"}}
	for i := range input.Inventory.Categories {
		category := &input.Inventory.Categories[i]
		category.Count = 0
		for _, r := range input.Inventory.Resources {
			if r.Kind == category.Kind {
				category.Count++
			}
		}
	}
	cfg := config()
	cfg.Mode = evidence.Autonomous
	agent := newAgent(t, defaultDependencies(), cfg)
	result, err := agent.Generate(t.Context(), input)
	if err != nil || result.Review.Status != evidence.Accepted {
		t.Fatalf("generation failed: %v", err)
	}
	for _, expected := range []string{"IBM Cloud region: us-south", "Provider-managed infrastructure", "Reported backend 1: 10.0.0.1", "Observed primary router", "Observed firewall gateway"} {
		if !strings.Contains(result.Artifact.XML, expected) {
			t.Fatalf("missing %s", expected)
		}
	}
	for _, edge := range result.Topology.Relationships {
		if edge.From == "managed_service:24" || edge.From == "load_balancer:23" {
			t.Fatal("fabricated service/workload attachment")
		}
	}
	for i, j := 0, len(input.Inventory.Resources)-1; i < j; i, j = i+1, j-1 {
		input.Inventory.Resources[i], input.Inventory.Resources[j] = input.Inventory.Resources[j], input.Inventory.Resources[i]
	}
	repeated, err := agent.Generate(t.Context(), input)
	if err != nil || repeated.InputHash != result.InputHash || repeated.Artifact.XML != result.Artifact.XML {
		t.Fatal("ordering affected artifact")
	}
}
