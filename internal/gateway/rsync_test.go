package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	mearsync "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/rsync"
	meatf "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/terraform"
	meaval "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/validation"
)

type memApprovals struct {
	recs map[string]ApprovalRecord
}

func (m *memApprovals) FindGrantedAction(_ context.Context, _, _, action, artifactID, sha string) (ApprovalRecord, error) {
	key := action + "|" + artifactID + "|" + sha
	r, ok := m.recs[key]
	if !ok || r.Status != "GRANTED" {
		return ApprovalRecord{}, errors.New("not found")
	}
	return r, nil
}

func (m *memApprovals) ConsumeAction(_ context.Context, _, approvalID string) error {
	for k, r := range m.recs {
		if r.ID == approvalID {
			r.Status = "CONSUMED"
			m.recs[k] = r
			return nil
		}
	}
	return errors.New("not found")
}

func TestRsyncStartStageRequiresAction(t *testing.T) {
	rs := mearsync.NewEngine(mearsync.Config{Mode: mearsync.ModeMock})
	g := NewWithRsync(meatf.NewEngine(meatf.Config{Mode: meatf.ModeMock}), rs, meaval.New(), &memApprovals{recs: map[string]ApprovalRecord{}})
	ctx := context.Background()
	wl, err := rs.StartWorkload(ctx, "vm-1", "vsi-1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rs.StartStage(ctx, mearsync.StartStageInput{WorkloadID: wl.ID, Stage: mearsync.StagePrecheck})
	args, _ := json.Marshal(map[string]any{"workload_id": wl.ID, "stage": mearsync.StageInitialSync})
	res, err := g.Invoke(ctx, ToolRequest{
		TenantID: "t", ProjectID: "p", ToolName: ToolRsyncStartStage,
		ResourceIDs: []string{"vm-1"}, Arguments: args,
	})
	if err == nil || res.ErrorCode != "approval_required" {
		t.Fatalf("expected approval_required got %+v err=%v", res, err)
	}
}

func TestRsyncStartStageWithApproval(t *testing.T) {
	rs := mearsync.NewEngine(mearsync.Config{Mode: mearsync.ModeMock})
	ap := &memApprovals{recs: map[string]ApprovalRecord{
		"rsync_initial_sync|art-1|sha-1": {
			ID: "ap-1", Action: ActionRsyncInitialSync, ArtifactID: "art-1",
			PayloadSHA256: "sha-1", ResourceScope: []string{"vm-1"}, Status: "GRANTED",
		},
	}}
	g := NewWithRsync(meatf.NewEngine(meatf.Config{Mode: meatf.ModeMock}), rs, meaval.New(), ap)
	ctx := context.Background()
	wl, _ := rs.StartWorkload(ctx, "vm-1", "vsi-1")
	_, _ = rs.StartStage(ctx, mearsync.StartStageInput{WorkloadID: wl.ID, Stage: mearsync.StagePrecheck})
	args, _ := json.Marshal(map[string]any{"workload_id": wl.ID, "stage": mearsync.StageInitialSync})
	res, err := g.Invoke(ctx, ToolRequest{
		TenantID: "t", ProjectID: "p", ToolName: ToolRsyncStartStage,
		ResourceIDs: []string{"vm-1"}, PayloadRef: "art-1", PayloadSHA256: "sha-1", Arguments: args,
	})
	if err != nil || res.Status != "SUCCEEDED" {
		t.Fatalf("%+v %v", res, err)
	}
	// Consumed — second call fails.
	_, err = g.Invoke(ctx, ToolRequest{
		TenantID: "t", ProjectID: "p", ToolName: ToolRsyncStartStage,
		ResourceIDs: []string{"vm-1"}, PayloadRef: "art-1", PayloadSHA256: "sha-1", Arguments: args,
	})
	if err == nil {
		t.Fatal("expected consumed approval to fail")
	}
}

func TestRsyncScopeMismatch(t *testing.T) {
	rs := mearsync.NewEngine(mearsync.Config{Mode: mearsync.ModeMock})
	ap := &memApprovals{recs: map[string]ApprovalRecord{
		"rsync_initial_sync|art-1|sha-1": {
			ID: "ap-1", Action: ActionRsyncInitialSync, ArtifactID: "art-1",
			PayloadSHA256: "sha-1", ResourceScope: []string{"vm-1"}, Status: "GRANTED",
		},
	}}
	g := NewWithRsync(meatf.NewEngine(meatf.Config{Mode: meatf.ModeMock}), rs, meaval.New(), ap)
	ctx := context.Background()
	wl, _ := rs.StartWorkload(ctx, "vm-2", "vsi-2")
	_, _ = rs.StartStage(ctx, mearsync.StartStageInput{WorkloadID: wl.ID, Stage: mearsync.StagePrecheck})
	args, _ := json.Marshal(map[string]any{"workload_id": wl.ID, "stage": mearsync.StageInitialSync})
	res, err := g.Invoke(ctx, ToolRequest{
		TenantID: "t", ProjectID: "p", ToolName: ToolRsyncStartStage,
		ResourceIDs: []string{"vm-2"}, PayloadRef: "art-1", PayloadSHA256: "sha-1", Arguments: args,
	})
	if err == nil || res.ErrorCode != "scope_mismatch" {
		t.Fatalf("expected scope_mismatch got %+v err=%v", res, err)
	}
}

func TestRsyncReleaseLockGatingAndReadOnlyTools(t *testing.T) {
	rs := mearsync.NewEngine(mearsync.Config{Mode: mearsync.ModeMock})
	ap := &memApprovals{recs: map[string]ApprovalRecord{
		"rsync_release_lock|art-lock|sha-lock": {
			ID: "ap-lock", Action: ActionRsyncReleaseLock, ArtifactID: "art-lock",
			PayloadSHA256: "sha-lock", ResourceScope: []string{"vm-1"}, Status: "GRANTED",
		},
	}}
	g := NewWithRsync(meatf.NewEngine(meatf.Config{Mode: meatf.ModeMock}), rs, meaval.New(), ap)
	ctx := context.Background()
	wl, _ := rs.StartWorkload(ctx, "vm-1", "vsi-1")
	dst := mearsync.HostEndpoint{IP: "10.0.0.9", User: "root", Port: 22, Path: "/data"}
	_, _ = rs.StartStage(ctx, mearsync.StartStageInput{WorkloadID: wl.ID, Stage: mearsync.StagePrecheck, Destination: dst})
	rs.FailNextStageWithLock(wl.ID, mearsync.StageInitialSync, dst.IP)
	_, _ = rs.StartStage(ctx, mearsync.StartStageInput{WorkloadID: wl.ID, Stage: mearsync.StageInitialSync, Destination: dst})

	// Read-only locks & stage report succeed without ACTION approval.
	lockRes, err := g.Invoke(ctx, ToolRequest{TenantID: "t", ProjectID: "p", ToolName: ToolRsyncLocks})
	if err != nil || lockRes.Status != "SUCCEEDED" {
		t.Fatalf("locks: %+v err=%v", lockRes, err)
	}
	repArgs, _ := json.Marshal(map[string]any{"workload_id": wl.ID, "stage": mearsync.StagePrecheck})
	repRes, err := g.Invoke(ctx, ToolRequest{TenantID: "t", ProjectID: "p", ToolName: ToolRsyncStageReport, Arguments: repArgs})
	if err != nil || repRes.Status != "SUCCEEDED" {
		t.Fatalf("stage_report: %+v err=%v", repRes, err)
	}

	// Release lock without confirm fails with confirm_required.
	badArgs, _ := json.Marshal(map[string]any{"workload_id": wl.ID, "dest_host": dst.IP, "confirm": "nope"})
	if res, err := g.Invoke(ctx, ToolRequest{
		TenantID: "t", ProjectID: "p", ToolName: ToolRsyncReleaseLock,
		ResourceIDs: []string{"vm-1"}, PayloadRef: "art-lock", PayloadSHA256: "sha-lock", Arguments: badArgs,
	}); err == nil || res.ErrorCode != "confirm_required" {
		t.Fatalf("expected confirm_required, got %+v err=%v", res, err)
	}

	// Release lock with exact confirm + granted approval succeeds once and consumes approval.
	goodArgs, _ := json.Marshal(map[string]any{"workload_id": wl.ID, "dest_host": dst.IP, "confirm": mearsync.RemoteWritersStopped})
	res, err := g.Invoke(ctx, ToolRequest{
		TenantID: "t", ProjectID: "p", ToolName: ToolRsyncReleaseLock,
		ResourceIDs: []string{"vm-1"}, PayloadRef: "art-lock", PayloadSHA256: "sha-lock", Arguments: goodArgs,
	})
	if err != nil || res.Status != "SUCCEEDED" {
		t.Fatalf("release_lock: %+v err=%v", res, err)
	}
	if _, err := g.Invoke(ctx, ToolRequest{
		TenantID: "t", ProjectID: "p", ToolName: ToolRsyncReleaseLock,
		ResourceIDs: []string{"vm-1"}, PayloadRef: "art-lock", PayloadSHA256: "sha-lock", Arguments: goodArgs,
	}); err == nil {
		t.Fatal("expected consumed release_lock approval to fail")
	}
}
