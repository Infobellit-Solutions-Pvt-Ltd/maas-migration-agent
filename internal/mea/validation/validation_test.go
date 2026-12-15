package validation

import (
	"context"
	"testing"
)

func TestReadyAfterPostcheck(t *testing.T) {
	r := New()
	rep, err := r.Evaluate(context.Background(), Input{
		SourceVMID: "vm-1", TargetVSIID: "vsi-1", RsyncStage: "postcheck", RsyncStatus: "SUCCEEDED",
	})
	if err != nil || rep.Result != Ready {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestNotReadyBeforePostcheck(t *testing.T) {
	r := New()
	rep, err := r.Evaluate(context.Background(), Input{
		SourceVMID: "vm-1", TargetVSIID: "vsi-1", RsyncStage: "initial-sync", RsyncStatus: "SUCCEEDED",
	})
	if err != nil || rep.Result != NotReady {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestInconclusiveMissingTarget(t *testing.T) {
	r := New()
	rep, err := r.Evaluate(context.Background(), Input{
		SourceVMID: "vm-1", RsyncStage: "report", RsyncStatus: "SUCCEEDED",
	})
	if err != nil || rep.Result != InconclusiveResult {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestForcedFail(t *testing.T) {
	r := New()
	rep, err := r.Evaluate(context.Background(), Input{
		SourceVMID: "vm-1", TargetVSIID: "vsi-1", RsyncStage: "report", RsyncStatus: "SUCCEEDED",
		ForceFailChecks: []string{CheckApplication},
	})
	if err != nil || rep.Result != NotReady {
		t.Fatalf("%+v %v", rep, err)
	}
}
