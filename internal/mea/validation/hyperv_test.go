package validation

import (
	"context"
	"testing"
)

func TestHyperVReadyWhenAllMandatoryChecksPass(t *testing.T) {
	r := New()
	rep, err := r.EvaluateHyperV(context.Background(), HyperVInput{
		SourceVMID:       "vm-esxi-01",
		TargetHyperVVMID: "hvvm-1234",
		MigrateStatus:    "SUCCEEDED",
		ConvertedDisks:   []string{"Hard disk 1", "Hard disk 2"},
		HasAppEvidence:   true,
	})
	if err != nil || rep.Result != Ready || len(rep.Checks) != 4 {
		t.Fatalf("expected READY with 4 checks, got %+v err=%v", rep, err)
	}
	want := []string{CheckBoot, CheckDisk, CheckConnectivity, CheckApplication}
	for i, cat := range want {
		if rep.Checks[i].Category != cat || rep.Checks[i].Status != Pass {
			t.Fatalf("check %d: want %s PASS, got %+v", i, cat, rep.Checks[i])
		}
	}
}

func TestHyperVInconclusiveWithoutApplicationEvidence(t *testing.T) {
	r := New()
	rep, err := r.EvaluateHyperV(context.Background(), HyperVInput{
		SourceVMID:       "vm-esxi-01",
		TargetHyperVVMID: "hvvm-1234",
		MigrateStatus:    "SUCCEEDED",
		ConvertedDisks:   []string{"Hard disk 1"},
		HasAppEvidence:   false,
	})
	if err != nil || rep.Result != InconclusiveResult {
		t.Fatalf("expected INCONCLUSIVE without app evidence, got %+v err=%v", rep, err)
	}
	if rep.Checks[3].Category != CheckApplication || rep.Checks[3].Status != Inconclusive {
		t.Fatalf("expected APPLICATION INCONCLUSIVE, got %+v", rep.Checks[3])
	}
}

func TestHyperVNotReadyOnDiskFailure(t *testing.T) {
	r := New()
	rep, err := r.EvaluateHyperV(context.Background(), HyperVInput{
		SourceVMID:       "vm-esxi-01",
		TargetHyperVVMID: "hvvm-1234",
		MigrateStatus:    "SUCCEEDED",
		ConvertedDisks:   nil,
		HasAppEvidence:   true,
	})
	if err != nil || rep.Result != NotReady {
		t.Fatalf("expected NOT_READY with no converted disks, got %+v err=%v", rep, err)
	}
}
