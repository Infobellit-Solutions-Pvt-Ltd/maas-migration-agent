package gateway

import (
	"context"
	"encoding/json"
	"testing"

	mearsync "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/rsync"
	meatf "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/terraform"
	meaval "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/validation"
)

func TestStarWindMigrateRequiresApprovalAndConsumesOnce(t *testing.T) {
	t.Setenv("MAAS_STARWIND_MODE", "mock")
	ap := &memApprovals{recs: map[string]ApprovalRecord{}}
	g := NewWithRsync(meatf.NewEngine(meatf.Config{Mode: meatf.ModeMock}), mearsync.NewEngine(mearsync.Config{Mode: mearsync.ModeMock}), meaval.New(), ap)

	args, _ := json.Marshal(map[string]any{
		"source_vm_id": "vm-esxi-01", "vm_name": "vm-esxi-01-hv", "hyperv_host_ref": "lab-hyperv-01",
		"disks": []string{"Hard disk 1"},
	})
	req := ToolRequest{
		TenantID: "t1", ProjectID: "p1", ExecutionID: "e1", AgentID: "migration-execution-agent",
		ToolName: ToolStarWindMigrate, ResourceIDs: []string{"vm-esxi-01"},
		PayloadRef: "art-1", PayloadSHA256: "sha-1", Arguments: args,
	}

	if res, err := g.Invoke(context.Background(), req); err == nil || res.ErrorCode != "approval_required" {
		t.Fatalf("expected approval_required, got %+v err=%v", res, err)
	}

	ap.recs[ActionStarWindMigrate+"|art-1|sha-1"] = ApprovalRecord{
		ID: "ap-1", Action: ActionStarWindMigrate, ArtifactID: "art-1", PayloadSHA256: "sha-1",
		ResourceScope: []string{"vm-other"}, Status: "GRANTED",
	}
	if res, err := g.Invoke(context.Background(), req); err == nil || res.ErrorCode != "scope_mismatch" {
		t.Fatalf("expected scope_mismatch, got %+v err=%v", res, err)
	}

	ap.recs[ActionStarWindMigrate+"|art-1|sha-1"] = ApprovalRecord{
		ID: "ap-1", Action: ActionStarWindMigrate, ArtifactID: "art-1", PayloadSHA256: "sha-1",
		ResourceScope: []string{"vm-esxi-01"}, Status: "GRANTED",
	}
	if res, err := g.Invoke(context.Background(), req); err != nil || res.Status != "SUCCEEDED" {
		t.Fatalf("expected SUCCEEDED, got %+v err=%v", res, err)
	}
	if res, err := g.Invoke(context.Background(), req); err == nil || res.ErrorCode != "approval_required" {
		t.Fatalf("expected consumed approval to be rejected on reuse, got %+v err=%v", res, err)
	}
}
