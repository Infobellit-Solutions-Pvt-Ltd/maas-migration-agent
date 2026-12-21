package real

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/contract"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

type stubInner struct {
	id, stage, profile string
	res                stageagent.ResultEnvelope
	err                error
	gotEnv             stageagent.ExecutionEnvelope
}

func (s *stubInner) AgentID() string     { return s.id }
func (s *stubInner) Stage() string       { return s.stage }
func (s *stubInner) ToolProfile() string { return s.profile }
func (s *stubInner) Run(_ context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
	s.gotEnv = env
	return s.res, s.err
}

func TestStageAdapterEnvelopeValidation(t *testing.T) {
	inner := &stubInner{
		id:      stageagent.AgentDiscovery,
		stage:   stageagent.StageDiscovery,
		profile: stageagent.ProfileDiscoveryReadonly,
		res: stageagent.ResultEnvelope{
			ExecutionID:       "ex-1",
			AgentID:           stageagent.AgentDiscovery,
			Outcome:           stageagent.OutcomeSucceeded,
			OutputSchema:      "discovery-output.v1",
			OutputArtifactRef: "art-out",
			OutputSHA256:      "abc",
		},
	}
	ad := &stageAdapter{inner: inner, store: store.NewMemory()}

	base := contract.ExecutionEnvelope{
		ExecutionID:        "ex-1",
		TenantID:           "t-1",
		ProjectID:          "p-1",
		Stage:              stageagent.StageDiscovery,
		AgentID:            stageagent.AgentDiscovery,
		AllowedToolProfile: stageagent.ProfileDiscoveryReadonly,
		Attempt:            1,
		ExecutionMode:      stageagent.ModeAutonomous,
		Deadline:           time.Now().Add(time.Minute),
	}

	// Unauthorized tool profile rejected.
	badProfile := base
	badProfile.AllowedToolProfile = "unauthorized.v1"
	if _, err := ad.Run(context.Background(), badProfile); err == nil {
		t.Fatal("expected unauthorized profile error")
	}

	// Wrong stage rejected.
	badStage := base
	badStage.Stage = stageagent.StageSourceDesign
	if _, err := ad.Run(context.Background(), badStage); err == nil {
		t.Fatal("expected stage mismatch error")
	}

	// Missing tenant rejected.
	badTenant := base
	badTenant.TenantID = ""
	if _, err := ad.Run(context.Background(), badTenant); err == nil {
		t.Fatal("expected missing tenant error")
	}

	// Secret in envelope rejected.
	secretEnv := base
	secretEnv.TraceID = "ibm_api_key=leak"
	if _, err := ad.Run(context.Background(), secretEnv); err == nil {
		t.Fatal("expected secret rejection")
	}

	// Valid envelope succeeds and maps result.
	got, err := ad.Run(context.Background(), base)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Status != "COMPLETED" || got.OutputArtifactRef != "art-out" || got.OutputSHA256 != "abc" {
		t.Fatalf("got = %+v", got)
	}
	if inner.gotEnv.TenantID != "t-1" || inner.gotEnv.ProjectID != "p-1" || inner.gotEnv.Trigger != stageagent.TriggerInitial {
		t.Fatalf("inner env = %+v", inner.gotEnv)
	}
}

func TestFromStageResultOutcomeMapping(t *testing.T) {
	// SUCCEEDED -> COMPLETED
	r1 := fromStageResult(stageagent.ResultEnvelope{Outcome: stageagent.OutcomeSucceeded})
	if r1.Status != "COMPLETED" {
		t.Fatalf("succeeded -> %s", r1.Status)
	}

	// NEEDS_INPUT -> FAILED
	r2 := fromStageResult(stageagent.ResultEnvelope{Outcome: stageagent.OutcomeNeedsInput})
	if r2.Status != "FAILED" {
		t.Fatalf("needs_input -> %s", r2.Status)
	}

	// BLOCKED with UNSUPPORTED blocker + artifact -> COMPLETED (so validator routes to BLOCKED_ESCALATION)
	r3 := fromStageResult(stageagent.ResultEnvelope{
		Outcome:           stageagent.OutcomeBlocked,
		OutputArtifactRef: "art-1",
		Blockers: []stageagent.Blocker{{
			Code: "os_unsupported", Category: stageagent.CategoryUnsupported, Message: "unsupported OS",
		}},
	})
	if r3.Status != "COMPLETED" {
		t.Fatalf("blocked unsupported -> %s", r3.Status)
	}
	var blockers []stageagent.Blocker
	if err := json.Unmarshal(r3.Blockers, &blockers); err != nil || len(blockers) != 1 {
		t.Fatalf("blockers = %s err=%v", string(r3.Blockers), err)
	}

	// BLOCKED without UNSUPPORTED -> FAILED
	r4 := fromStageResult(stageagent.ResultEnvelope{
		Outcome: stageagent.OutcomeBlocked,
		Blockers: []stageagent.Blocker{{
			Code: "missing_info", Category: stageagent.CategoryMissingInfo,
		}},
	})
	if r4.Status != "FAILED" {
		t.Fatalf("blocked non-unsupported -> %s", r4.Status)
	}
}

func TestRegistryReturnsAllFourStages(t *testing.T) {
	reg := registryWithStore(store.NewMemory(), Deps{})
	for _, want := range []string{
		stageagent.StageDiscovery,
		stageagent.StageSourceDesign,
		stageagent.StageProfileMapping,
		stageagent.StageTargetDesign,
	} {
		ag, ok := reg[want]
		if !ok || ag == nil || ag.Stage() != want {
			t.Fatalf("missing or mismatched agent for %s: %+v", want, ag)
		}
	}
}
