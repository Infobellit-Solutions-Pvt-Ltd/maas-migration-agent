package waveplanner

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPlanReadinessGateAndBlockedVMs(t *testing.T) {
	doc, err := Plan(PlanRequest{
		ProjectID:     "proj-1",
		MigrationPath: "CLASSIC_TO_VPC",
		Concurrency:   2,
		VMs: []VMInput{
			{SourceVMID: "vm-01", MappingReadiness: "READY"},
			{SourceVMID: "vm-02", MappingReadiness: "NOT_READY"},
			{SourceVMID: "vm-03", MappingReadiness: ""},
		},
	})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if doc.SchemaVersion != SchemaVersion {
		t.Fatalf("schema = %q, want %q", doc.SchemaVersion, SchemaVersion)
	}
	if len(doc.Waves) != 1 || !reflect.DeepEqual(doc.Waves[0].VMIDs, []string{"vm-01"}) {
		t.Fatalf("unexpected waves: %+v", doc.Waves)
	}
	if len(doc.BlockedVMs) != 2 {
		t.Fatalf("blocked = %+v, want 2", doc.BlockedVMs)
	}
	for _, b := range doc.BlockedVMs {
		if b.Reason != ReasonMappingNotReady || b.ResponsibleStage != StageProfileMapping {
			t.Fatalf("unexpected blocked entry: %+v", b)
		}
	}
}

func TestPlanDependencyGroupingPriorityAndWindows(t *testing.T) {
	t1 := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC)
	doc, err := Plan(PlanRequest{
		ProjectID:     "proj-2",
		MigrationPath: "CLASSIC_TO_VPC",
		Concurrency:   3,
		VMs: []VMInput{
			{SourceVMID: "vm-app", MappingReadiness: "READY"},
			{SourceVMID: "vm-db", MappingReadiness: "READY"},
			{SourceVMID: "vm-web", MappingReadiness: "READY"},
			{SourceVMID: "vm-batch", MappingReadiness: "READY"},
		},
		Dependencies: []DependencyEdge{
			{From: "vm-app", To: "vm-db"},
		},
		Priority: map[string]int{
			"vm-web":   1,
			"vm-app":   2,
			"vm-batch": 5,
		},
		MigrationWindows: []MigrationWindow{
			{Name: "Window-A", Start: &t1, MaxVMs: 2},
			{Name: "Window-B", Start: &t2, MaxVMs: 3},
		},
	})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(doc.Waves) != 2 {
		t.Fatalf("want 2 waves, got %d: %+v", len(doc.Waves), doc.Waves)
	}
	// vm-web (prio 1) goes into Window-A; [vm-app, vm-db] (size 2, prio 2) won't fit with vm-web under MaxVMs=2,
	// so the move-together pair stays intact in Window-B along with vm-batch (size 3 <= 3).
	if !reflect.DeepEqual(doc.Waves[0].VMIDs, []string{"vm-web"}) {
		t.Fatalf("wave 1 = %v, want [vm-web]", doc.Waves[0].VMIDs)
	}
	if !reflect.DeepEqual(doc.Waves[1].VMIDs, []string{"vm-app", "vm-db", "vm-batch"}) {
		t.Fatalf("wave 2 = %v, want [vm-app vm-db vm-batch]", doc.Waves[1].VMIDs)
	}
	if len(doc.Waves[1].DependsOnWaveIDs) != 1 || doc.Waves[1].DependsOnWaveIDs[0] != doc.Waves[0].WaveID {
		t.Fatalf("wave 2 depends_on = %v, want [%s]", doc.Waves[1].DependsOnWaveIDs, doc.Waves[0].WaveID)
	}
}

func TestReviseLocksCompletedVMsAndBlocksInFlightWhileRunning(t *testing.T) {
	initial, err := Plan(PlanRequest{
		ProjectID:     "proj-3",
		MigrationPath: "CLASSIC_TO_VPC",
		Concurrency:   2,
		VMs: []VMInput{
			{SourceVMID: "vm-01", MappingReadiness: "READY"},
			{SourceVMID: "vm-02", MappingReadiness: "READY"},
			{SourceVMID: "vm-03", MappingReadiness: "READY"},
		},
		MaxVMsPerWave: 2,
	})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	// Attempt to revise while vm-02 is RUNNING inside an active RUNNING wave -> ErrPlanRevisionLocked.
	_, err = Revise(ReviseRequest{
		PlanRequest: PlanRequest{
			ProjectID:     "proj-3",
			MigrationPath: "CLASSIC_TO_VPC",
			Concurrency:   2,
			VMs: []VMInput{
				{SourceVMID: "vm-01", MappingReadiness: "READY", CurrentReadiness: "READY"},
				{SourceVMID: "vm-02", MappingReadiness: "READY", LifecycleState: "RUNNING"},
				{SourceVMID: "vm-03", MappingReadiness: "READY"},
			},
		},
		PriorPlan:       initial,
		PriorWaveStates: map[string]string{initial.Waves[0].WaveID: "RUNNING"},
	})
	if !errors.Is(err, ErrPlanRevisionLocked) {
		t.Fatalf("expected ErrPlanRevisionLocked, got %v", err)
	}

	// Once paused, revise succeeds: vm-01 stays locked on wave 1, remaining VMs replanned into wave 2.
	revised, err := Revise(ReviseRequest{
		PlanRequest: PlanRequest{
			ProjectID:     "proj-3",
			MigrationPath: "CLASSIC_TO_VPC",
			Concurrency:   2,
			VMs: []VMInput{
				{SourceVMID: "vm-01", MappingReadiness: "READY", CurrentReadiness: "READY"},
				{SourceVMID: "vm-02", MappingReadiness: "READY", LifecycleState: "RUNNING"},
				{SourceVMID: "vm-03", MappingReadiness: "READY"},
			},
		},
		PriorPlan:       initial,
		PriorWaveStates: map[string]string{initial.Waves[0].WaveID: "PAUSED"},
	})
	if err != nil {
		t.Fatalf("Revise while paused: %v", err)
	}
	if revised.PlanVersion != 2 {
		t.Fatalf("plan_version = %d, want 2", revised.PlanVersion)
	}
	if !reflect.DeepEqual(revised.Waves[0].LockedVMIDs, []string{"vm-01"}) {
		t.Fatalf("wave 1 locked = %v, want [vm-01]", revised.Waves[0].LockedVMIDs)
	}
	if !reflect.DeepEqual(revised.Waves[1].VMIDs, []string{"vm-02", "vm-03"}) {
		t.Fatalf("wave 2 = %v, want [vm-02 vm-03]", revised.Waves[1].VMIDs)
	}
}
