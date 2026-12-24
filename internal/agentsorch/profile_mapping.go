package agentsorch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	catalog "migration-tool/profile-mapping"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/failurerouter"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping/hyperv"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stagevalidate"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// ProfileMappingRunner is the StageAgent for Profile Mapping.
type ProfileMappingRunner interface {
	Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error)
}

// EnsureProfileMappingInput writes initial profile-mapping-input pinned to Source Design output.
func (o *Orchestrator) EnsureProfileMappingInput(ctx context.Context, tenantID, projectID string, sdArt store.Artifact) (store.Artifact, error) {
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.Artifact{}, err
	}
	vms, _ := o.Store.ListProjectVMs(ctx, tenantID, projectID)
	ids := make([]string, 0, len(vms))
	for _, v := range vms {
		ids = append(ids, v.SourceVMID)
	}
	input := stageagent.NewProfileMappingInput(stageagent.ArtifactRef{
		ArtifactID: sdArt.ID, Version: sdArt.Version, SHA256: sdArt.SHA256,
	}, project.AccountID, ids)
	var sd stageagent.SourceDesignOutput
	if json.Unmarshal(sdArt.PayloadJSON, &sd) == nil && (sd.Platform == stageagent.PlatformVMware || sd.Topology.Platform == stageagent.PlatformVMware) {
		input.Platform = stageagent.PlatformVMware
		input.TargetEnvironment = stageagent.TargetEnvironmentHyperV
		if len(input.SelectedVMIDs) == 0 {
			input.SelectedVMIDs = append([]string(nil), sd.SelectedVMIDs...)
		}
		if disc, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery); err == nil && disc.AcceptedOutputArtifactID != "" {
			if dArt, err := o.Store.GetArtifact(ctx, tenantID, disc.AcceptedOutputArtifactID); err == nil {
				input.DiscoveryRef = &stageagent.ArtifactRef{ArtifactID: dArt.ID, Version: dArt.Version, SHA256: dArt.SHA256}
			}
		}
	}
	return o.writeProfileMappingInputArtifact(ctx, tenantID, projectID, input, store.OriginSystem, "")
}

func (o *Orchestrator) writeProfileMappingInputArtifact(ctx context.Context, tenantID, projectID string, input stageagent.ProfileMappingInput, origin, parentID string) (store.Artifact, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return store.Artifact{}, err
	}
	sum := sha256.Sum256(payload)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindProfileMappingInput)
	if err != nil {
		return store.Artifact{}, err
	}
	a := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindProfileMappingInput, Version: ver, SchemaName: stageagent.SchemaProfileMappingInput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: origin, ParentArtifactID: parentID, ContentType: "application/json",
	}
	if err := o.Store.CreateArtifact(ctx, a); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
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

// RunProfileMapping starts or re-runs Profile Mapping with the given trigger.
func (o *Orchestrator) RunProfileMapping(ctx context.Context, tenantID, projectID, trigger, actorID string, inputVersion int) (store.AgentExecution, error) {
	return o.runProfileMapping(ctx, tenantID, projectID, trigger, actorID, inputVersion, 0)
}

func (o *Orchestrator) runProfileMapping(ctx context.Context, tenantID, projectID, trigger, actorID string, inputVersion, autoRetries int) (store.AgentExecution, error) {
	if o.ProfileMapping == nil {
		return store.AgentExecution{}, fmt.Errorf("profile mapping agent not wired")
	}
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.AgentExecution{}, err
	}
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.AgentExecution{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
	if err != nil {
		return store.AgentExecution{}, err
	}
	switch st.State {
	case store.StageReady, store.StageCompleted, store.StageAwaitingApproval, store.StageValidationFailed, store.StageFailed, store.StageAwaitingInput, store.StageBlockedEscalation:
	default:
		return store.AgentExecution{}, ErrBadState
	}

	if st.LatestInputArtifactID == "" {
		// Seed from active Source Design handoff if missing.
		handoffs, _ := o.Store.ListHandoffs(ctx, tenantID, projectID)
		for _, h := range handoffs {
			if h.FromStage == stageagent.StageSourceDesign && h.ToStage == stageagent.StageProfileMapping && h.Status == store.HandoffActive {
				sdArt, err := o.Store.GetArtifact(ctx, tenantID, h.ArtifactID)
				if err != nil {
					return store.AgentExecution{}, err
				}
				if _, err := o.EnsureProfileMappingInput(ctx, tenantID, projectID, sdArt); err != nil {
					return store.AgentExecution{}, err
				}
				st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
				break
			}
		}
	}

	inputArt, err := o.resolveProfileMappingInput(ctx, tenantID, projectID, st, inputVersion)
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
		AgentID: stageagent.AgentProfileMapping, WorkflowType: "STAGE", AttemptNo: attempt,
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
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_STARTED", map[string]any{"execution_id": execID, "attempt_no": attempt, "trigger": trigger, "stage": stageagent.StageProfileMapping})

	env := stageagent.ExecutionEnvelope{
		ExecutionID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		Stage: stageagent.StageProfileMapping, AgentID: stageagent.AgentProfileMapping,
		AttemptNo: attempt, Trigger: trigger, ExecutionMode: project.ExecutionMode,
		FencingToken: fencing, AccountRef: project.AccountRef,
		InputRef: stageagent.ArtifactRef{ArtifactID: inputArt.ID, Version: inputArt.Version, SHA256: inputArt.SHA256},
		Deadline: o.now().Add(2 * time.Minute),
	}

	result, runErr := o.ProfileMapping.Run(ctx, env)
	return o.finishProfileMapping(ctx, tenantID, projectID, project, exec, result, runErr, actorID, autoRetries)
}

func (o *Orchestrator) resolveProfileMappingInput(ctx context.Context, tenantID, projectID string, st store.Stage, version int) (store.Artifact, error) {
	if version > 0 {
		return o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindProfileMappingInput, version)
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

func (o *Orchestrator) finishProfileMapping(ctx context.Context, tenantID, projectID string, project store.Project, exec store.AgentExecution, result stageagent.ResultEnvelope, runErr error, actorID string, autoRetries int) (store.AgentExecution, error) {
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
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

	if result.Outcome == stageagent.OutcomeNeedsInput && !(result.OutputArtifactRef != "" && o.profileMappingIsHyperV(ctx, tenantID, result.OutputArtifactRef)) {
		exec.State = store.ExecCompleted
		_ = o.Store.UpdateExecution(ctx, exec)
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		return o.pauseProfileMappingMissingInfo(ctx, tenantID, projectID, st, exec, result.Blockers, actorID)
	}

	if result.Outcome == stageagent.OutcomeFailed || result.OutputArtifactRef == "" {
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		diag := failurerouter.Classify(exec.ID, stageagent.StageProfileMapping, exec.FailureCategory, "", exec.AttemptNo, exec.Trigger, autoRetries)
		diagArtID, _ := o.writeFailureDiagnosis(ctx, tenantID, projectID, diag)
		_ = o.audit(ctx, tenantID, projectID, actorID, "FAILURE_DIAGNOSED", map[string]any{
			"class": diag.FailureClass, "action": diag.RecommendedAction, "artifact_id": diagArtID,
		})
		switch diag.RecommendedAction {
		case failurerouter.ActionAutoRetry:
			_ = o.audit(ctx, tenantID, projectID, actorID, "AUTO_RETRY_SCHEDULED", map[string]any{"execution_id": exec.ID})
			st.State = store.StageReady
			_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
			return o.runProfileMapping(ctx, tenantID, projectID, stageagent.TriggerAutoRetry, actorID, 0, autoRetries+1)
		case failurerouter.ActionEscalate:
			return o.escalateProfileMapping(ctx, tenantID, projectID, st, exec, actorID, diagArtID)
		default:
			return o.pauseProfileMappingException(ctx, tenantID, projectID, st, exec, diag, actorID)
		}
	}

	exec.State = store.ExecCompleted
	_ = o.Store.UpdateExecution(ctx, exec)
	_ = o.audit(ctx, tenantID, projectID, actorID, "OUTPUT_SUBMITTED", map[string]any{"execution_id": exec.ID, "artifact_id": exec.OutputArtifactID})

	art, err := o.Store.GetArtifact(ctx, tenantID, exec.OutputArtifactID)
	if err != nil {
		return exec, err
	}
	vms, _ := o.Store.ListProjectVMs(ctx, tenantID, projectID)
	ids := make([]string, 0, len(vms))
	for _, v := range vms {
		ids = append(ids, v.SourceVMID)
	}

	var input stageagent.ProfileMappingInput
	if st.LatestInputArtifactID != "" {
		if inArt, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
			_ = json.Unmarshal(inArt.PayloadJSON, &input)
		}
	}
	sdSHA := ""
	if input.SourceDesignRef.ArtifactID != "" {
		if dArt, err := o.Store.GetArtifact(ctx, tenantID, input.SourceDesignRef.ArtifactID); err == nil {
			sdSHA = dArt.SHA256
		}
	}
	catHash, _ := catalog.CatalogFingerprint()
	rulesHash, _ := profilemapping.ReadinessRulesHash()
	expectedPolicy := profilemapping.PolicyVersion
	if input.Platform == stageagent.PlatformVMware || o.profileMappingIsHyperV(ctx, tenantID, art.ID) {
		if cat, err := hyperv.Load(); err == nil {
			catHash, rulesHash = cat.CatalogHash, cat.RulesHash
		}
		expectedPolicy = hyperv.PolicyVersion
		if len(input.SelectedVMIDs) > 0 {
			ids = append([]string(nil), input.SelectedVMIDs...)
		}
	}

	report, err := stagevalidate.ValidateProfileMapping(ctx, stagevalidate.ProfileMappingInput{
		SourceVMIDs: ids, ExecutionMode: project.ExecutionMode,
		ArtifactID: art.ID, ArtifactVersion: art.Version, ArtifactSHA256: art.SHA256,
		ExecutionID: exec.ID, Payload: art.PayloadJSON,
		SourceDesignSHA256: sdSHA, ExpectedCatalogHash: catHash, ExpectedRulesHash: rulesHash,
		ExpectedPolicy: expectedPolicy, Choices: input.Choices,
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

	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
	st.State = store.StageOutputSubmitted
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)

	switch report.Verdict {
	case stageagent.VerdictAccepted:
		return o.acceptProfileMapping(ctx, tenantID, projectID, project, st, exec, art, actorID, report.Acceptance)
	case stageagent.VerdictNeedsInput:
		return o.pauseProfileMappingMissingInfo(ctx, tenantID, projectID, st, exec, result.Blockers, actorID)
	case stageagent.VerdictUnsupported:
		return o.escalateProfileMapping(ctx, tenantID, projectID, st, exec, actorID, "")
	default:
		st.State = store.StageValidationFailed
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
		diag := failurerouter.Classify(exec.ID, stageagent.StageProfileMapping, "validation_rejected", report.Verdict, exec.AttemptNo, exec.Trigger, autoRetries)
		diagArtID, _ := o.writeFailureDiagnosis(ctx, tenantID, projectID, diag)
		_ = o.audit(ctx, tenantID, projectID, actorID, "FAILURE_DIAGNOSED", map[string]any{
			"class": diag.FailureClass, "action": diag.RecommendedAction, "artifact_id": diagArtID,
		})
		if diag.RecommendedAction == failurerouter.ActionEscalate {
			return o.escalateProfileMapping(ctx, tenantID, projectID, st, exec, actorID, diagArtID)
		}
		return o.pauseProfileMappingException(ctx, tenantID, projectID, st, exec, diag, actorID)
	}
}

func (o *Orchestrator) acceptProfileMapping(ctx context.Context, tenantID, projectID string, project store.Project, st store.Stage, exec store.AgentExecution, art store.Artifact, actorID, acceptance string) (store.AgentExecution, error) {
	var out stageagent.ProfileMappingOutput
	_ = json.Unmarshal(art.PayloadJSON, &out)
	if isHyperVOutput(out) && len(hypervBlockerGaps(out)) > 0 {
		st.State = store.StageAwaitingApproval
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		return exec, nil
	}
	if project.ExecutionMode == stageagent.ModeGuided {
		st.State = store.StageAwaitingApproval
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		return exec, nil
	}
	return o.completeProfileMapping(ctx, tenantID, projectID, st, exec, art, "", nil, "DEFAULT", actorID, true)
}

func (o *Orchestrator) completeProfileMapping(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, art store.Artifact, approvalID string, intents []stageagent.ProfileIntentChoice, selectionSource, actorID string, auto bool, acknowledged ...string) (store.AgentExecution, error) {
	_ = o.Store.SupersedeHandoffsFrom(ctx, tenantID, projectID, stageagent.StageProfileMapping)
	_ = o.invalidateDownstream(ctx, tenantID, projectID, []string{"TARGET_DESIGN"}, actorID)

	selections := map[string]any{"source": selectionSource}
	var hyperOut stageagent.ProfileMappingOutput
	if json.Unmarshal(art.PayloadJSON, &hyperOut) == nil && isHyperVOutput(hyperOut) {
		acked := append([]string{}, acknowledged...)
		selections["acknowledged_gaps"] = acked
		selections["target_environment"] = stageagent.TargetEnvironmentHyperV
		selections["migration_path"] = stageagent.MigrationPathVMwareToHyperV
	}
	if len(intents) > 0 {
		selections["profile_intents"] = intents
	} else {
		// Fall back to input choices or defaults from output.
		var out stageagent.ProfileMappingOutput
		_ = json.Unmarshal(art.PayloadJSON, &out)
		var input stageagent.ProfileMappingInput
		if st.LatestInputArtifactID != "" {
			if inArt, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
				_ = json.Unmarshal(inArt.PayloadJSON, &input)
			}
		}
		choiceByID := map[string]string{}
		for _, c := range input.Choices {
			choiceByID[c.ResourceID] = c.Intent
		}
		resolved := make([]stageagent.ProfileIntentChoice, 0, len(out.Mappings))
		for _, m := range out.Mappings {
			intent := choiceByID[m.Resource.ID]
			if intent == "" {
				intent = m.Selection.DefaultIntent
			}
			if intent == "" {
				if isHyperVOutput(out) {
					intent = stageagent.IntentPreserveFirmware
				} else {
					intent = profilemapping.IntentBalanced
				}
			}
			resolved = append(resolved, stageagent.ProfileIntentChoice{ResourceID: m.Resource.ID, Intent: intent})
		}
		selections["profile_intents"] = resolved
		if selectionSource == "DEFAULT" && len(input.Choices) > 0 {
			selections["source"] = "INPUT"
		}
	}

	h := store.Handoff{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		FromStage: stageagent.StageProfileMapping, ToStage: "TARGET_DESIGN", SourceExecutionID: exec.ID,
		ArtifactID: art.ID, Version: art.Version, SHA256: art.SHA256,
		ContractSchema: stageagent.SchemaProfileMappingOutput, ValidationStatus: stageagent.VerdictAccepted,
		StageApprovalID: approvalID, Status: store.HandoffActive, Selections: store.MustJSON(selections),
	}
	if err := o.Store.CreateHandoff(ctx, h); err != nil {
		return exec, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "HANDOFF_CREATED", map[string]any{"to_stage": "TARGET_DESIGN", "artifact_id": art.ID})

	st.State = store.StageCompleted
	st.AcceptedOutputArtifactID = art.ID
	st.AcceptedInputArtifactID = st.LatestInputArtifactID
	st.PauseReason = ""
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)

	if td, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign); err == nil && (td.State == store.StageNotStarted || td.State == store.StageReady) {
		td.State = store.StageReady
		_ = o.Store.UpdateStage(ctx, tenantID, td, td.StateVersion)
		// Seed Target Design input from active handoffs (Discovery + Source Design + this Profile Mapping).
		_ = o.seedTargetDesignInput(ctx, tenantID, projectID)
	}

	if auto {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_AUTO_ACCEPTED", map[string]any{"artifact_id": art.ID, "stage": stageagent.StageProfileMapping})
	} else {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_APPROVED", map[string]any{"artifact_id": art.ID, "approval_id": approvalID, "selections": selections})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_COMPLETED", map[string]any{"execution_id": exec.ID})
	return exec, nil
}

// ApproveProfileMapping grants Guided stage approval with optional profile_intents.
func (o *Orchestrator) ApproveProfileMapping(ctx context.Context, tenantID, projectID, artifactID string, version int, sha256Sum, approverID string, intents []stageagent.ProfileIntentChoice) (store.Approval, error) {
	return o.ApproveProfileMappingWithGaps(ctx, tenantID, projectID, artifactID, version, sha256Sum, approverID, intents, nil)
}

// ApproveProfileMappingWithGaps grants stage approval and records acknowledged Hyper-V blocker gaps.
func (o *Orchestrator) ApproveProfileMappingWithGaps(ctx context.Context, tenantID, projectID, artifactID string, version int, sha256Sum, approverID string, intents []stageagent.ProfileIntentChoice, acknowledged []string) (store.Approval, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Approval{}, err
	}
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.Approval{}, err
	}
	if project.ExecutionMode == stageagent.ModeAutonomous && !o.profileMappingIsHyperV(ctx, tenantID, artifactID) {
		return store.Approval{}, ErrNotApplicable
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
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
	var out stageagent.ProfileMappingOutput
	if err := json.Unmarshal(art.PayloadJSON, &out); err != nil && len(intents) > 0 {
		return store.Approval{}, store.ErrInvalid
	}
	if len(intents) > 0 {
		byID := map[string]stageagent.ProfileMappingRow{}
		for _, m := range out.Mappings {
			byID[m.Resource.ID] = m
		}
		for _, it := range intents {
			m, ok := byID[it.ResourceID]
			if !ok {
				return store.Approval{}, store.ErrInvalid
			}
			found := false
			for _, o := range m.Options {
				if o.Intent == it.Intent {
					found = true
					break
				}
			}
			if !found {
				return store.Approval{}, store.ErrInvalid
			}
		}
	}
	var scope json.RawMessage
	if isHyperVOutput(out) {
		acked, missing := acknowledgeHyperVGaps(out, acknowledged)
		if len(missing) > 0 {
			return store.Approval{}, fmt.Errorf("%w: unacknowledged blocker gaps: %s", ErrUnacknowledgedGaps, joinGapIDs(missing))
		}
		scope = store.MustJSON(map[string]any{"acknowledged_gaps": acked})
		acknowledged = acked
	} else if len(acknowledged) > 0 {
		return store.Approval{}, store.ErrInvalid
	}
	approval := store.Approval{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		ApprovalType: "STAGE", PayloadVersion: version, PayloadSHA256: sha256Sum,
		ApproverUserID: approverID, Status: "GRANTED", ResourceScope: scope,
	}
	if err := o.Store.CreateApproval(ctx, approval); err != nil {
		return store.Approval{}, err
	}
	exec, err := o.Store.GetExecution(ctx, tenantID, st.CurrentExecutionID)
	if err != nil {
		return store.Approval{}, err
	}
	source := "APPROVER"
	if len(intents) == 0 {
		source = "DEFAULT"
	}
	_, err = o.completeProfileMapping(ctx, tenantID, projectID, st, exec, art, approval.ID, intents, source, approverID, false, acknowledged...)
	return approval, err
}

// EditProfileMappingInput applies facts/choices-only patches.
func (o *Orchestrator) EditProfileMappingInput(ctx context.Context, tenantID, projectID string, expectedVersion int, baseVersion int, patch map[string]any, reason, actorID string, thenRerun bool) (store.Artifact, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
	if err != nil {
		return store.Artifact{}, err
	}
	if st.StateVersion != expectedVersion {
		return store.Artifact{}, store.ErrStageVersionMismatch
	}
	if st.State == store.StageRunning || st.State == store.StageOutputSubmitted {
		return store.Artifact{}, ErrBadState
	}
	base, err := o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindProfileMappingInput, baseVersion)
	if err != nil {
		return store.Artifact{}, err
	}
	var input stageagent.ProfileMappingInput
	if err := json.Unmarshal(base.PayloadJSON, &input); err != nil {
		return store.Artifact{}, err
	}
	if err := applyProfileMappingPatch(&input, patch); err != nil {
		return store.Artifact{}, err
	}
	origin := store.OriginUserEdit
	if reason == "ENGINEER_RESOLUTION" {
		origin = store.OriginEngineerResolution
	}
	art, err := o.writeProfileMappingInputArtifact(ctx, tenantID, projectID, input, origin, base.ID)
	if err != nil {
		return store.Artifact{}, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "INPUT_EDITED", map[string]any{"reason": reason, "version": art.Version, "stage": stageagent.StageProfileMapping, "origin": origin})
	if reason == "" {
		reason = "profile mapping facts or choices changed"
	}
	if _, err := o.CreateRevision(ctx, tenantID, projectID, actorID, RevisionRequest{
		Stage: stageagent.StageProfileMapping, ChangeType: "facts", Reason: reason,
		DependencyKeys: profileMappingDependencyKeys(input), ArtifactID: art.ID, ArtifactSHA256: art.SHA256,
	}); err != nil {
		return store.Artifact{}, err
	}
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
	if st.State == store.StageAwaitingInput || st.State == store.StageBlockedEscalation {
		st.State = store.StageReady
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	}
	if thenRerun {
		trigger := stageagent.TriggerReExecution
		if origin == store.OriginEngineerResolution {
			trigger = stageagent.TriggerEdit
		}
		_, err = o.RunProfileMapping(ctx, tenantID, projectID, trigger, actorID, art.Version)
	}
	return art, err
}

func profileMappingDependencyKeys(input stageagent.ProfileMappingInput) []string {
	keys := []string{}
	seen := map[string]bool{}
	add := func(prefix, id string) {
		if id == "" {
			return
		}
		key := prefix + ":" + id
		if seen[key] {
			return
		}
		seen[key] = true
		keys = append(keys, key)
	}
	for _, f := range input.Facts {
		if f.GuestOS != "" || f.BootMode != "" || f.Architecture != "" {
			add("compute", f.ResourceID)
		}
		if f.BootDiskID != "" {
			add("storage", f.ResourceID)
		}
		if f.Processor != "" || f.ProcessorCount > 0 || f.ClassicProfile != "" {
			add("compute", f.ResourceID)
		}
		add("network", f.ResourceID)
		add("compute", f.ResourceID)
	}
	for _, c := range input.Choices {
		add("compute", c.ResourceID)
		add("network", c.ResourceID)
	}
	if len(keys) == 0 {
		keys = append(keys, "compute:profile-mapping")
	}
	return keys
}

func applyProfileMappingPatch(input *stageagent.ProfileMappingInput, patch map[string]any) error {
	// Design §12.3: only facts/choices. Target profile overrides are forbidden.
	for _, forbidden := range []string{
		"source_design_ref", "selected_vm_ids", "account_id", "schema_version",
		"profile", "target_profile", "recommendation", "mappings", "options",
	} {
		if _, ok := patch[forbidden]; ok {
			return store.ErrInvalid
		}
	}
	for k := range patch {
		if k != "facts" && k != "choices" {
			return store.ErrInvalid
		}
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return store.ErrInvalid
	}
	var p struct {
		Facts   *[]stageagent.ProfileMappingFact  `json:"facts"`
		Choices *[]stageagent.ProfileIntentChoice `json:"choices"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return store.ErrInvalid
	}
	if p.Facts != nil {
		for _, f := range *p.Facts {
			if err := validateProfileMappingFact(f); err != nil {
				return err
			}
		}
		input.Facts = *p.Facts
	}
	if p.Choices != nil {
		for _, c := range *p.Choices {
			if input.Platform == stageagent.PlatformVMware {
				if c.Intent != stageagent.IntentPreserveFirmware && c.Intent != stageagent.IntentConvertToGen2 {
					return store.ErrInvalid
				}
			} else if c.Intent != profilemapping.IntentBalanced && c.Intent != profilemapping.IntentCompute {
				return store.ErrInvalid
			}
			if c.ResourceID == "" {
				return store.ErrInvalid
			}
		}
		input.Choices = *p.Choices
	}
	return nil
}

func validateProfileMappingFact(f stageagent.ProfileMappingFact) error {
	if f.ResourceKind == "" || f.ResourceID == "" {
		return store.ErrInvalid
	}
	// Reject sneaky target overrides on fact objects.
	raw, _ := json.Marshal(f)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	for _, bad := range []string{"profile", "target_profile", "flex_profile", "recommendation"} {
		if _, ok := m[bad]; ok {
			return store.ErrInvalid
		}
	}
	return nil
}

func (o *Orchestrator) pauseProfileMappingMissingInfo(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, blockers []stageagent.Blocker, actorID string) (store.AgentExecution, error) {
	_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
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
					"facts":   map[string]any{"type": "array"},
					"choices": map[string]any{"type": "array"},
				},
			}),
			ResolvableBy: b.ResolvableBy, Status: store.DecisionOpen,
		}
		_ = o.Store.CreateDecision(ctx, d)
		_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_OPENED", map[string]any{"decision_id": d.ID, "code": b.Code})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "MISSING_INFO", "stage": stageagent.StageProfileMapping})
	return exec, nil
}

func (o *Orchestrator) pauseProfileMappingException(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, diag failurerouter.Diagnosis, actorID string) (store.AgentExecution, error) {
	_ = o.completeProfileMappingTask(ctx, tenantID, projectID, st.ID)
	st.State = store.StageAwaitingInput
	st.PauseReason = store.DecisionKindException
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	d := store.StageDecision{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID, ExecutionID: exec.ID,
		Kind: store.DecisionKindException, Code: firstCode(diag.Codes), Prompt: "Profile Mapping exception; retry or escalate",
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
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "EXCEPTION", "stage": stageagent.StageProfileMapping})
	return exec, nil
}

func (o *Orchestrator) escalateProfileMapping(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, actorID, diagnosisArtifactID string) (store.AgentExecution, error) {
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
		"stage":          stageagent.StageProfileMapping,
		"status":         store.StageBlockedEscalation,
		"reason":         "Profile Mapping unsupported or escalated failure",
		"next_step":      "Provide verified source facts or confirm exclusion; submit a new input version",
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
		ID: escID, TenantID: tenantID, ProjectID: projectID, SourceStage: stageagent.StageProfileMapping,
		Category: "UNSUPPORTED", Description: "Profile Mapping unsupported", AssignedEngineeringRole: store.RoleEngineer,
		Status: "OPEN", AffectedResourceIDs: store.MustJSON([]string{}), EvidenceRefs: store.MustJSON(refs),
	}
	_ = o.Store.CreateEscalation(ctx, esc)
	_ = o.audit(ctx, tenantID, projectID, actorID, "ESCALATION_OPENED", map[string]any{
		"escalation_id": esc.ID, "handoff_artifact_id": handArt.ID,
	})
	return exec, nil
}

// AnswerProfileMappingDecision answers an open Profile Mapping decision.
func (o *Orchestrator) AnswerProfileMappingDecision(ctx context.Context, tenantID, projectID string, st store.Stage, d store.StageDecision, expectedVersion int, answer map[string]any, actorID, comment string) error {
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
			_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_RESUMED", map[string]any{"stage": stageagent.StageProfileMapping, "trigger": stageagent.TriggerRetry})
			_, err := o.RunProfileMapping(ctx, tenantID, projectID, stageagent.TriggerRetry, actorID, 0)
			return err
		case "ESCALATE":
			_ = o.Store.UpdateDecision(ctx, d)
			exec, _ := o.Store.GetExecution(ctx, tenantID, d.ExecutionID)
			_, err := o.escalateProfileMapping(ctx, tenantID, projectID, st, exec, actorID, "")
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
	art, err := o.EditProfileMappingInput(ctx, tenantID, projectID, st.StateVersion, baseVer, answer, comment, actorID, false)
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
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_RESUMED", map[string]any{"stage": stageagent.StageProfileMapping, "trigger": stageagent.TriggerEdit})
		_, err = o.RunProfileMapping(ctx, tenantID, projectID, stageagent.TriggerEdit, actorID, art.Version)
	}
	return err
}

func (o *Orchestrator) writeFailureDiagnosis(ctx context.Context, tenantID, projectID string, diag failurerouter.Diagnosis) (string, error) {
	payload, err := json.Marshal(diag)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindFailureDiagnosis)
	if err != nil {
		return "", err
	}
	a := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindFailureDiagnosis, Version: ver, SchemaName: stageagent.SchemaFailureDiagnosis,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: store.OriginSystem, ContentType: "application/json", CreatedByExecutionID: diag.ExecutionID,
	}
	if err := o.Store.CreateArtifact(ctx, a); err != nil {
		return "", err
	}
	return a.ID, nil
}
