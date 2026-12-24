package agentsorch_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

type stubPM struct {
	fn func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error)
	n  atomic.Int32
}

func (s *stubPM) Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
	s.n.Add(1)
	if s.fn != nil {
		return s.fn(ctx, env)
	}
	return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "analysis_failed", Summary: "stub"}, nil
}

func seedPMProject(t *testing.T, mem *store.Memory, orch *agentsorch.Orchestrator) (tenantID, userID, projectID string, st store.Stage) {
	t.Helper()
	tenantID = uuid.NewString()
	userID = uuid.NewString()
	projectID = uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleAdmin})
	if err := orch.BootstrapProject(t.Context(), tenantID, projectID, "p", stageagent.ModeAutonomous, "acct", 1, []string{"111", "222"}, userID, ""); err != nil {
		t.Fatal(err)
	}
	input := stageagent.NewProfileMappingInput(stageagent.ArtifactRef{ArtifactID: "sd", Version: 1, SHA256: "abc"}, 1, []string{"111", "222"})
	payload, _ := json.Marshal(input)
	sum := sha256.Sum256(payload)
	art := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindProfileMappingInput, Version: 1, SchemaName: stageagent.SchemaProfileMappingInput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: store.OriginSystem, ContentType: "application/json",
	}
	if err := mem.CreateArtifact(t.Context(), art); err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	st.State = store.StageReady
	st.LatestInputArtifactID = art.ID
	st.AcceptedInputArtifactID = art.ID
	_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	return tenantID, userID, projectID, st
}

func TestEditProfileMappingRejectsTargetProfileOverride(t *testing.T) {
	mem := store.NewMemory()
	orch := &agentsorch.Orchestrator{Store: mem, ProfileMapping: &stubPM{}}
	tenantID, userID, projectID, st := seedPMProject(t, mem, orch)

	_, err := orch.EditProfileMappingInput(context.Background(), tenantID, projectID, st.StateVersion, 1, map[string]any{
		"profile": "cx2-2x4",
	}, "bad", userID, false)
	if err != store.ErrInvalid {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
	_, err = orch.EditProfileMappingInput(context.Background(), tenantID, projectID, st.StateVersion, 1, map[string]any{
		"facts":   []any{map[string]any{"resource_kind": "vm", "resource_id": "111", "boot_disk_id": "disk-1"}},
		"choices": []any{map[string]any{"resource_id": "111", "intent": "compute"}},
	}, "ok", userID, false)
	if err != nil {
		t.Fatal(err)
	}
	revs, err := orch.ListRevisions(context.Background(), tenantID, projectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) == 0 || revs[len(revs)-1].ChangedStage != "PROFILE_MAPPING" {
		t.Fatalf("profile mapping fact edit did not record a revision: %+v", revs)
	}
}

func TestAnswerProfileMappingMissingInfoAndException(t *testing.T) {
	mem := store.NewMemory()
	pm := &stubPM{}
	orch := &agentsorch.Orchestrator{Store: mem, ProfileMapping: pm}
	tenantID, userID, projectID, st := seedPMProject(t, mem, orch)

	pm.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{
			Outcome: stageagent.OutcomeNeedsInput,
			Blockers: []stageagent.Blocker{{
				Code: "boot_disk_unknown", Severity: stageagent.SeverityBlocker, Message: "boot disk required",
				ResolvableBy: stageagent.ResolvableOperator,
			}},
		}, nil
	}
	if _, err := orch.RunProfileMapping(context.Background(), tenantID, projectID, stageagent.TriggerInitial, userID, 0); err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	if st.State != store.StageAwaitingInput {
		t.Fatalf("state=%s", st.State)
	}
	decs, _ := mem.ListDecisions(t.Context(), tenantID, projectID, store.DecisionOpen)
	if len(decs) == 0 {
		t.Fatal("expected open decision")
	}
	runsBefore := pm.n.Load()
	var firstTrigger string
	pm.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		if firstTrigger == "" {
			firstTrigger = env.Trigger
		}
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "provider_unavailable"}, nil
	}
	err := orch.AnswerDecision(context.Background(), tenantID, projectID, decs[0].ID, st.StateVersion, map[string]any{
		"facts":   []any{map[string]any{"resource_kind": "vm", "resource_id": "111", "boot_disk_id": "d1"}},
		"choices": []any{map[string]any{"resource_id": "111", "intent": "balanced"}},
	}, userID, "fixed")
	if err != nil {
		t.Fatal(err)
	}
	if pm.n.Load() <= runsBefore {
		t.Fatal("expected EDIT re-run")
	}
	if firstTrigger != stageagent.TriggerEdit {
		t.Fatalf("first trigger=%s want EDIT", firstTrigger)
	}
	arts, _ := mem.ListArtifacts(t.Context(), tenantID, projectID, stageagent.KindFailureDiagnosis)
	if len(arts) == 0 {
		t.Fatal("expected failure-diagnosis artifact after provider_unavailable (auto-retry then pause)")
	}

	// EXCEPTION RETRY path
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	decs, _ = mem.ListDecisions(t.Context(), tenantID, projectID, store.DecisionOpen)
	if len(decs) == 0 {
		// Auto-retry may have escalated (analysis) or paused. Force exception decision.
		st.State = store.StageAwaitingInput
		_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
		d := store.StageDecision{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
			Kind: store.DecisionKindException, Code: "retry_me", Prompt: "retry",
			AnswerSchema: store.MustJSON(map[string]any{}), ResolvableBy: stageagent.ResolvableOperator, Status: store.DecisionOpen,
		}
		_ = mem.CreateDecision(t.Context(), d)
		decs = []store.StageDecision{d}
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	runsBefore = pm.n.Load()
	pm.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		if env.Trigger != stageagent.TriggerRetry {
			t.Fatalf("want RETRY got %s", env.Trigger)
		}
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "analysis_failed"}, nil
	}
	exc := decs[0]
	for _, d := range decs {
		if d.Kind == store.DecisionKindException {
			exc = d
			break
		}
	}
	_ = orch.AnswerDecision(context.Background(), tenantID, projectID, exc.ID, st.StateVersion, map[string]any{"action": "RETRY"}, userID, "")
	if pm.n.Load() <= runsBefore && exc.Kind == store.DecisionKindException {
		t.Fatal("expected RETRY re-run")
	}
}

func TestProfileMappingAutoRetryIncrementsAndDiagnosis(t *testing.T) {
	mem := store.NewMemory()
	pm := &stubPM{}
	orch := &agentsorch.Orchestrator{Store: mem, ProfileMapping: pm}
	tenantID, userID, projectID, _ := seedPMProject(t, mem, orch)

	pm.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "provider_timeout"}, nil
	}
	_, err := orch.RunProfileMapping(context.Background(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 1 initial + 2 auto-retries = 3 runs, then pause
	if pm.n.Load() != 3 {
		t.Fatalf("runs=%d want 3", pm.n.Load())
	}
	diags, _ := mem.ListArtifacts(t.Context(), tenantID, projectID, stageagent.KindFailureDiagnosis)
	if len(diags) < 3 {
		t.Fatalf("diagnosis arts=%d", len(diags))
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	if st.State != store.StageAwaitingInput {
		t.Fatalf("state=%s", st.State)
	}
}

func TestProfileMappingEscalateHandoffAndDecision(t *testing.T) {
	mem := store.NewMemory()
	pm := &stubPM{}
	orch := &agentsorch.Orchestrator{Store: mem, ProfileMapping: pm}
	tenantID, userID, projectID, _ := seedPMProject(t, mem, orch)

	pm.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "invalid_input"}, nil
	}
	_, err := orch.RunProfileMapping(context.Background(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	if st.State != store.StageBlockedEscalation {
		t.Fatalf("state=%s", st.State)
	}
	hand, _ := mem.ListArtifacts(t.Context(), tenantID, projectID, stageagent.KindEngineerHandoff)
	if len(hand) == 0 {
		t.Fatal("expected engineer-handoff")
	}
	escs, _ := mem.ListEscalations(t.Context(), tenantID, projectID)
	if len(escs) == 0 {
		t.Fatal("expected escalation")
	}
	pm.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		if env.Trigger != stageagent.TriggerEdit {
			t.Fatalf("trigger=%s", env.Trigger)
		}
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "analysis_failed"}, nil
	}
	err = orch.DecideEscalation(context.Background(), tenantID, projectID, escs[0].ID, "RESOLVE", userID, "fixed facts", map[string]any{
		"facts": []any{map[string]any{"resource_kind": "vm", "resource_id": "111", "boot_disk_id": "x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	esc, _ := mem.GetEscalation(t.Context(), tenantID, escs[0].ID)
	if esc.Status != store.EscalationResolved {
		t.Fatalf("status=%s", esc.Status)
	}
	inputs, _ := mem.ListArtifacts(t.Context(), tenantID, projectID, stageagent.KindProfileMappingInput)
	foundEng := false
	for _, a := range inputs {
		if a.Origin == store.OriginEngineerResolution {
			foundEng = true
		}
	}
	if !foundEng {
		t.Fatal("expected ENGINEER_RESOLUTION input")
	}
}

func TestResumeSkipsCompletedUpstream(t *testing.T) {
	mem := store.NewMemory()
	pm := &stubPM{}
	orch := &agentsorch.Orchestrator{Store: mem, ProfileMapping: pm}
	tenantID, userID, projectID, _ := seedPMProject(t, mem, orch)

	// Mark Discovery + Source Design completed with matching handoffs.
	for _, stageType := range []string{stageagent.StageDiscovery, stageagent.StageSourceDesign} {
		st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageType)
		payload := []byte(`{"ok":true}`)
		sum := sha256.Sum256(payload)
		art := store.Artifact{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			Kind: stageType + "-output", Version: 1, SchemaName: stageType,
			SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Origin: store.OriginAgent, ContentType: "application/json",
		}
		_ = mem.CreateArtifact(t.Context(), art)
		st.State = store.StageCompleted
		st.AcceptedOutputArtifactID = art.ID
		_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
		to := stageagent.StageSourceDesign
		if stageType == stageagent.StageSourceDesign {
			to = stageagent.StageProfileMapping
		}
		_ = mem.CreateHandoff(t.Context(), store.Handoff{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			FromStage: stageType, ToStage: to, ArtifactID: art.ID, Version: 1, SHA256: art.SHA256,
			Status: store.HandoffActive, Selections: store.MustJSON(map[string]any{}),
		})
	}

	pmReady, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	pmReady.State = store.StageReady
	_ = mem.UpdateStage(t.Context(), tenantID, pmReady, pmReady.StateVersion)

	ran := false
	pm.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		ran = true
		if env.Trigger != stageagent.TriggerResume {
			t.Fatalf("trigger=%s", env.Trigger)
		}
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "analysis_failed"}, nil
	}

	plan, err := orch.ResumeProject(context.Background(), tenantID, projectID, userID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) < 3 {
		t.Fatalf("steps=%v", plan.Steps)
	}
	if !plan.Steps[0].Skipped || plan.Steps[0].Action != "VERIFY_DIGEST" {
		t.Fatalf("discovery step=%+v", plan.Steps[0])
	}
	if !plan.Steps[1].Skipped {
		t.Fatalf("sd step=%+v", plan.Steps[1])
	}
	if plan.Steps[2].Action != "RUN" {
		t.Fatalf("pm step=%+v", plan.Steps[2])
	}

	_, err = orch.ResumeProject(context.Background(), tenantID, projectID, userID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Fatal("expected PM resume run")
	}
}

func TestLeaseSweeperMarksInterrupted(t *testing.T) {
	mem := store.NewMemory()
	orch := &agentsorch.Orchestrator{Store: mem, ProfileMapping: &stubPM{}}
	tenantID, _, projectID, st := seedPMProject(t, mem, orch)
	st.State = store.StageRunning
	execID := uuid.NewString()
	st.CurrentExecutionID = execID
	_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
	_ = mem.CreateExecution(t.Context(), store.AgentExecution{
		ID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		AgentID: stageagent.AgentProfileMapping, State: store.ExecRunning,
		Blockers: store.MustJSON([]any{}), Warnings: store.MustJSON([]any{}),
	})
	past := time.Now().UTC().Add(-time.Minute)
	_ = mem.CreateTask(t.Context(), store.Task{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		State: store.TaskRunning, LeaseOwner: "dead", LeaseExpiresAt: &past, FencingToken: 1,
	})
	n, err := orch.SweepExpiredLeases(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	exec, _ := mem.GetExecution(t.Context(), tenantID, execID)
	if exec.State != store.ExecInterrupted {
		t.Fatalf("exec=%s", exec.State)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	if st.State != store.StageReady {
		t.Fatalf("stage=%s", st.State)
	}
}
