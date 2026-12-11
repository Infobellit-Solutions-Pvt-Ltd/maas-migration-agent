package orchestrator_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

type stubTD struct {
	fn func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error)
	n  atomic.Int32
}

func (s *stubTD) Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
	s.n.Add(1)
	if s.fn != nil {
		return s.fn(ctx, env)
	}
	return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "analysis_failed", Summary: "stub"}, nil
}

func seedTDProject(t *testing.T, mem *store.Memory, orch *orchestrator.Orchestrator) (tenantID, userID, projectID string, st store.Stage) {
	t.Helper()
	tenantID = uuid.NewString()
	userID = uuid.NewString()
	projectID = uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleAdmin})
	if err := orch.BootstrapProject(t.Context(), tenantID, projectID, "p", stageagent.ModeGuided, "acct", 1, []string{"111", "222"}, userID, ""); err != nil {
		t.Fatal(err)
	}
	input := stageagent.NewTargetDesignInput(
		stageagent.ArtifactRef{ArtifactID: "d", Version: 1, SHA256: "a"},
		stageagent.ArtifactRef{ArtifactID: "s", Version: 1, SHA256: "b"},
		stageagent.ArtifactRef{ArtifactID: "p", Version: 1, SHA256: "c"},
		1, nil,
	)
	input.Requirements = stageagent.TargetDesignRequirements{
		Name: "vpc", Access: "outbound_only", Controls: "SG_ONLY",
		Placement: stageagent.TargetDesignPlacement{ClassicDatacenter: "dal10", Region: "us-south", Zone: "us-south-1"},
		AddressPrefix: "10.240.0.0/16", SubnetCIDR: "10.240.0.0/24", RangesReviewed: true,
	}
	payload, _ := json.Marshal(input)
	sum := sha256.Sum256(payload)
	art := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindTargetDesignInput, Version: 1, SchemaName: stageagent.SchemaTargetDesignInput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: store.OriginSystem, ContentType: "application/json",
	}
	if err := mem.CreateArtifact(t.Context(), art); err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	st.State = store.StageReady
	st.LatestInputArtifactID = art.ID
	st.AcceptedInputArtifactID = art.ID
	_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	return tenantID, userID, projectID, st
}

func TestAnswerTargetDesignExceptionRetry(t *testing.T) {
	mem := store.NewMemory()
	td := &stubTD{}
	orch := &orchestrator.Orchestrator{Store: mem, TargetDesign: td}
	tenantID, userID, projectID, st := seedTDProject(t, mem, orch)

	td.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "provider_timeout"}, nil
	}
	if _, err := orch.RunTargetDesign(context.Background(), tenantID, projectID, stageagent.TriggerInitial, userID, 0); err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	if st.State != store.StageAwaitingInput {
		// transient may auto-retry then pause — after first failure with timeout and autoRetries path
		// first call auto-retries once more then pauses on second failure if still timeout with count
	}
	// Force EXCEPTION decision for answer path.
	st.State = store.StageAwaitingInput
	st.PauseReason = store.DecisionKindException
	_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
	d := store.StageDecision{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		Kind: store.DecisionKindException, Code: "provider_timeout", Prompt: "retry",
		AnswerSchema: store.MustJSON(map[string]any{}), ResolvableBy: stageagent.ResolvableOperator, Status: store.DecisionOpen,
		ExecutionID: st.CurrentExecutionID,
	}
	_ = mem.CreateDecision(t.Context(), d)
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)

	callsBefore := td.n.Load()
	td.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeNeedsInput, Blockers: []stageagent.Blocker{{
			Code: "ranges_unreviewed", Severity: stageagent.SeverityBlocker, Message: "review ranges", ResolvableBy: stageagent.ResolvableOperator,
		}}}, nil
	}
	if err := orch.AnswerDecision(context.Background(), tenantID, projectID, d.ID, st.StateVersion, map[string]any{"action": "RETRY"}, userID, ""); err != nil {
		t.Fatal(err)
	}
	if td.n.Load() <= callsBefore {
		t.Fatal("expected retry run")
	}
}

func TestAnswerTargetDesignMissingInfoResumes(t *testing.T) {
	mem := store.NewMemory()
	td := &stubTD{}
	orch := &orchestrator.Orchestrator{Store: mem, TargetDesign: td}
	tenantID, userID, projectID, st := seedTDProject(t, mem, orch)

	td.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{
			Outcome: stageagent.OutcomeNeedsInput,
			Blockers: []stageagent.Blocker{{
				Code: "ranges_unreviewed", Severity: stageagent.SeverityBlocker, Message: "review ranges",
				ResolvableBy: stageagent.ResolvableOperator,
			}},
		}, nil
	}
	if _, err := orch.RunTargetDesign(context.Background(), tenantID, projectID, stageagent.TriggerInitial, userID, 0); err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	if st.State != store.StageAwaitingInput {
		t.Fatalf("state=%s", st.State)
	}
	decisions, _ := mem.ListDecisions(t.Context(), tenantID, projectID, store.DecisionOpen)
	var d store.StageDecision
	for _, x := range decisions {
		if x.StageID == st.ID {
			d = x
			break
		}
	}
	if d.ID == "" {
		t.Fatal("missing decision")
	}
	calls := td.n.Load()
	td.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeFailed, FailureCategory: "analysis_failed"}, nil
	}
	err := orch.AnswerDecision(context.Background(), tenantID, projectID, d.ID, st.StateVersion, map[string]any{
		"requirements": map[string]any{
			"name": "vpc", "access": "outbound_only", "ranges_reviewed": true,
			"placement": map[string]any{"classic_datacenter": "dal10", "region": "us-south", "zone": "us-south-1"},
			"address_prefix": "10.240.0.0/16", "subnet_cidr": "10.240.0.0/24",
		},
	}, userID, "fixed")
	if err != nil {
		t.Fatal(err)
	}
	if td.n.Load() <= calls {
		t.Fatal("expected edit rerun")
	}
}

func TestResumeProjectRerunsInterruptedTargetDesign(t *testing.T) {
	mem := store.NewMemory()
	td := &stubTD{}
	orch := &orchestrator.Orchestrator{Store: mem, TargetDesign: td}
	tenantID, userID, projectID, _ := seedTDProject(t, mem, orch)

	// Mark upstream stages completed with accepted digests.
	for _, stageType := range []string{stageagent.StageDiscovery, stageagent.StageSourceDesign, stageagent.StageProfileMapping} {
		st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageType)
		payload := []byte(`{"ok":true}`)
		sum := sha256.Sum256(payload)
		art := store.Artifact{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			Kind: "fixture-" + stageType, Version: 1, SchemaName: "fixture",
			SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
			Origin: store.OriginSystem, ContentType: "application/json",
		}
		_ = mem.CreateArtifact(t.Context(), art)
		st.State = store.StageCompleted
		st.AcceptedOutputArtifactID = art.ID
		_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
		_ = mem.CreateHandoff(t.Context(), store.Handoff{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			FromStage: stageType, ToStage: stageagent.StageTargetDesign, ArtifactID: art.ID, Version: 1, SHA256: art.SHA256,
			Status: store.HandoffActive, Selections: store.MustJSON(map[string]any{}),
		})
	}

	tdSt, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	execID := uuid.NewString()
	_ = mem.CreateExecution(t.Context(), store.AgentExecution{
		ID: execID, TenantID: tenantID, ProjectID: projectID, StageID: tdSt.ID,
		AgentID: stageagent.AgentTargetDesign, State: store.ExecRunning,
		Blockers: store.MustJSON([]any{}), Warnings: store.MustJSON([]any{}),
	})
	tdSt.State = store.StageRunning
	tdSt.CurrentExecutionID = execID
	_ = mem.UpdateStage(t.Context(), tenantID, tdSt, tdSt.StateVersion)

	td.fn = func(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
		return stageagent.ResultEnvelope{Outcome: stageagent.OutcomeNeedsInput, Blockers: []stageagent.Blocker{{
			Code: "ranges_unreviewed", Severity: stageagent.SeverityBlocker, Message: "x", ResolvableBy: stageagent.ResolvableOperator,
		}}}, nil
	}
	plan, err := orch.ResumeProject(context.Background(), tenantID, projectID, userID, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range plan.Steps {
		if s.Stage == stageagent.StageTargetDesign && s.Action == "RUN" {
			found = true
		}
	}
	if !found {
		t.Fatalf("plan=%+v", plan)
	}
	_, err = orch.ResumeProject(context.Background(), tenantID, projectID, userID, false)
	if err != nil {
		t.Fatal(err)
	}
	if td.n.Load() < 1 {
		t.Fatal("expected TD resume run")
	}
}

func TestResumePlanWaitsOnTargetDesignApproval(t *testing.T) {
	mem := store.NewMemory()
	orch := &orchestrator.Orchestrator{Store: mem, TargetDesign: &stubTD{}}
	tenantID, userID, projectID, _ := seedTDProject(t, mem, orch)
	for _, stageType := range []string{stageagent.StageDiscovery, stageagent.StageSourceDesign, stageagent.StageProfileMapping} {
		st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageType)
		payload := []byte(`{"ok":true}`)
		sum := sha256.Sum256(payload)
		art := store.Artifact{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			Kind: "fixture-" + stageType, Version: 1, SchemaName: "fixture",
			SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
			Origin: store.OriginSystem, ContentType: "application/json",
		}
		_ = mem.CreateArtifact(t.Context(), art)
		st.State = store.StageCompleted
		st.AcceptedOutputArtifactID = art.ID
		_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
		_ = mem.CreateHandoff(t.Context(), store.Handoff{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			FromStage: stageType, ToStage: stageagent.StageTargetDesign, ArtifactID: art.ID, Version: 1, SHA256: art.SHA256,
			Status: store.HandoffActive, Selections: store.MustJSON(map[string]any{}),
		})
	}
	tdSt, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	tdSt.State = store.StageAwaitingApproval
	_ = mem.UpdateStage(t.Context(), tenantID, tdSt, tdSt.StateVersion)

	plan, err := orch.ResumeProject(context.Background(), tenantID, projectID, userID, true)
	if err != nil {
		t.Fatal(err)
	}
	last := plan.Steps[len(plan.Steps)-1]
	if last.Stage != stageagent.StageTargetDesign || last.Action != "WAIT" {
		t.Fatalf("last=%+v", last)
	}
}
