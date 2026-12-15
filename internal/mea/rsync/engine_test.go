package rsync

import (
	"context"
	"testing"
)

func TestCanStartStageMatrix(t *testing.T) {
	cases := []struct {
		name    string
		current string
		next    string
		opts    StartOpts
		want    bool
	}{
		{"precheck from empty", "", StagePrecheck, StartOpts{}, true},
		{"initial after precheck", StagePrecheck, StageInitialSync, StartOpts{}, true},
		{"initial without precheck", "", StageInitialSync, StartOpts{}, false},
		{"delta after initial", StageInitialSync, StageDeltaSync, StartOpts{}, true},
		{"delta after delta", StageDeltaSync, StageDeltaSync, StartOpts{}, true},
		{"final without stopped", StageInitialSync, StageDeltaSync, StartOpts{FinalDelta: true}, false},
		{"final with stopped", StageInitialSync, StageDeltaSync, StartOpts{FinalDelta: true, ApplicationStopped: true}, true},
		{"postcheck after delta", StageDeltaSync, StagePostcheck, StartOpts{}, true},
		{"report after postcheck", StagePostcheck, StageReport, StartOpts{}, true},
		{"report early", StageInitialSync, StageReport, StartOpts{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanStartStage(tc.current, tc.next, tc.opts); got != tc.want {
				t.Fatalf("CanStartStage = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestActionForStage(t *testing.T) {
	if ActionForStage(StageInitialSync, false) != "rsync_initial_sync" {
		t.Fatal("initial")
	}
	if ActionForStage(StageDeltaSync, false) != "rsync_delta_sync" {
		t.Fatal("delta")
	}
	if ActionForStage(StageDeltaSync, true) != "rsync_final_delta" {
		t.Fatal("final")
	}
	if StageRequiresAction(StagePrecheck, false) {
		t.Fatal("precheck should not require ACTION")
	}
}

func TestMockWorkloadAndStages(t *testing.T) {
	eng := NewEngine(Config{Mode: ModeMock})
	ctx := context.Background()
	wl, err := eng.StartWorkload(ctx, "vm-111", "vsi-111")
	if err != nil || wl.ID == "" {
		t.Fatalf("workload: %+v %v", wl, err)
	}
	steps := []struct {
		stage string
		opts  StartStageInput
	}{
		{StagePrecheck, StartStageInput{WorkloadID: wl.ID, Stage: StagePrecheck}},
		{StageInitialSync, StartStageInput{WorkloadID: wl.ID, Stage: StageInitialSync}},
		{StageDeltaSync, StartStageInput{WorkloadID: wl.ID, Stage: StageDeltaSync}},
		{StageDeltaSync, StartStageInput{WorkloadID: wl.ID, Stage: StageDeltaSync, FinalDelta: true, ApplicationStopped: true}},
		{StagePostcheck, StartStageInput{WorkloadID: wl.ID, Stage: StagePostcheck}},
		{StageReport, StartStageInput{WorkloadID: wl.ID, Stage: StageReport}},
	}
	for _, step := range steps {
		res, err := eng.StartStage(ctx, step.opts)
		if err != nil {
			t.Fatalf("%s: %v", step.stage, err)
		}
		if res.Status != StatusSucceeded {
			t.Fatalf("%s status = %s", step.stage, res.Status)
		}
	}
	poll, err := eng.Status(ctx, wl.ID)
	if err != nil || poll.Status != StatusSucceeded || poll.MonitoringStatus != "HEALTHY" {
		t.Fatalf("poll = %+v err=%v", poll, err)
	}
}

func TestMockFinalDeltaRequiresStopped(t *testing.T) {
	eng := NewEngine(Config{Mode: ModeMock})
	ctx := context.Background()
	wl, _ := eng.StartWorkload(ctx, "vm-a", "vsi-a")
	_, _ = eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StagePrecheck})
	_, _ = eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StageInitialSync})
	_, err := eng.StartStage(ctx, StartStageInput{
		WorkloadID: wl.ID, Stage: StageDeltaSync, FinalDelta: true, ApplicationStopped: false,
	})
	if err == nil {
		t.Fatal("expected final delta without application_stopped to fail")
	}
}

func TestMockFailNextStage(t *testing.T) {
	eng := NewEngine(Config{Mode: ModeMock})
	ctx := context.Background()
	wl, _ := eng.StartWorkload(ctx, "vm-b", "vsi-b")
	_, _ = eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StagePrecheck})
	eng.FailNextStage(wl.ID, StageInitialSync)
	res, err := eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StageInitialSync})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusFailed {
		t.Fatalf("status = %s", res.Status)
	}
	poll, _ := eng.Status(ctx, wl.ID)
	if poll.MonitoringStatus != "DEGRADED" {
		t.Fatalf("monitoring = %s", poll.MonitoringStatus)
	}
}

func TestDefaultModeMockWithoutEchoURL(t *testing.T) {
	t.Setenv("MAAS_RSYNC_MODE", "")
	t.Setenv("ECHO_BASE_URL", "")
	eng := NewEngine(Config{})
	if eng.Mode() != ModeMock {
		t.Fatalf("mode = %s", eng.Mode())
	}
}
