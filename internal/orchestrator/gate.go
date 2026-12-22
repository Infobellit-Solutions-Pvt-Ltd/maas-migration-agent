package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

func errApprovalRequired() *Error {
	return errConflict("upstream stage approval is required", ErrorDetail{Field: "stage", Issue: "approval_required"})
}

func errOutOfScope(message string) *Error {
	return errConflict(message, ErrorDetail{Field: "scope", Issue: "out_of_authorized_scope"})
}

func (o *Orchestrator) requireStartEligible(ctx context.Context, actor Actor, project store.Project, stages []store.Stage, st store.Stage, stageType string) error {
	if project.TenantID != actor.TenantID {
		return errUnauthorized()
	}
	if err := validateProjectVMScope(project, stageType); err != nil {
		return err
	}
	if project.Status == statusBlockedEscalation {
		return errConflict("project is blocked on engineering escalation", ErrorDetail{Field: "status", Issue: statusBlockedEscalation})
	}
	if project.Status == statusFailed {
		return errConflict("project is failed", ErrorDetail{Field: "status", Issue: statusFailed})
	}
	if project.ExecutionMode == modeGuided {
		for _, up := range stageUpstream[stageType] {
			if stageByType(stages, up).State == stateAwaitingApproval {
				return errApprovalRequired()
			}
		}
	}
	if st.State != stateReady {
		return errConflict("stage is not READY", ErrorDetail{Field: "stage", Issue: st.State})
	}
	if !upstreamComplete(stages, stageType) {
		if project.ExecutionMode == modeGuided {
			return errApprovalRequired()
		}
		return errConflict("upstream stages are not COMPLETED")
	}
	if project.ExecutionMode == modeGuided {
		if err := o.requireGrantedPins(ctx, actor, project, stages, stageType); err != nil {
			return err
		}
	}
	return o.requireScopedHandoffs(ctx, actor, project, stages, stageType)
}

func (o *Orchestrator) requireGrantedPins(ctx context.Context, actor Actor, project store.Project, stages []store.Stage, stageType string) error {
	approvals, err := o.store.ListApprovals(ctx, actor.TenantID, project.ID)
	if err != nil {
		return err
	}
	for _, up := range stageUpstream[stageType] {
		st := stageByType(stages, up)
		if st.AcceptedOutputArtifactID == nil {
			return errApprovalRequired()
		}
		artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, *st.AcceptedOutputArtifactID)
		if err != nil {
			return wrapStore(err)
		}
		if !hasGrantedPin(approvals, up, artifact) {
			return errApprovalRequired()
		}
	}
	return nil
}

func hasGrantedPin(approvals []store.Approval, stage string, artifact store.Artifact) bool {
	for _, a := range approvals {
		if a.ApprovalType == "STAGE" && a.Status == "GRANTED" && a.StageType == stage &&
			a.ArtifactID == artifact.ID && a.PayloadVersion == artifact.Version &&
			strings.EqualFold(a.PayloadSHA256, artifact.SHA256) {
			return true
		}
	}
	return false
}

func (o *Orchestrator) requireScopedHandoffs(ctx context.Context, actor Actor, project store.Project, stages []store.Stage, stageType string) error {
	upstream := stageUpstream[stageType]
	if len(upstream) == 0 {
		return nil
	}
	handoffs, err := o.store.ActiveHandoffsTo(ctx, actor.TenantID, project.ID, stageType)
	if err != nil {
		return err
	}
	for _, up := range upstream {
		st := stageByType(stages, up)
		if st.AcceptedOutputArtifactID == nil {
			return errConflict("upstream stages are not COMPLETED")
		}
		found := false
		for _, h := range handoffs {
			if h.FromStage != up || h.Status != "ACTIVE" {
				continue
			}
			if h.ArtifactID != *st.AcceptedOutputArtifactID {
				continue
			}
			if project.ExecutionMode == modeGuided && (h.StageApprovalID == nil || *h.StageApprovalID == "") {
				return errApprovalRequired()
			}
			found = true
			break
		}
		if !found {
			if project.ExecutionMode == modeGuided {
				return errApprovalRequired()
			}
			return errOutOfScope("accepted upstream handoff is required")
		}
	}
	return nil
}

func verifyEnvelope(actor Actor, project store.Project, stageType string, agent StageAgent, env ExecutionEnvelope) error {
	if agent == nil {
		return errOutOfScope("stage agent is required")
	}
	if env.SchemaVersion != schemaExecution {
		return errOutOfScope("execution envelope schema is invalid")
	}
	if env.TenantID != actor.TenantID || env.TenantID != project.TenantID || env.ProjectID != project.ID {
		return errOutOfScope("execution envelope tenant or project is out of scope")
	}
	if env.Stage != stageType || env.AgentID != agent.AgentID() {
		return errOutOfScope("execution envelope agent does not match the stage")
	}
	if env.ExecutionMode != project.ExecutionMode {
		return errOutOfScope("execution envelope mode does not match the project")
	}
	wantProfile := stageProfile[stageType]
	if env.AllowedToolProfile != wantProfile || agent.ToolProfile() != wantProfile {
		return errOutOfScope("execution envelope tool profile is not authorized")
	}
	if env.ContextRef == "" || len(env.InputArtifactRefs) == 0 {
		return errOutOfScope("execution envelope is missing scoped inputs")
	}
	if err := validateProjectVMScope(project, stageType); err != nil {
		return err
	}
	return nil
}

func validateProjectVMScope(project store.Project, stageType string) error {
	if project.MigrationPath == pathVMwareToHyperV {
		if stageType == stageDiscovery {
			return nil
		}
		if len(project.SourceVMIDs) < 1 {
			return errOutOfScope("operator must select at least one VM after Discovery")
		}
		return nil
	}
	if len(project.SourceVMIDs) != 2 {
		return errOutOfScope("project VM scope is invalid")
	}
	return nil
}

func (o *Orchestrator) verifyEnvelope(ctx context.Context, actor Actor, project store.Project, stageType string, agent StageAgent, env ExecutionEnvelope) error {
	if err := verifyEnvelope(actor, project, stageType, agent, env); err != nil {
		return err
	}
	raw, err := jsonMarshal(env)
	if err != nil {
		return errOutOfScope("execution envelope is invalid")
	}
	if containsSecret(raw) {
		return errOutOfScope("execution envelope contains secret material")
	}
	ids := append([]string{env.ContextRef}, env.InputArtifactRefs...)
	seen := map[string]struct{}{}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		art, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, id)
		if err != nil {
			return wrapStore(err)
		}
		if containsSecret(art.PayloadBytes) {
			return errOutOfScope("execution inputs contain secret material")
		}
	}
	return nil
}

func jsonMarshal(v any) ([]byte, error) {
	return json.Marshal(v)
}
