package orchestrator

import (
	"context"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

func TestVerifyEnvelopeRejectsUnauthorizedProfile(t *testing.T) {
	actor := Actor{TenantID: "11111111-1111-1111-1111-111111111111", UserID: "op"}
	project := store.Project{ID: "p1", TenantID: actor.TenantID, ExecutionMode: modeGuided, SourceVMIDs: []string{"vm-111", "vm-222"}}
	agent := stubAgent{id: "discovery-agent", stage: stageDiscovery, profile: "unauthorized.v1"}
	env := ExecutionEnvelope{
		SchemaVersion: schemaExecution, TenantID: actor.TenantID, ProjectID: project.ID,
		Stage: stageDiscovery, AgentID: agent.id, ExecutionMode: modeGuided,
		AllowedToolProfile: "unauthorized.v1", InputArtifactRefs: []string{"in-1"}, ContextRef: "ctx-1",
	}
	if err := verifyEnvelope(actor, project, stageDiscovery, agent, env); err == nil {
		t.Fatal("expected unauthorized profile to fail")
	}
}

func TestVerifyEnvelopeAcceptsAuthorizedDiscovery(t *testing.T) {
	actor := Actor{TenantID: "11111111-1111-1111-1111-111111111111", UserID: "op"}
	project := store.Project{ID: "p1", TenantID: actor.TenantID, ExecutionMode: modeGuided, SourceVMIDs: []string{"vm-111", "vm-222"}}
	agent := stubAgent{id: "discovery-agent", stage: stageDiscovery, profile: "discovery-readonly.v1"}
	env := ExecutionEnvelope{
		SchemaVersion: schemaExecution, TenantID: actor.TenantID, ProjectID: project.ID,
		Stage: stageDiscovery, AgentID: agent.id, ExecutionMode: modeGuided,
		AllowedToolProfile: "discovery-readonly.v1", InputArtifactRefs: []string{"in-1"}, ContextRef: "ctx-1",
	}
	if err := verifyEnvelope(actor, project, stageDiscovery, agent, env); err != nil {
		t.Fatal(err)
	}
}

type stubAgent struct{ id, stage, profile string }

func (s stubAgent) AgentID() string     { return s.id }
func (s stubAgent) Stage() string       { return s.stage }
func (s stubAgent) ToolProfile() string { return s.profile }
func (s stubAgent) Run(context.Context, ExecutionEnvelope) (ResultEnvelope, error) {
	return ResultEnvelope{}, nil
}
