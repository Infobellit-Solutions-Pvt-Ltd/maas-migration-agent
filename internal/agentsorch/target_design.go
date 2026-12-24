package agentsorch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/failurerouter"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stagevalidate"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// TargetDesignRunner is the StageAgent for Target Design.
type TargetDesignRunner interface {
	Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error)
}

// EnsureTargetDesignInput writes initial target-design-input pinned to upstream outputs.
func (o *Orchestrator) EnsureTargetDesignInput(ctx context.Context, tenantID, projectID string, discArt, sdArt, pmArt store.Artifact, intents []stageagent.ProfileIntentChoice) (store.Artifact, error) {
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.Artifact{}, err
	}
	input := stageagent.NewTargetDesignInput(
		stageagent.ArtifactRef{ArtifactID: discArt.ID, Version: discArt.Version, SHA256: discArt.SHA256},
		stageagent.ArtifactRef{ArtifactID: sdArt.ID, Version: sdArt.Version, SHA256: sdArt.SHA256},
		stageagent.ArtifactRef{ArtifactID: pmArt.ID, Version: pmArt.Version, SHA256: pmArt.SHA256},
		project.AccountID, intents,
	)
	return o.writeTargetDesignInputArtifact(ctx, tenantID, projectID, input, store.OriginSystem, "")
}

func (o *Orchestrator) writeTargetDesignInputArtifact(ctx context.Context, tenantID, projectID string, input stageagent.TargetDesignInput, origin, parentID string) (store.Artifact, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return store.Artifact{}, err
	}
	sum := sha256.Sum256(payload)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindTargetDesignInput)
	if err != nil {
		return store.Artifact{}, err
	}
	a := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindTargetDesignInput, Version: ver, SchemaName: stageagent.SchemaTargetDesignInput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: origin, ParentArtifactID: parentID, ContentType: "application/json",
	}
	if err := o.Store.CreateArtifact(ctx, a); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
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

// RunTargetDesign starts or re-runs Target Design with the given trigger.
func (o *Orchestrator) RunTargetDesign(ctx context.Context, tenantID, projectID, trigger, actorID string, inputVersion int) (store.AgentExecution, error) {
	return o.runTargetDesign(ctx, tenantID, projectID, trigger, actorID, inputVersion, 0)
}

func (o *Orchestrator) runTargetDesign(ctx context.Context, tenantID, projectID, trigger, actorID string, inputVersion, autoRetries int) (store.AgentExecution, error) {
	if o.TargetDesign == nil {
		return store.AgentExecution{}, fmt.Errorf("target design agent not wired")
	}
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.AgentExecution{}, err
	}
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.AgentExecution{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
	if err != nil {
		return store.AgentExecution{}, err
	}
	switch st.State {
	case store.StageReady, store.StageCompleted, store.StageAwaitingApproval, store.StageValidationFailed, store.StageFailed, store.StageAwaitingInput, store.StageBlockedEscalation:
	default:
		return store.AgentExecution{}, ErrBadState
	}

	if st.LatestInputArtifactID == "" {
		if err := o.seedTargetDesignInput(ctx, tenantID, projectID); err != nil {
			return store.AgentExecution{}, err
		}
		st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
	}

	inputArt, err := o.resolveTargetDesignInput(ctx, tenantID, projectID, st, inputVersion)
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
		AgentID: stageagent.AgentTargetDesign, WorkflowType: "STAGE", AttemptNo: attempt,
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
	_ = o.acquireProfileMappingTask(ctx, tenantID, projectID, st.ID, fencing)
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_STARTED", map[string]any{"execution_id": execID, "attempt_no": attempt, "trigger": trigger, "stage": stageagent.StageTargetDesign})

	env := stageagent.ExecutionEnvelope{
		ExecutionID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		Stage: stageagent.StageTargetDesign, AgentID: stageagent.AgentTargetDesign,
		AttemptNo: attempt, Trigger: trigger, ExecutionMode: project.ExecutionMode,
		FencingToken: fencing, AccountRef: project.AccountRef,
		InputRef: stageagent.ArtifactRef{ArtifactID: inputArt.ID, Version: inputArt.Version, SHA256: inputArt.SHA256},
		Deadline: o.now().Add(3 * time.Minute),
	}

	result, runErr := o.TargetDesign.Run(ctx, env)
	return o.finishTargetDesign(ctx, tenantID, projectID, project, exec, result, runErr, actorID, autoRetries)
}

func (o *Orchestrator) seedTargetDesignInput(ctx context.Context, tenantID, projectID string) error {
	handoffs, _ := o.Store.ListHandoffs(ctx, tenantID, projectID)
	var discArt, sdArt, pmArt store.Artifact
	var intents []stageagent.ProfileIntentChoice
	for _, h := range handoffs {
		if h.Status != store.HandoffActive {
			continue
		}
		art, err := o.Store.GetArtifact(ctx, tenantID, h.ArtifactID)
		if err != nil {
			continue
		}
		switch {
		case h.FromStage == stageagent.StageDiscovery && h.ToStage == stageagent.StageTargetDesign:
			discArt = art
		case h.FromStage == stageagent.StageSourceDesign && (h.ToStage == stageagent.StageTargetDesign || h.ToStage == stageagent.StageProfileMapping):
			if sdArt.ID == "" || h.ToStage == stageagent.StageTargetDesign {
				sdArt = art
			}
		case h.FromStage == stageagent.StageProfileMapping && h.ToStage == stageagent.StageTargetDesign:
			pmArt = art
			var sel map[string]any
			if json.Unmarshal(h.Selections, &sel) == nil {
				if raw, ok := sel["profile_intents"]; ok {
					b, _ := json.Marshal(raw)
					_ = json.Unmarshal(b, &intents)
				}
			}
		}
	}
	if discArt.ID == "" || sdArt.ID == "" || pmArt.ID == "" {
		return store.ErrNotFound
	}
	_, err := o.EnsureTargetDesignInput(ctx, tenantID, projectID, discArt, sdArt, pmArt, intents)
	return err
}

func (o *Orchestrator) resolveTargetDesignInput(ctx context.Context, tenantID, projectID string, st store.Stage, version int) (store.Artifact, error) {
	if version > 0 {
		return o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindTargetDesignInput, version)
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

func (o *Orchestrator) finishTargetDesign(ctx context.Context, tenantID, projectID string, project store.Project, exec store.AgentExecution, result stageagent.ResultEnvelope, runErr error, actorID string, autoRetries int) (store.AgentExecution, error) {
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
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
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		return o.pauseTargetDesignMissingInfo(ctx, tenantID, projectID, st, exec, result.Blockers, actorID)
	}

	if result.Outcome == stageagent.OutcomeFailed || result.OutputArtifactRef == "" {
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		diag := failurerouter.Classify(exec.ID, stageagent.StageTargetDesign, exec.FailureCategory, "", exec.AttemptNo, exec.Trigger, autoRetries)
		diagArtID, _ := o.writeFailureDiagnosis(ctx, tenantID, projectID, diag)
		_ = o.audit(ctx, tenantID, projectID, actorID, "FAILURE_DIAGNOSED", map[string]any{
			"class": diag.FailureClass, "action": diag.RecommendedAction, "artifact_id": diagArtID,
		})
		switch diag.RecommendedAction {
		case failurerouter.ActionAutoRetry:
			_ = o.audit(ctx, tenantID, projectID, actorID, "AUTO_RETRY_SCHEDULED", map[string]any{"execution_id": exec.ID})
			st.State = store.StageReady
			_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
			return o.runTargetDesign(ctx, tenantID, projectID, stageagent.TriggerAutoRetry, actorID, 0, autoRetries+1)
		case failurerouter.ActionEscalate:
			return o.escalateTargetDesign(ctx, tenantID, projectID, st, exec, actorID, diagArtID)
		default:
			return o.pauseTargetDesignException(ctx, tenantID, projectID, st, exec, diag, actorID)
		}
	}

	exec.State = store.ExecCompleted
	_ = o.Store.UpdateExecution(ctx, exec)
	_ = o.audit(ctx, tenantID, projectID, actorID, "OUTPUT_SUBMITTED", map[string]any{"execution_id": exec.ID, "artifact_id": exec.OutputArtifactID})

	art, err := o.Store.GetArtifact(ctx, tenantID, exec.OutputArtifactID)
	if err != nil {
		return exec, err
	}
	var out stageagent.TargetDesignOutput
	_ = json.Unmarshal(art.PayloadJSON, &out)
	sgSHA := out.SGPolicyHash
	if out.SecurityGroupPolicyRef != nil && out.SecurityGroupPolicyRef.SHA256 != "" {
		sgSHA = out.SecurityGroupPolicyRef.SHA256
	}

	report, err := stagevalidate.ValidateTargetDesign(ctx, stagevalidate.TargetDesignInput{
		ExecutionMode: project.ExecutionMode,
		ArtifactID:    art.ID, ArtifactVersion: art.Version, ArtifactSHA256: art.SHA256,
		ExecutionID: exec.ID, Payload: art.PayloadJSON,
		DiscoverySHA256: out.DiscoveryHash, SourceDesignSHA256: out.SourceDesignHash,
		ProfileMappingSHA256: out.ProfileMappingHash, SGPolicySHA256: sgSHA,
		ExpectedPolicyVersion: expectedTargetDesignPolicy(out),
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

	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
	st.State = store.StageOutputSubmitted
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)

	switch report.Verdict {
	case stageagent.VerdictAccepted:
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		return o.acceptTargetDesign(ctx, tenantID, projectID, project, st, exec, art, actorID, report.Acceptance)
	case stageagent.VerdictNeedsInput:
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		return o.pauseTargetDesignMissingInfo(ctx, tenantID, projectID, st, exec, result.Blockers, actorID)
	case stageagent.VerdictUnsupported:
		return o.escalateTargetDesign(ctx, tenantID, projectID, st, exec, actorID, "")
	default:
		st.State = store.StageValidationFailed
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		diag := failurerouter.Classify(exec.ID, stageagent.StageTargetDesign, "validation_rejected", report.Verdict, exec.AttemptNo, exec.Trigger, autoRetries)
		diagArtID, _ := o.writeFailureDiagnosis(ctx, tenantID, projectID, diag)
		_ = o.audit(ctx, tenantID, projectID, actorID, "FAILURE_DIAGNOSED", map[string]any{
			"class": diag.FailureClass, "action": diag.RecommendedAction, "artifact_id": diagArtID,
		})
		if diag.RecommendedAction == failurerouter.ActionEscalate {
			return o.escalateTargetDesign(ctx, tenantID, projectID, st, exec, actorID, diagArtID)
		}
		return o.pauseTargetDesignException(ctx, tenantID, projectID, st, exec, diag, actorID)
	}
}

func (o *Orchestrator) acceptTargetDesign(ctx context.Context, tenantID, projectID string, project store.Project, st store.Stage, exec store.AgentExecution, art store.Artifact, actorID, acceptance string) (store.AgentExecution, error) {
	if project.ExecutionMode == stageagent.ModeGuided {
		st.State = store.StageAwaitingApproval
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		return exec, nil
	}
	return o.completeTargetDesign(ctx, tenantID, projectID, st, exec, art, "", "", "DEFAULT", actorID, true)
}

func (o *Orchestrator) completeTargetDesign(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, art store.Artifact, approvalID, selectedOption, selectionSource, actorID string, auto bool) (store.AgentExecution, error) {
	_ = o.Store.SupersedeHandoffsFrom(ctx, tenantID, projectID, stageagent.StageTargetDesign)
	_ = o.invalidateDownstream(ctx, tenantID, projectID, []string{"MIGRATION_EXECUTION"}, actorID)

	var out stageagent.TargetDesignOutput
	_ = json.Unmarshal(art.PayloadJSON, &out)
	if selectedOption == "" {
		selectedOption = out.RecommendedOption
	}
	selections := map[string]any{"source": selectionSource, "selected_option": selectedOption}

	h := store.Handoff{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		FromStage: stageagent.StageTargetDesign, ToStage: "MIGRATION_EXECUTION", SourceExecutionID: exec.ID,
		ArtifactID: art.ID, Version: art.Version, SHA256: art.SHA256,
		ContractSchema: stageagent.SchemaTargetDesignOutput, ValidationStatus: stageagent.VerdictAccepted,
		StageApprovalID: approvalID, Status: store.HandoffActive, Selections: store.MustJSON(selections),
	}
	if err := o.Store.CreateHandoff(ctx, h); err != nil {
		return exec, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "HANDOFF_CREATED", map[string]any{"to_stage": "MIGRATION_EXECUTION", "artifact_id": art.ID})

	st.State = store.StageCompleted
	st.AcceptedOutputArtifactID = art.ID
	st.AcceptedInputArtifactID = st.LatestInputArtifactID
	st.PauseReason = ""
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)

	if me, err := o.Store.GetStage(ctx, tenantID, projectID, "MIGRATION_EXECUTION"); err == nil && (me.State == store.StageNotStarted || me.State == store.StageReady) {
		me.State = store.StageReady
		_ = o.Store.UpdateStage(ctx, tenantID, me, me.StateVersion)
	}

	if auto {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_AUTO_ACCEPTED", map[string]any{"artifact_id": art.ID, "stage": stageagent.StageTargetDesign})
	} else {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_APPROVED", map[string]any{"artifact_id": art.ID, "approval_id": approvalID, "selections": selections})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_COMPLETED", map[string]any{"execution_id": exec.ID})
	return exec, nil
}

// ApproveTargetDesign grants Guided stage approval with optional selected_option.
func (o *Orchestrator) ApproveTargetDesign(ctx context.Context, tenantID, projectID, artifactID string, version int, sha256Sum, approverID, selectedOption string) (store.Approval, error) {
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
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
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
	var out stageagent.TargetDesignOutput
	if err := json.Unmarshal(art.PayloadJSON, &out); err != nil {
		return store.Approval{}, store.ErrInvalid
	}
	if selectedOption != "" {
		found := false
		for _, opt := range out.Options {
			if opt.ID == selectedOption {
				found = true
				break
			}
		}
		if !found {
			return store.Approval{}, store.ErrInvalid
		}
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
	source := "APPROVER"
	if selectedOption == "" {
		source = "DEFAULT"
	}
	if selectedOption != "" {
		if _, err := o.CreateRevision(ctx, tenantID, projectID, approverID, RevisionRequest{
			Stage: stageagent.StageTargetDesign, ChangeType: "alternative_selection",
			Reason:    "selected target design alternative " + selectedOption,
			EntityIDs: []string{selectedOption}, DependencyKeys: []string{"target:alternative"},
			ArtifactID: art.ID, ArtifactSHA256: art.SHA256,
		}); err != nil {
			return store.Approval{}, err
		}
	}
	_, err = o.completeTargetDesign(ctx, tenantID, projectID, st, exec, art, approval.ID, selectedOption, source, approverID, false)
	return approval, err
}

// EditTargetDesignInput applies requirements-only patches.
func (o *Orchestrator) EditTargetDesignInput(ctx context.Context, tenantID, projectID string, expectedVersion int, baseVersion int, patch map[string]any, reason, actorID string, thenRerun bool) (store.Artifact, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
	if err != nil {
		return store.Artifact{}, err
	}
	if st.StateVersion != expectedVersion {
		return store.Artifact{}, store.ErrStageVersionMismatch
	}
	if st.State == store.StageRunning || st.State == store.StageOutputSubmitted {
		return store.Artifact{}, ErrBadState
	}
	base, err := o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindTargetDesignInput, baseVersion)
	if err != nil {
		return store.Artifact{}, err
	}
	var input stageagent.TargetDesignInput
	if err := json.Unmarshal(base.PayloadJSON, &input); err != nil {
		return store.Artifact{}, err
	}
	if err := applyTargetDesignPatch(&input, patch); err != nil {
		return store.Artifact{}, err
	}
	art, err := o.writeTargetDesignInputArtifact(ctx, tenantID, projectID, input, store.OriginUserEdit, base.ID)
	if err != nil {
		return store.Artifact{}, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "INPUT_EDITED", map[string]any{"reason": reason, "version": art.Version, "stage": stageagent.StageTargetDesign})
	if reason == "" {
		reason = "target design requirements changed"
	}
	keys := []string{"network:target-design"}
	for _, s := range input.Requirements.Subnets {
		keys = append(keys, "network:subnet:"+s.Name)
	}
	if input.Requirements.HyperV != nil {
		keys = append(keys, "compute:hyperv-cluster", "storage:hyperv-cluster", "network:hyperv-cluster")
	}
	if _, err := o.CreateRevision(ctx, tenantID, projectID, actorID, RevisionRequest{
		Stage: stageagent.StageTargetDesign, ChangeType: "requirements", Reason: reason,
		DependencyKeys: keys, ArtifactID: art.ID, ArtifactSHA256: art.SHA256,
	}); err != nil {
		return store.Artifact{}, err
	}
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
	if st.State == store.StageAwaitingInput {
		st.State = store.StageReady
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	}
	if thenRerun {
		_, err = o.RunTargetDesign(ctx, tenantID, projectID, stageagent.TriggerReExecution, actorID, art.Version)
	}
	return art, err
}

func applyTargetDesignPatch(input *stageagent.TargetDesignInput, patch map[string]any) error {
	for _, forbidden := range []string{"source_design_ref", "profile_mapping_ref", "discovery_ref", "account_id", "schema_version", "profile_intents"} {
		if _, ok := patch[forbidden]; ok {
			return store.ErrInvalid
		}
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return store.ErrInvalid
	}
	var p struct {
		Requirements *stageagent.TargetDesignRequirements `json:"requirements"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return store.ErrInvalid
	}
	if p.Requirements != nil {
		input.Requirements = *p.Requirements
	}
	return nil
}

// ReplaceTargetDesignDiagram visually replaces one option's draw.io companion (no agent re-run).
func (o *Orchestrator) ReplaceTargetDesignDiagram(ctx context.Context, tenantID, projectID, optionID string, xml []byte, reason, actorID string) (drawioArt, outArt store.Artifact, err error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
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
	var out stageagent.TargetDesignOutput
	if err := json.Unmarshal(curOut.PayloadJSON, &out); err != nil {
		return store.Artifact{}, store.Artifact{}, store.ErrInvalid
	}
	if len(out.Options) == 0 {
		return store.Artifact{}, store.Artifact{}, store.ErrNotFound
	}
	optIdx := -1
	if optionID == "" {
		optionID = out.RecommendedOption
	}
	for i := range out.Options {
		if out.Options[i].ID == optionID || (optionID == "" && i == 0) {
			optIdx = i
			optionID = out.Options[i].ID
			break
		}
	}
	if optIdx < 0 {
		return store.Artifact{}, store.Artifact{}, store.ErrNotFound
	}

	parentID := ""
	if out.Options[optIdx].DrawioRef != nil {
		parentID = out.Options[optIdx].DrawioRef.ArtifactID
	}
	sum := sha256.Sum256(trimmed)
	drawioSHA := hex.EncodeToString(sum[:])
	drawioVer, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindTargetDesignDrawio)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	drawioArt = store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindTargetDesignDrawio, Version: drawioVer, SchemaName: stageagent.SchemaTargetDesignDrawio,
		SHA256: drawioSHA, PayloadBytes: append([]byte(nil), trimmed...), PayloadJSON: nil,
		Sensitivity: "restricted", Origin: store.OriginUserEdit, ParentArtifactID: parentID,
		ContentType: "application/xml", CreatedByExecutionID: exec.ID,
	}
	if err := o.Store.CreateArtifact(ctx, drawioArt); err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}

	ref := &stageagent.ArtifactRef{ArtifactID: drawioArt.ID, Version: drawioArt.Version, SHA256: drawioSHA}
	out.Options[optIdx].DrawioRef = ref
	payload, err := json.Marshal(out)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	outSum := sha256.Sum256(payload)
	outVer, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindTargetDesignOutput)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	outArt = store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindTargetDesignOutput, Version: outVer, SchemaName: stageagent.SchemaTargetDesignOutput,
		SHA256: hex.EncodeToString(outSum[:]), PayloadJSON: payload, Sensitivity: curOut.Sensitivity,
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

	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.Artifact{}, store.Artifact{}, err
	}
	sgSHA := out.SGPolicyHash
	if out.SecurityGroupPolicyRef != nil && out.SecurityGroupPolicyRef.SHA256 != "" {
		sgSHA = out.SecurityGroupPolicyRef.SHA256
	}
	report, err := stagevalidate.ValidateTargetDesign(ctx, stagevalidate.TargetDesignInput{
		ExecutionMode: project.ExecutionMode,
		ArtifactID:    outArt.ID, ArtifactVersion: outArt.Version, ArtifactSHA256: outArt.SHA256,
		ExecutionID: exec.ID, Payload: outArt.PayloadJSON,
		DiscoverySHA256: out.DiscoveryHash, SourceDesignSHA256: out.SourceDesignHash,
		ProfileMappingSHA256: out.ProfileMappingHash, SGPolicySHA256: sgSHA,
		ExpectedPolicyVersion: expectedTargetDesignPolicy(out),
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
	_ = o.audit(ctx, tenantID, projectID, actorID, "DIAGRAM_REPLACED", map[string]any{
		"reason": reason, "option_id": optionID,
		"diagram_artifact_id": drawioArt.ID, "diagram_version": drawioArt.Version,
		"output_artifact_id": outArt.ID, "output_version": outArt.Version, "execution_id": exec.ID,
		"stage_state": st.State, "validation_verdict": report.Verdict, "stage": stageagent.StageTargetDesign,
	})
	return drawioArt, outArt, nil
}

func (o *Orchestrator) pauseTargetDesignMissingInfo(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, blockers []stageagent.Blocker, actorID string) (store.AgentExecution, error) {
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
					"requirements": map[string]any{"type": "object"},
				},
			}),
			ResolvableBy: b.ResolvableBy, Status: store.DecisionOpen,
		}
		_ = o.Store.CreateDecision(ctx, d)
		_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_OPENED", map[string]any{"decision_id": d.ID, "code": b.Code})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "MISSING_INFO", "stage": stageagent.StageTargetDesign})
	return exec, nil
}

func (o *Orchestrator) pauseTargetDesignException(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, diag failurerouter.Diagnosis, actorID string) (store.AgentExecution, error) {
	st.State = store.StageAwaitingInput
	st.PauseReason = store.DecisionKindException
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	d := store.StageDecision{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID, ExecutionID: exec.ID,
		Kind: store.DecisionKindException, Code: firstCode(diag.Codes), Prompt: "Target Design exception; retry or escalate",
		AnswerSchema: store.MustJSON(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{"enum": []string{"RETRY", "ESCALATE"}},
			},
		}),
		ResolvableBy: stageagent.ResolvableOperator, Status: store.DecisionOpen,
	}
	_ = o.Store.CreateDecision(ctx, d)
	_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_OPENED", map[string]any{"decision_id": d.ID, "kind": "EXCEPTION", "class": diag.FailureClass})
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "EXCEPTION", "stage": stageagent.StageTargetDesign})
	return exec, nil
}

func (o *Orchestrator) escalateTargetDesign(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, actorID, diagnosisArtifactID string) (store.AgentExecution, error) {
	st.State = store.StageBlockedEscalation
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	_ = o.Store.UpdateProjectStatus(ctx, tenantID, projectID, store.ProjectBlockedEscalation)
	_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)

	refs := []string{}
	if exec.OutputArtifactID != "" {
		refs = append(refs, exec.OutputArtifactID)
	}
	if diagnosisArtifactID != "" {
		refs = append(refs, diagnosisArtifactID)
	}
	if val, err := o.Store.GetValidationByExecution(ctx, tenantID, exec.ID); err == nil {
		refs = append(refs, val.ID)
	}

	escID := uuid.NewString()
	handoffPayload := map[string]any{
		"schema_version": stageagent.SchemaEngineerHandoff,
		"project_id":     projectID,
		"stage":          stageagent.StageTargetDesign,
		"status":         store.StageBlockedEscalation,
		"reason":         "Target Design unsupported or escalated failure",
		"next_step":      "Provide verified requirements or confirm exclusion; submit a new input version",
		"artifact_refs":  refs,
		"escalation_id":  escID,
	}
	hb, _ := json.Marshal(handoffPayload)
	hsum := sha256.Sum256(hb)
	hver, _ := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindEngineerHandoff)
	handArt := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindEngineerHandoff, Version: hver, SchemaName: stageagent.SchemaEngineerHandoff,
		SHA256: hex.EncodeToString(hsum[:]), PayloadJSON: hb, Sensitivity: "normal",
		Origin: store.OriginSystem, ContentType: "application/json", CreatedByExecutionID: exec.ID,
	}
	_ = o.Store.CreateArtifact(ctx, handArt)
	refs = append(refs, handArt.ID)

	esc := store.EngineeringEscalation{
		ID: escID, TenantID: tenantID, ProjectID: projectID, SourceStage: stageagent.StageTargetDesign,
		Category: "UNSUPPORTED", Description: "Target Design unsupported", AssignedEngineeringRole: store.RoleEngineer,
		Status: "OPEN", AffectedResourceIDs: store.MustJSON([]string{}), EvidenceRefs: store.MustJSON(refs),
	}
	_ = o.Store.CreateEscalation(ctx, esc)
	_ = o.audit(ctx, tenantID, projectID, actorID, "ESCALATION_OPENED", map[string]any{
		"escalation_id": esc.ID, "handoff_artifact_id": handArt.ID,
	})
	return exec, nil
}

// AnswerTargetDesignDecision answers an open Target Design decision.
func (o *Orchestrator) AnswerTargetDesignDecision(ctx context.Context, tenantID, projectID string, st store.Stage, d store.StageDecision, expectedVersion int, answer map[string]any, actorID, comment string) error {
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
			_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_ANSWERED", map[string]any{"decision_id": d.ID, "action": "RETRY"})
			_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_RESUMED", map[string]any{"stage": stageagent.StageTargetDesign, "trigger": stageagent.TriggerRetry})
			_, err := o.RunTargetDesign(ctx, tenantID, projectID, stageagent.TriggerRetry, actorID, 0)
			return err
		case "ESCALATE":
			_ = o.Store.UpdateDecision(ctx, d)
			exec, _ := o.Store.GetExecution(ctx, tenantID, d.ExecutionID)
			_, err := o.escalateTargetDesign(ctx, tenantID, projectID, st, exec, actorID, "")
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
	art, err := o.EditTargetDesignInput(ctx, tenantID, projectID, st.StateVersion, baseVer, answer, comment, actorID, false)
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
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_RESUMED", map[string]any{"stage": stageagent.StageTargetDesign, "trigger": stageagent.TriggerEdit})
		_, err = o.RunTargetDesign(ctx, tenantID, projectID, stageagent.TriggerEdit, actorID, art.Version)
	}
	return err
}

func expectedTargetDesignPolicy(out stageagent.TargetDesignOutput) string {
	if out.TargetEnvironment == stageagent.TargetEnvironmentHyperV || out.MigrationPath == stageagent.MigrationPathVMwareToHyperV || out.PolicyVersion == "hyperv-target-design-v1" {
		return "hyperv-target-design-v1"
	}
	return "target-design-v4"
}
