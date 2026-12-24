package hyperv

import (
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func clusterReq() Requirements {
	return Requirements{
		ClusterName: "hv-lab",
		Nodes: []stageagent.TargetDesignHyperVNode{
			{ID: "n1", LogicalProcessors: 16, MemoryMiB: 65536},
			{ID: "n2", LogicalProcessors: 16, MemoryMiB: 65536},
		},
		Storage: stageagent.TargetDesignHyperVStorage{Architecture: StorageCSV, CapacityGB: 4000, FreeGB: 3000},
		Networks: []stageagent.TargetDesignHyperVNetwork{
			{ID: "mgmt", Name: "Management", Role: RoleManagement},
			{ID: "cluster", Name: "Cluster", Role: RoleCluster},
			{ID: "live", Name: "Live Migration", Role: RoleLiveMigration},
			{ID: "vm", Name: "VM workload", Role: RoleVMWorkload},
		},
		Switches: []stageagent.TargetDesignHyperVSwitch{{ID: "vs1", Name: "VMSwitch"}},
	}
}

func TestLoadPolicy(t *testing.T) {
	p, err := LoadPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if p.PolicyVersion != PolicyVersion || p.Hash == "" {
		t.Fatalf("policy = %+v", p)
	}
}

func TestMissingStorageArchitectureIsNotInvented(t *testing.T) {
	req := clusterReq()
	req.Storage.Architecture = StorageUnspecified
	res, err := Generate(req, []VM{{ResourceID: "vm-1", VCPUs: 2, MemoryMiB: 4096, DiskGB: 40, BootDiskID: "disk-1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "NEEDS_INPUT" {
		t.Fatalf("status=%s", res.Status)
	}
}

func TestInsufficientCapacityDoesNotPass(t *testing.T) {
	req := clusterReq()
	req.Nodes = []stageagent.TargetDesignHyperVNode{
		{ID: "n1", LogicalProcessors: 2, MemoryMiB: 2048},
		{ID: "n2", LogicalProcessors: 2, MemoryMiB: 2048},
	}
	res, err := Generate(req, []VM{{ResourceID: "vm-1", VCPUs: 8, MemoryMiB: 16384, DiskGB: 40, BootDiskID: "disk-1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status == "PASS" {
		t.Fatal("undersized cluster passed")
	}
}

func TestFailoverFailsWhenTotalsLookSufficient(t *testing.T) {
	req := clusterReq()
	req.Nodes = []stageagent.TargetDesignHyperVNode{
		{ID: "n1", LogicalProcessors: 8, MemoryMiB: 16384},
		{ID: "n2", LogicalProcessors: 8, MemoryMiB: 16384},
	}
	vms := []VM{
		{ResourceID: "vm-1", VCPUs: 6, MemoryMiB: 12000, DiskGB: 40, BootDiskID: "d1", NICs: []NIC{{ID: "nic-1"}}},
		{ResourceID: "vm-2", VCPUs: 6, MemoryMiB: 12000, DiskGB: 40, BootDiskID: "d2", NICs: []NIC{{ID: "nic-1"}}},
	}
	res, err := Generate(req, vms)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status == "PASS" {
		t.Fatal("failover should fail when remaining node cannot host both VMs")
	}
	found := false
	for _, alt := range res.Alternatives {
		if !alt.Failover.Passed {
			found = true
		}
	}
	if !found && res.Status != "BLOCK" {
		t.Fatalf("expected failover failure, status=%s alts=%d", res.Status, len(res.Alternatives))
	}
}

func TestTwoAlternativesWhenClusterFits(t *testing.T) {
	req := clusterReq()
	vms := []VM{{ResourceID: "vm-1", VCPUs: 2, MemoryMiB: 4096, DiskGB: 40, BootDiskID: "d1", NICs: []NIC{{ID: "nic-1"}}}}
	res, err := Generate(req, vms)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "PASS" {
		t.Fatalf("status=%s blockers=%v gaps=%v", res.Status, res.Blockers, res.Gaps)
	}
	if len(res.Alternatives) != 2 {
		t.Fatalf("alternatives=%d", len(res.Alternatives))
	}
	if res.RecommendedOption == "" {
		t.Fatal("missing recommendation")
	}
	if res.Alternatives[0].Sizing.PolicyHash == "" || !res.Alternatives[0].Failover.Passed {
		t.Fatalf("evidence missing: %+v", res.Alternatives[0])
	}
	if !strings.Contains(res.Alternatives[0].Diagram, "Storage CSV") || !strings.Contains(res.Alternatives[0].Diagram, "Switch VMSwitch") {
		t.Fatalf("diagram missing storage or switch: %s", res.Alternatives[0].Diagram)
	}
	if !strings.Contains(res.Alternatives[0].Drawio, "Storage CSV") || !strings.Contains(res.Alternatives[0].Drawio, "Switch VMSwitch") {
		t.Fatalf("drawio missing storage or switch: %s", res.Alternatives[0].Drawio)
	}
}
