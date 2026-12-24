package agentsorch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/failurerouter"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stagevalidate"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// SourceDesignRunner is the StageAgent for Source Design.
type SourceDesignRunner interface {
	Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error)
}

// EnsureSourceDesignInput writes initial source-design-input pinned to Discovery output.
func (o *Orchestrator) EnsureSourceDesignInput(ctx context.Context, tenantID, projectID string, discArt store.Artifact) (store.Artifact, error) {
	vms, _ := o.Store.ListProjectVMs(ctx, tenantID, projectID)
	ids := make([]string, 0, len(vms))
	for _, v := range vms {
		ids = append(ids, v.SourceVMID)
	}
	if len(ids) == 0 {
		ids = discoverySelectedVMIDs(discArt)
	}
	input := stageagent.NewSourceDesignInput(stageagent.ArtifactRef{
		ArtifactID: discArt.ID, Version: discArt.Version, SHA256: discArt.SHA256,
	}, ids)
	return o.writeSourceDesignInputArtifact(ctx, tenantID, projectID, input, store.OriginSystem, "")
}

// discoverySelectedVMIDs returns the VM set Discovery selected when the project
// was created without an explicit source VM list.
func discoverySelectedVMIDs(discArt store.Artifact) []string {
	var out stageagent.DiscoveryOutput
	if json.Unmarshal(discArt.PayloadJSON, &out) != nil {
		return nil
	}
	return append([]string(nil), out.SelectedVMs...)
}

// sourceDesignValidationVMIDs is the VM set Source Design validation must match.
// VMware projects may omit source VM IDs and mean every discovered VM. Those IDs
// are recorded on the Discovery output, and earlier inputs may still have an empty list.
func (o *Orchestrator) sourceDesignValidationVMIDs(ctx context.Context, tenantID, projectID string, input stageagent.SourceDesignInput) []string {
	vms, _ := o.Store.ListProjectVMs(ctx, tenantID, projectID)
	ids := make([]string, 0, len(vms))
	for _, v := range vms {
		ids = append(ids, v.SourceVMID)
	}
	if len(ids) > 0 {
		return ids
	}
	if len(input.SelectedVMIDs) > 0 {
		return append([]string(nil), input.SelectedVMIDs...)
	}
	if input.DiscoveryRef.ArtifactID == "" {
		return ids
	}
	dArt, err := o.Store.GetArtifact(ctx, tenantID, input.DiscoveryRef.ArtifactID)
	if err != nil {
		return ids
	}
	if selected := discoverySelectedVMIDs(dArt); len(selected) > 0 {
		return selected
	}
	return ids
}

func (o *Orchestrator) writeSourceDesignInputArtifact(ctx context.Context, tenantID, projectID string, input stageagent.SourceDesignInput, origin, parentID string) (store.Artifact, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return store.Artifact{}, err
	}
	sum := sha256.Sum256(payload)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindSourceDesignInput)
	if err != nil {
		return store.Artifact{}, err
	}
	a := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindSourceDesignInput, Version: ver, SchemaName: stageagent.SchemaSourceDesignInput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: origin, ParentArtifactID: parentID, ContentType: "application/json",
	}
	if err := o.Store.CreateArtifact(ctx, a); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if err != nil {
		return store.Artifact{}, err
	}
	st.LatestInputArtifactID = a.ID
	if st.AcceptedInputArtifactID == "" {
		st.AcceptedInputArtifactID = a.ID
	}
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	return a, nil
}

// RunSourceDesign starts or re-runs Source Design with the given trigger.
func (o *Orchestrator) RunSourceDesign(ctx context.Context, tenantID, projectID, trigger, actorID string, inputVersion int) (store.AgentExecution, error) {
	if o.SourceDesign == nil {
		return store.AgentExecution{}, fmt.Errorf("source design agent not wired")
	}
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.AgentExecution{}, err
	}
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.AgentExecution{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if err != nil {
		return store.AgentExecution{}, err
	}
	switch st.State {
	case store.StageReady, store.StageCompleted, store.StageAwaitingApproval, store.StageValidationFailed, store.StageFailed, store.StageAwaitingInput:
	default:
		if st.State == store.StageRunning {
			return store.AgentExecution{}, ErrBadState
		}
		if st.State == store.StageNotStarted {
			return store.AgentExecution{}, ErrBadState
		}
	}

	inputArt, err := o.resolveSourceDesignInput(ctx, tenantID, projectID, st, inputVersion)
	if err != nil {
		return store.AgentExecution{}, err
	}
	attempt, err := o.Store.NextAttemptNo(ctx, st.ID)
	if err != nil {
		return store.AgentExecution{}, err
	}
	execID := uuid.NewString()
	fencing := int64(st.StateVersion + attempt)
	exec := store.AgentExecution{
		ID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		AgentID: stageagent.AgentSourceDesign, WorkflowType: "STAGE", AttemptNo: attempt,
		State: store.ExecRunning, Trigger: trigger, FencingToken: fencing,
		InputRefs: store.MustJSON(map[string]any{
			"artifact_id": inputArt.ID, "version": inputArt.Version, "sha256": inputArt.SHA256,
		}),
		Blockers: store.MustJSON([]any{}), Warnings: store.MustJSON([]any{}),
		StartedAt: o.now(),
	}
	if err := o.Store.CreateExecution(ctx, exec); err != nil {
		return store.AgentExecution{}, err
	}
	st.State = store.StageRunning
	st.CurrentExecutionID = execID
	st.PauseReason = ""
	if err := o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion); err != nil {
		return store.AgentExecution{}, err
	}
	_ = o.Store.UpdateProjectStatus(ctx, tenantID, projectID, store.ProjectInProgress)
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_STARTED", map[string]any{"execution_id": execID, "attempt_no": attempt, "trigger": trigger, "stage": stageagent.StageSourceDesign})

	env := stageagent.ExecutionEnvelope{
		ExecutionID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		Stage: stageagent.StageSourceDesign, AgentID: stageagent.AgentSourceDesign,
		AttemptNo: attempt, Trigger: trigger, ExecutionMode: project.ExecutionMode,
		FencingToken: fencing, AccountRef: project.AccountRef,
		InputRef: stageagent.ArtifactRef{ArtifactID: inputArt.ID, Version: inputArt.Version, SHA256: inputArt.SHA256},
		Deadline: o.now().Add(2 * time.Minute),
	}

	result, runErr := o.SourceDesign.Run(ctx, env)
	return o.finishSourceDesign(ctx, tenantID, projectID, project, exec, result, runErr, actorID, 0)
}

func (o *Orchestrator) resolveSourceDesignInput(ctx context.Context, tenantID, projectID string, st store.Stage, version int) (store.Artifact, error) {
	if version > 0 {
		return o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindSourceDesignInput, version)
	}
	id := st.LatestInputArtifactID
	if id == "" {
		id = st.AcceptedInputArtifactID
	}
	if id == "" {
		return store.Artifact{}, store.ErrNotFound
	}
	return o.Store.GetArtifact(ctx, tenantID, id)
}

func (o *Orchestrator) finishSourceDesign(ctx context.Context, tenantID, projectID string, project store.Project, exec store.AgentExecution, result stageagent.ResultEnvelope, runErr error, actorID string, autoRetries int) (store.AgentExecution, error) {
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if err != nil {
		return exec, err
	}
	exec.CompletedAt = o.now()
	if runErr != nil && result.Outcome == "" {
		result.Outcome = stageagent.OutcomeFailed
		result.FailureCategory = "analysis_failed"
	}
	exec.Outcome = result.Outcome
	exec.Summary = result.Summary
	exec.FailureCategory = result.FailureCategory
	exec.OutputSchema = result.OutputSchema
	exec.OutputArtifactID = result.OutputArtifactRef
	exec.OutputSHA256 = result.OutputSHA256
	exec.Blockers = store.MustJSON(result.Blockers)
	exec.Warnings = store.MustJSON(result.Warnings)

	if result.Outcome == stageagent.OutcomeNeedsInput {
		exec.State = store.ExecCompleted
		_ = o.Store.UpdateExecution(ctx, exec)
		return o.pauseSourceDesignMissingInfo(ctx, tenantID, projectID, st, exec, result.Blockers, actorID)
	}

	if result.Outcome == stageagent.OutcomeFailed || result.OutputArtifactRef == "" {
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		diag := failurerouter.Classify(exec.ID, stageagent.StageSourceDesign, exec.FailureCategory, "", exec.AttemptNo, exec.Trigger, autoRetries)
		if diag.RecommendedAction == failurerouter.ActionAutoRetry {
			_ = o.audit(ctx, tenantID, projectID, actorID, "AUTO_RETRY_SCHEDULED", map[string]any{"execution_id": exec.ID})
			st.State = store.StageReady
			_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
			return o.RunSourceDesign(ctx, tenantID, projectID, stageagent.TriggerAutoRetry, actorID, 0)
		}
		return o.pauseSourceDesignException(ctx, tenantID, projectID, st, exec, diag, actorID)
	}

	exec.State = store.ExecCompleted
	_ = o.Store.UpdateExecution(ctx, exec)
	_ = o.audit(ctx, tenantID, projectID, actorID, "OUTPUT_SUBMITTED", map[string]any{"execution_id": exec.ID, "artifact_id": exec.OutputArtifactID})

	art, err := o.Store.GetArtifact(ctx, tenantID, exec.OutputArtifactID)
	if err != nil {
		return exec, err
	}
	var sdOut stageagent.SourceDesignOutput
	_ = json.Unmarshal(art.PayloadJSON, &sdOut)
	diagramSHA := sdOut.DiagramSHA256
	if sdOut.DiagramRef != nil && sdOut.DiagramRef.SHA256 != "" {
		diagramSHA = sdOut.DiagramRef.SHA256
	}

	var input stageagent.SourceDesignInput
	if st.LatestInputArtifactID != "" {
		if inArt, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
			_ = json.Unmarshal(inArt.PayloadJSON, &input)
		}
	}
	ids := o.sourceDesignValidationVMIDs(ctx, tenantID, projectID, input)
	discHash := ""
	if input.DiscoveryRef.ArtifactID != "" {
		if dArt, err := o.Store.GetArtifact(ctx, tenantID, input.DiscoveryRef.ArtifactID); err == nil {
			var dout stageagent.DiscoveryOutput
			if json.Unmarshal(dArt.PayloadJSON, &dout) == nil {
				discHash = dout.InventoryHash
			}
		}
	}

	report, err := stagevalidate.ValidateSourceDesign(ctx, stagevalidate.SourceDesignInput{
		SourceVMIDs: ids, ExecutionMode: project.ExecutionMode,
		ArtifactID: art.ID, ArtifactVersion: art.Version, ArtifactSHA256: art.SHA256,
		ExecutionID: exec.ID, Payload: art.PayloadJSON,
		DiscoveryInventoryHash: discHash, Overlay: input.Overlay, DiagramSHA256: diagramSHA,
		MaxXMLBytes: input.Limits.MaxXMLBytes,
	})
	if err != nil {
		return exec, err
	}
	val := store.StageValidation{
		ID: report.ValidationID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		ExecutionID: exec.ID, ArtifactID: art.ID, ArtifactSHA256: art.SHA256,
		ValidatorVersion: report.ValidatorVersion, PolicyVersion: report.PolicyVersion,
		Verdict: report.Verdict, Acceptance: report.Acceptance, Report: store.MustJSON(report),
	}
	_ = o.Store.CreateValidation(ctx, val)
	exec.ValidationVerdict = report.Verdict
	_ = o.Store.UpdateExecution(ctx, exec)
	_ = o.audit(ctx, tenantID, projectID, actorID, "VALIDATION_RECORDED", map[string]any{"verdict": report.Verdict, "execution_id": exec.ID})

	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	st.State = store.StageOutputSubmitted
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)

	switch report.Verdict {
	case stageagent.VerdictAccepted:
		return o.acceptSourceDesign(ctx, tenantID, projectID, project, st, exec, art, actorID, report.Acceptance)
	case stageagent.VerdictNeedsInput:
		return o.pauseSourceDesignMissingInfo(ctx, tenantID, projectID, st, exec, result.Blockers, actorID)
	case stageagent.VerdictUnsupported:
		return o.escalateSourceDesign(ctx, tenantID, projectID, st, exec, actorID)
	default:
		st.State = store.StageValidationFailed
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		diag := failurerouter.Classify(exec.ID, stageagent.StageSourceDesign, "validation_rejected", report.Verdict, exec.AttemptNo, exec.Trigger, autoRetries)
		return o.pauseSourceDesignException(ctx, tenantID, projectID, st, exec, diag, actorID)
	}
}

func (o *Orchestrator) acceptSourceDesign(ctx context.Context, tenantID, projectID string, project store.Project, st store.Stage, exec store.AgentExecution, art store.Artifact, actorID, acceptance string) (store.AgentExecution, error) {
	if project.ExecutionMode == stageagent.ModeGuided {
		st.State = store.StageAwaitingApproval
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		return exec, nil
	}
	return o.completeSourceDesign(ctx, tenantID, projectID, st, exec, art, "", actorID, true)
}

func (o *Orchestrator) completeSourceDesign(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, art store.Artifact, approvalID, actorID string, auto bool) (store.AgentExecution, error) {
	_ = o.Store.SupersedeHandoffsFrom(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	_ = o.invalidateDownstream(ctx, tenantID, projectID, []string{"PROFILE_MAPPING", "TARGET_DESIGN"}, actorID)

	for _, to := range []string{"PROFILE_MAPPING", "TARGET_DESIGN"} {
		h := store.Handoff{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			FromStage: stageagent.StageSourceDesign, ToStage: to, SourceExecutionID: exec.ID,
			ArtifactID: art.ID, Version: art.Version, SHA256: art.SHA256,
			ContractSchema: stageagent.SchemaSourceDesignOutput, ValidationStatus: stageagent.VerdictAccepted,
			StageApprovalID: approvalID, Status: store.HandoffActive,
		}
		if err := o.Store.CreateHandoff(ctx, h); err != nil {
			return exec, err
		}
		_ = o.audit(ctx, tenantID, projectID, actorID, "HANDOFF_CREATED", map[string]any{"to_stage": to, "artifact_id": art.ID, "version": art.Version})
	}
	st.State = store.StageCompleted
	st.AcceptedOutputArtifactID = art.ID
	st.AcceptedInputArtifactID = st.LatestInputArtifactID
	st.PauseReason = ""
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)

	if pm, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping); err == nil && (pm.State == store.StageNotStarted || pm.State == store.StageReady) {
		pm.State = store.StageReady
		_ = o.Store.UpdateStage(ctx, tenantID, pm, pm.StateVersion)
		if _, err := o.EnsureProfileMappingInput(ctx, tenantID, projectID, art); err != nil {
			return exec, err
		}
	}

	if auto {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_AUTO_ACCEPTED", map[string]any{"artifact_id": art.ID, "stage": stageagent.StageSourceDesign})
	} else {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_APPROVED", map[string]any{"artifact_id": art.ID, "approval_id": approvalID})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_COMPLETED", map[string]any{"execution_id": exec.ID})
	return exec, nil
}

// ApproveSourceDesign grants Guided stage approval for the exact artifact version/sha.
func (o *Orchestrator) ApproveSourceDesign(ctx context.Context, tenantID, projectID, artifactID string, version int, sha256Sum, approverID string) (store.Approval, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Approval{}, err
	}
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.Approval{}, err
	}
	if project.ExecutionMode == stageagent.ModeAutonomous {
		return store.Approval{}, ErrNotApplicable
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if err != nil {
		return store.Approval{}, err
	}
	if st.State != store.StageAwaitingApproval {
		return store.Approval{}, ErrBadState
	}
	art, err := o.Store.GetArtifact(ctx, tenantID, artifactID)
	if err != nil {
		return store.Approval{}, err
	}
	if art.Version != version || art.SHA256 != sha256Sum {
		return store.Approval{}, store.ErrConflict
	}
	val, err := o.Store.LatestValidation(ctx, tenantID, st.ID)
	if err != nil || val.Verdict != stageagent.VerdictAccepted || val.ArtifactID != artifactID {
		return store.Approval{}, store.ErrConflict
	}
	approval := store.Approval{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		ApprovalType: "STAGE", PayloadVersion: version, PayloadSHA256: sha256Sum,
		ApproverUserID: approverID, Status: "GRANTED",
	}
	if err := o.Store.CreateApproval(ctx, approval); err != nil {
		return store.Approval{}, err
	}
	exec, err := o.Store.GetExecution(ctx, tenantID, st.CurrentExecutionID)
	if err != nil {
		return store.Approval{}, err
	}
	_, err = o.completeSourceDesign(ctx, tenantID, projectID, st, exec, art, approval.ID, approverID, false)
	return approval, err
}

// EditSourceDesignInput applies overlay-only patches.
func (o *Orchestrator) EditSourceDesignInput(ctx context.Context, tenantID, projectID string, expectedVersion int, baseVersion int, patch map[string]any, reason, actorID string, thenRerun bool) (store.Artifact, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if err != nil {
		return store.Artifact{}, err
	}
	if st.StateVersion != expectedVersion {
		return store.Artifact{}, store.ErrStageVersionMismatch
	}
	if st.State == store.StageRunning || st.State == store.StageOutputSubmitted {
		return store.Artifact{}, ErrBadState
	}
	base, err := o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindSourceDesignInput, baseVersion)
	if err != nil {
		return store.Artifact{}, err
	}
	var input stageagent.SourceDesignInput
	if err := json.Unmarshal(base.PayloadJSON, &input); err != nil {
		return store.Artifact{}, err
	}
	if err := applySourceDesignPatch(&input, patch); err != nil {
		return store.Artifact{}, err
	}
	art, err := o.writeSourceDesignInputArtifact(ctx, tenantID, projectID, input, store.OriginUserEdit, base.ID)
	if err != nil {
		return store.Artifact{}, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "INPUT_EDITED", map[string]any{"reason": reason, "version": art.Version, "stage": stageagent.StageSourceDesign})
	if err := o.recordOverlayRevision(ctx, tenantID, projectID, actorID, reason, input.Overlay, art.ID); err != nil {
		return store.Artifact{}, err
	}
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if st.State == store.StageAwaitingInput {
		st.State = store.StageReady
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	}
	if thenRerun {
		_, err = o.RunSourceDesign(ctx, tenantID, projectID, stageagent.TriggerReExecution, actorID, art.Version)
	}
	return art, err
}

func applySourceDesignPatch(input *stageagent.SourceDesignInput, patch map[string]any) error {
	for _, forbidden := range []string{"discovery_ref", "selected_vm_ids", "limits", "allow_partial", "schema_version"} {
		if _, ok := patch[forbidden]; ok {
			return store.ErrInvalid
		}
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return store.ErrInvalid
	}
	var p struct {
		Overlay *stageagent.Overlay `json:"overlay"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return store.ErrInvalid
	}
	if p.Overlay != nil {
		input.Overlay = *p.Overlay
	}
	return nil
}

func (o *Orchestrator) pauseSourceDesignMissingInfo(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, blockers []stageagent.Blocker, actorID string) (store.AgentExecution, error) {
	st.State = store.StageAwaitingInput
	st.PauseReason = store.DecisionKindMissingInfo
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	seen := map[string]bool{}
	for _, b := range blockers {
		if b.Severity != stageagent.SeverityBlocker || seen[b.Code] {
			continue
		}
		seen[b.Code] = true
		d := store.StageDecision{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID, ExecutionID: exec.ID,
			Kind: store.DecisionKindMissingInfo, Code: b.Code, Prompt: b.Message,
			AnswerSchema: store.MustJSON(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"overlay": map[string]any{"type": "object"},
				},
			}),
			ResolvableBy: b.ResolvableBy, Status: store.DecisionOpen,
		}
		_ = o.Store.CreateDecision(ctx, d)
		_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_OPENED", map[string]any{"decision_id": d.ID, "code": b.Code})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "MISSING_INFO", "stage": stageagent.StageSourceDesign})
	return exec, nil
}

func (o *Orchestrator) pauseSourceDesignException(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, diag failurerouter.Diagnosis, actorID string) (store.AgentExecution, error) {
	st.State = store.StageAwaitingInput
	st.PauseReason = store.DecisionKindException
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	d := store.StageDecision{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID, ExecutionID: exec.ID,
		Kind: store.DecisionKindException, Code: firstCode(diag.Codes), Prompt: "Source Design exception; retry or escalate",
		AnswerSchema: store.MustJSON(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{"enum": []string{"RETRY", "ESCALATE"}},
			},
		}),
		ResolvableBy: stageagent.ResolvableOperator, Status: store.DecisionOpen,
	}
	_ = o.Store.CreateDecision(ctx, d)
	_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_OPENED", map[string]any{"decision_id": d.ID, "kind": "EXCEPTION"})
	_ = o.audit(ctx, tenantID, projectID, actorID, "FAILURE_DIAGNOSED", map[string]any{"class": diag.FailureClass, "action": diag.RecommendedAction})
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "EXCEPTION", "stage": stageagent.StageSourceDesign})
	return exec, nil
}

func (o *Orchestrator) escalateSourceDesign(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, actorID string) (store.AgentExecution, error) {
	st.State = store.StageBlockedEscalation
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	_ = o.Store.UpdateProjectStatus(ctx, tenantID, projectID, store.ProjectBlockedEscalation)
	esc := store.EngineeringEscalation{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceStage: stageagent.StageSourceDesign,
		Category: "UNSUPPORTED", Description: "Source Design unsupported", AssignedEngineeringRole: store.RoleEngineer,
		Status: "OPEN", AffectedResourceIDs: store.MustJSON([]string{}), EvidenceRefs: store.MustJSON([]string{exec.OutputArtifactID}),
	}
	_ = o.Store.CreateEscalation(ctx, esc)
	_ = o.audit(ctx, tenantID, projectID, actorID, "ESCALATION_OPENED", map[string]any{"escalation_id": esc.ID})
	return exec, nil
}

func (o *Orchestrator) invalidateDownstream(ctx context.Context, tenantID, projectID string, stages []string, actorID string) error {
	for _, stageType := range stages {
		st, err := o.Store.GetStage(ctx, tenantID, projectID, stageType)
		if err != nil {
			continue
		}
		if st.AcceptedOutputArtifactID == "" && st.State == store.StageNotStarted {
			continue
		}
		st.AcceptedOutputArtifactID = ""
		if st.State == store.StageCompleted || st.State == store.StageAwaitingApproval || st.State == store.StageReady {
			st.State = store.StageNotStarted
		}
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		_ = o.audit(ctx, tenantID, projectID, actorID, "HANDOFF_SUPERSEDED", map[string]any{"stage": stageType})
	}
	return nil
}

// ReplaceSourceDesignDiagram stores operator-edited draw.io XML as a new companion
// and bumps the source-design-output version to point at it. Visual-only; does not mutate overlay/Discovery.
func (o *Orchestrator) ReplaceSourceDesignDiagram(ctx context.Context, tenantID, projectID string, xml []byte, reason, actorID string) (diagArt, outArt store.Artifact, err error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	switch st.State {
	case store.StageReady, store.StageAwaitingApproval, store.StageAwaitingInput, store.StageValidationFailed:
	default:
		return store.Artifact{}, store.Artifact{}, fmt.Errorf("%w: diagram replace not allowed in state %s", ErrBadState, st.State)
	}
	if st.CurrentExecutionID == "" {
		return store.Artifact{}, store.Artifact{}, store.ErrNotFound
	}
	maxXML := stageagent.DefaultSourceDesignLimits().MaxXMLBytes
	if len(xml) == 0 || len(xml) > maxXML {
		return store.Artifact{}, store.Artifact{}, store.ErrInvalid
	}
	trimmed := bytes.TrimSpace(xml)
	if !bytes.Contains(trimmed, []byte("<mxfile")) && !bytes.Contains(trimmed, []byte("mxGraphModel")) {
		return store.Artifact{}, store.Artifact{}, store.ErrInvalid
	}

	exec, err := o.Store.GetExecution(ctx, tenantID, st.CurrentExecutionID)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	if exec.OutputArtifactID == "" {
		return store.Artifact{}, store.Artifact{}, store.ErrNotFound
	}
	curOut, err := o.Store.GetArtifact(ctx, tenantID, exec.OutputArtifactID)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	var out stageagent.SourceDesignOutput
	if err := json.Unmarshal(curOut.PayloadJSON, &out); err != nil {
		return store.Artifact{}, store.Artifact{}, store.ErrInvalid
	}

	parentDiagID := ""
	if out.DiagramRef != nil {
		parentDiagID = out.DiagramRef.ArtifactID
	}
	sum := sha256.Sum256(trimmed)
	diagSHA := hex.EncodeToString(sum[:])
	diagVer, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindSourceDesignDiagram)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	diagArt = store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindSourceDesignDiagram, Version: diagVer, SchemaName: stageagent.SchemaSourceDesignDiagram,
		// XML is binary companion data — never put mxfile into payload_json (JSONB).
		SHA256: diagSHA, PayloadBytes: append([]byte(nil), trimmed...), PayloadJSON: nil,
		Sensitivity: "restricted", Origin: store.OriginUserEdit, ParentArtifactID: parentDiagID,
		ContentType: "application/xml", CreatedByExecutionID: exec.ID,
	}
	if err := o.Store.CreateArtifact(ctx, diagArt); err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}

	out.DiagramRef = &stageagent.ArtifactRef{ArtifactID: diagArt.ID, Version: diagArt.Version, SHA256: diagSHA}
	out.DiagramSHA256 = diagSHA
	if out.ArtifactHashes == nil {
		out.ArtifactHashes = map[string]string{}
	}
	out.ArtifactHashes["diagram"] = diagSHA
	out.Review.Status = "pending"
	out.Review.ArtifactHash = diagSHA
	if out.Platform == "vmware" {
		coverage := []string{}
		xmlText := string(trimmed)
		for _, r := range out.Topology.Resources {
			if r.Kind != "vm" {
				continue
			}
			key := "vm:" + r.ID
			if strings.Contains(xmlText, `data-resource-key="`+key+`"`) {
				coverage = append(coverage, key)
			}
		}
		out.DiagramCoverage = coverage
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	outSum := sha256.Sum256(payload)
	outVer, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindSourceDesignOutput)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	outArt = store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindSourceDesignOutput, Version: outVer, SchemaName: stageagent.SchemaSourceDesignOutput,
		SHA256: hex.EncodeToString(outSum[:]), PayloadJSON: payload, Sensitivity: "restricted",
		Origin: store.OriginUserEdit, ParentArtifactID: curOut.ID, ContentType: "application/json",
		CreatedByExecutionID: exec.ID,
	}
	if err := o.Store.CreateArtifact(ctx, outArt); err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}

	exec.OutputArtifactID = outArt.ID
	exec.OutputSHA256 = outArt.SHA256
	if err := o.Store.UpdateExecution(ctx, exec); err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}

	// Re-record validation against the new output so Guided approve matches artifact id/sha.
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	var input stageagent.SourceDesignInput
	if st.LatestInputArtifactID != "" {
		if inArt, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
			_ = json.Unmarshal(inArt.PayloadJSON, &input)
		}
	}
	ids := o.sourceDesignValidationVMIDs(ctx, tenantID, projectID, input)
	discHash := ""
	if input.DiscoveryRef.ArtifactID != "" {
		if dArt, err := o.Store.GetArtifact(ctx, tenantID, input.DiscoveryRef.ArtifactID); err == nil {
			var dout stageagent.DiscoveryOutput
			if json.Unmarshal(dArt.PayloadJSON, &dout) == nil {
				discHash = dout.InventoryHash
			}
		}
	}
	report, err := stagevalidate.ValidateSourceDesign(ctx, stagevalidate.SourceDesignInput{
		SourceVMIDs: ids, ExecutionMode: project.ExecutionMode,
		ArtifactID: outArt.ID, ArtifactVersion: outArt.Version, ArtifactSHA256: outArt.SHA256,
		ExecutionID: exec.ID, Payload: outArt.PayloadJSON,
		DiscoveryInventoryHash: discHash, Overlay: input.Overlay, DiagramSHA256: diagSHA,
		MaxXMLBytes: input.Limits.MaxXMLBytes,
	})
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	createdAt := o.now()
	if prev, err := o.Store.LatestValidation(ctx, tenantID, st.ID); err == nil && !createdAt.After(prev.CreatedAt) {
		createdAt = prev.CreatedAt.Add(time.Millisecond)
	}
	val := store.StageValidation{
		ID: report.ValidationID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		ExecutionID: exec.ID, ArtifactID: outArt.ID, ArtifactSHA256: outArt.SHA256,
		ValidatorVersion: report.ValidatorVersion, PolicyVersion: report.PolicyVersion,
		Verdict: report.Verdict, Acceptance: report.Acceptance, Report: store.MustJSON(report),
		CreatedAt: createdAt,
	}
	_ = o.Store.CreateValidation(ctx, val)
	exec.ValidationVerdict = report.Verdict
	_ = o.Store.UpdateExecution(ctx, exec)

	if reason == "" {
		reason = "operator diagram replace"
	}
	if _, err := o.CreateRevision(ctx, tenantID, projectID, actorID, RevisionRequest{
		Stage: stageagent.StageSourceDesign, ChangeType: "diagram_visual", Reason: reason,
		ArtifactID: outArt.ID, ArtifactSHA256: outArt.SHA256, VisualOnly: true,
	}); err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "DIAGRAM_REPLACED", map[string]any{
		"reason": reason, "diagram_artifact_id": diagArt.ID, "diagram_version": diagArt.Version,
		"output_artifact_id": outArt.ID, "output_version": outArt.Version, "execution_id": exec.ID,
		"stage_state": st.State, "validation_verdict": report.Verdict,
	})
	return diagArt, outArt, nil
}

// AnswerSourceDesignDecision answers an open Source Design decision.
func (o *Orchestrator) AnswerSourceDesignDecision(ctx context.Context, tenantID, projectID string, st store.Stage, d store.StageDecision, expectedVersion int, answer map[string]any, actorID, comment string) error {
	if st.StateVersion != expectedVersion {
		return store.ErrStageVersionMismatch
	}
	now := o.now()
	d.Status = store.DecisionAnswered
	d.AnsweredBy = actorID
	d.AnsweredAt = &now

	if d.Kind == store.DecisionKindException {
		action, _ := answer["action"].(string)
		switch action {
		case "RETRY":
			_ = o.Store.UpdateDecision(ctx, d)
			st.State = store.StageReady
			_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
			_, err := o.RunSourceDesign(ctx, tenantID, projectID, stageagent.TriggerRetry, actorID, 0)
			return err
		case "ESCALATE":
			_ = o.Store.UpdateDecision(ctx, d)
			exec, _ := o.Store.GetExecution(ctx, tenantID, d.ExecutionID)
			_, err := o.escalateSourceDesign(ctx, tenantID, projectID, st, exec, actorID)
			return err
		default:
			return store.ErrInvalid
		}
	}

	baseVer := 1
	if st.LatestInputArtifactID != "" {
		if latest, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
			baseVer = latest.Version
		}
	}
	art, err := o.EditSourceDesignInput(ctx, tenantID, projectID, st.StateVersion, baseVer, answer, comment, actorID, false)
	if err != nil {
		return err
	}
	d.AnswerArtifactID = art.ID
	if err := o.Store.UpdateDecision(ctx, d); err != nil {
		return err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_ANSWERED", map[string]any{"decision_id": d.ID})

	open, _ := o.Store.ListDecisions(ctx, tenantID, projectID, store.DecisionOpen)
	stageOpen := 0
	for _, od := range open {
		if od.StageID == st.ID {
			stageOpen++
		}
	}
	if stageOpen == 0 {
		_, err = o.RunSourceDesign(ctx, tenantID, projectID, stageagent.TriggerEdit, actorID, art.Version)
	}
	return err
}
