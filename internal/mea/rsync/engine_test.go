package rsync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestNormalizeEndpointAndValidation(t *testing.T) {
	// Whole-server forces "/" and requires root.
	ep, err := NormalizeEndpoint(HostEndpoint{IP: "10.0.0.5", Path: "/data"}, "", "", 0, true)
	if err != nil || ep.Path != "/" || ep.User != "root" || ep.Port != 22 {
		t.Fatalf("whole-server normalize: ep=%+v err=%v", ep, err)
	}
	if _, err := NormalizeEndpoint(HostEndpoint{IP: "10.0.0.5", User: "ubuntu"}, "", "", 0, true); err == nil {
		t.Fatal("expected non-root whole-server to fail")
	}
	// Folder copy rejects "/".
	if _, err := NormalizeEndpoint(HostEndpoint{IP: "10.0.0.5", Path: "/"}, "", "", 0, false); err == nil {
		t.Fatal("expected folder copy '/' to fail")
	}
	// Folder exclude containment check.
	if err := ValidateExcludes([]string{"/var/log"}, "/srv/app", false); err == nil {
		t.Fatal("expected exclude outside source folder to fail")
	}
	if err := ValidateExcludes([]string{"/srv/app/cache"}, "/srv/app", false); err != nil {
		t.Fatalf("valid folder exclude failed: %v", err)
	}
	if err := ValidateExcludes([]string{"/var/log"}, "/", true); err != nil {
		t.Fatalf("whole-server exclude failed: %v", err)
	}
	// Extra mounts rules.
	if err := ValidateExtraMounts([]string{"/data"}, false); err == nil {
		t.Fatal("expected extra_mounts on folder copy to fail")
	}
	if err := ValidateExtraMounts([]string{"*", "/data"}, true); err == nil {
		t.Fatal("expected '*' mixed with named mount to fail")
	}
	if err := ValidateExtraMounts([]string{"/data", "/mnt/app"}, true); err != nil {
		t.Fatalf("valid extra mounts failed: %v", err)
	}
	opts := BuildSyncOptions(false, []string{"/srv/app/tmp"}, []string{"/data"}, 50000)
	if opts.Direction != DirectionPull || opts.ExtraMounts != nil {
		t.Fatalf("unexpected sync opts: %+v", opts)
	}
}

func TestMockLockHoldAndRelease(t *testing.T) {
	eng := NewEngine(Config{Mode: ModeMock})
	ctx := context.Background()
	wl, _ := eng.StartWorkload(ctx, "vm-lock", "vsi-lock")
	dst := HostEndpoint{IP: "10.20.0.10", User: "root", Port: 22, Path: "/data"}
	_, _ = eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StagePrecheck, Destination: dst})
	eng.FailNextStageWithLock(wl.ID, StageInitialSync, dst.IP)
	res, err := eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StageInitialSync, Destination: dst})
	if err != nil || res.Status != StatusFailed || !strings.Contains(res.FailureReason, "Destination lock: kept") {
		t.Fatalf("expected failed stage with kept lock: %+v err=%v", res, err)
	}
	locks, err := eng.Locks(ctx)
	if err != nil || len(locks) != 1 || locks[0].DestHost != dst.IP {
		t.Fatalf("locks = %+v err=%v", locks, err)
	}
	// Retry while locked fails with 409 conflict.
	if _, err := eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StageInitialSync, Destination: dst}); err == nil {
		t.Fatal("expected locked destination to reject stage start")
	}
	// Release requires exact confirmation string.
	if _, err := eng.ReleaseLock(ctx, wl.ID, dst.IP, "yes"); err == nil {
		t.Fatal("expected wrong confirm string to fail")
	}
	rel, err := eng.ReleaseLock(ctx, wl.ID, dst.IP, RemoteWritersStopped)
	if err != nil || !rel.Released {
		t.Fatalf("release = %+v err=%v", rel, err)
	}
	// Retry succeeds after lock release.
	res2, err := eng.StartStage(ctx, StartStageInput{WorkloadID: wl.ID, Stage: StageInitialSync, Destination: dst})
	if err != nil || res2.Status != StatusSucceeded {
		t.Fatalf("retry after unlock: %+v err=%v", res2, err)
	}
}

func TestLiveEchoV12Contract(t *testing.T) {
	var gotStartReq StartRequest
	var gotReleaseBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(HealthResponse{Status: "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/health/ready":
			_ = json.NewEncoder(w).Encode(HealthResponse{Status: "ready", Database: "ok", Temporal: "ok"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stages/precheck"):
			_ = json.NewDecoder(r.Body).Decode(&gotStartReq)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(StartResponse{
				WorkloadID: gotStartReq.WorkloadID, Status: "RUNNING", Mode: "stage",
				Warnings: []string{"controller near stage slot limit"},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/status"):
			_ = json.NewEncoder(w).Encode(StatusResponse{
				OverallStatus: "COMPLETED", CurrentStage: "report",
				Progress: &Progress{Percent: 100, CompletedSteps: 5, TotalSteps: 5},
				Stages:   []StageStatus{{Stage: "precheck", Status: "PASSED"}},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/stages/precheck"):
			_, _ = w.Write([]byte(`{"ok":true,"checks":4}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/stages/precheck/events"):
			_ = json.NewEncoder(w).Encode(StageEventsResponse{
				WorkloadID: "WL-1", Stage: "precheck", Since: 0, NextSince: 2,
				Events: []StageEvent{{Sequence: 1, Type: "stage-started", Status: "RUNNING"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/locks":
			_ = json.NewEncoder(w).Encode(map[string]any{"locks": []LockRecord{{MigrationID: "WL-1", DestHost: "10.0.0.9"}}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/release-lock"):
			_ = json.NewDecoder(r.Body).Decode(&gotReleaseBody)
			_ = json.NewEncoder(w).Encode(ReleaseLockResponse{Released: true, DestHost: "10.0.0.9", WasHeldBy: "WL-1"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stages/initial-sync"):
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "ECHO_ALLOW_WHOLE_SERVER is not set"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	eng := NewEngine(Config{Mode: ModeLive, BaseURL: srv.URL, BearerToken: "tok"})
	ctx := context.Background()
	if err := eng.Health(ctx); err != nil {
		t.Fatalf("health: %v", err)
	}
	res, err := eng.StartStage(ctx, StartStageInput{
		WorkloadID:  "WL-1",
		Stage:       StagePrecheck,
		Source:      HostEndpoint{IP: "10.0.0.2", User: "root", Port: 22, Path: "/"},
		Destination: HostEndpoint{IP: "10.0.0.9", User: "root", Port: 22, Path: "/"},
		SyncOptions: BuildSyncOptions(true, []string{"/var/tmp"}, []string{"*"}, 0),
	})
	if err != nil || len(res.Warnings) != 1 || gotStartReq.SyncOptions == nil || gotStartReq.SyncOptions.Direction != DirectionPull || !gotStartReq.SyncOptions.WholeServer {
		t.Fatalf("live start: res=%+v req=%+v err=%v", res, gotStartReq, err)
	}
	poll, err := eng.Status(ctx, "WL-1")
	if err != nil || poll.Status != StatusSucceeded || poll.ProgressPercent != 100 {
		t.Fatalf("poll: %+v err=%v", poll, err)
	}
	rep, err := eng.StageReport(ctx, "WL-1", StagePrecheck)
	if err != nil || !strings.Contains(string(rep), `"checks":4`) {
		t.Fatalf("report: %s err=%v", rep, err)
	}
	ev, err := eng.StageEvents(ctx, "WL-1", StagePrecheck, 0, 10)
	if err != nil || len(ev.Events) != 1 || ev.NextSince != 2 {
		t.Fatalf("events: %+v err=%v", ev, err)
	}
	locks, err := eng.Locks(ctx)
	if err != nil || len(locks) != 1 {
		t.Fatalf("locks: %+v err=%v", locks, err)
	}
	rel, err := eng.ReleaseLock(ctx, "WL-1", "10.0.0.9", RemoteWritersStopped)
	if err != nil || !rel.Released || gotReleaseBody["confirm"] != RemoteWritersStopped {
		t.Fatalf("release: %+v body=%+v err=%v", rel, gotReleaseBody, err)
	}
	// Friendly ECHO_ALLOW_WHOLE_SERVER error mapping.
	_, err = eng.StartStage(ctx, StartStageInput{WorkloadID: "WL-1", Stage: StageInitialSync})
	if err == nil || !strings.Contains(err.Error(), "whole-server migration is switched off") {
		t.Fatalf("expected friendly whole-server error, got %v", err)
	}
}

func TestCheckConnectivity(t *testing.T) {
	orig := DialConnectivityCheck
	defer func() { DialConnectivityCheck = orig }()
	DialConnectivityCheck = func(_ context.Context, addr string) error {
		if strings.HasPrefix(addr, "10.0.0.2:") {
			return nil
		}
		return errors.New("connection refused")
	}
	res := CheckConnectivity(context.Background(), ConnectivityTarget{IP: "10.0.0.2"}, ConnectivityTarget{IP: "10.0.0.9", Port: 2222})
	if !res["source"].Reachable || res["destination"].Reachable {
		t.Fatalf("unexpected connectivity: %+v", res)
	}
}
