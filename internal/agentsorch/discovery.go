// package agentsorch coordinates stage executions, validation, and handoffs.
package agentsorch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/failurerouter"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stagevalidate"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// Errors.
var (
	ErrNotApplicable = errors.New("not_applicable_in_autonomous_mode")
	ErrBadState      = errors.New("invalid_stage_state")
)

// DiscoveryRunner is the StageAgent for Discovery.
type DiscoveryRunner interface {
	Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error)
}

// Orchestrator runs stage transitions.
type Orchestrator struct {
	Store          store.Store
	Agent          DiscoveryRunner
	SourceDesign   SourceDesignRunner
	ProfileMapping ProfileMappingRunner
	TargetDesign   TargetDesignRunner
	Now            func() time.Time
}

func (o *Orchestrator) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now().UTC()
}

// BootstrapProject creates a tenant project with DISCOVERY ready and initial input.
// collectionPreference is optional LIVE|IMPORT for the first discovery-input; empty keeps LIVE.
// LIVE does not require an API key at create time — Resolve fails at run if IBM_API_KEY is missing (import still works).
func (o *Orchestrator) BootstrapProject(ctx context.Context, tenantID, projectID, name, mode, accountRef string, accountID int64, sourceVMIDs []string, createdBy, collectionPreference string) error {
	return o.BootstrapProjectWithPlatform(ctx, tenantID, projectID, name, mode, accountRef, accountID, sourceVMIDs, createdBy, collectionPreference, "")
}

// BootstrapProjectWithPlatform creates a project for a source platform.
// Classic projects require exactly two source VMs. VMware projects accept any
// number of source VMs; none means every discovered VM.
func (o *Orchestrator) BootstrapProjectWithPlatform(ctx context.Context, tenantID, projectID, name, mode, accountRef string, accountID int64, sourceVMIDs []string, createdBy, collectionPreference, platform string) error {
	platform = strings.ToLower(strings.TrimSpace(platform))
	switch platform {
	case "", stageagent.PlatformClassic:
		if len(sourceVMIDs) != 2 {
			return store.ErrInvalid
		}
		platform = ""
	case stageagent.PlatformVMware:
	default:
		return store.ErrInvalid
	}
	if sourceVMIDs == nil {
		sourceVMIDs = []string{}
	}
	if mode != stageagent.ModeGuided && mode != stageagent.ModeAutonomous {
		return store.ErrInvalid
	}
	vms := make([]store.ProjectVM, 0, len(sourceVMIDs))
	for _, id := range sourceVMIDs {
		vms = append(vms, store.ProjectVM{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			SourceVMID: id, LifecycleState: "SELECTED",
		})
	}
	stages := []store.Stage{{
		ID: uuid.NewString(), StageType: stageagent.StageDiscovery, State: store.StageReady, StateVersion: 1,
	}}
	for _, st := range []string{"SOURCE_DESIGN", "PROFILE_MAPPING", "TARGET_DESIGN", "MIGRATION_EXECUTION"} {
		stages = append(stages, store.Stage{
			ID: uuid.NewString(), StageType: st, State: store.StageNotStarted, StateVersion: 1,
		})
	}
	p := store.Project{
		ID: projectID, TenantID: tenantID, Name: name, Status: store.ProjectCreated,
		ExecutionMode: mode, AccountRef: accountRef, AccountID: accountID, CreatedBy: createdBy,
		SourceScope: store.MarshalScope(store.SourceScope{SourceVMIDs: sourceVMIDs, AccountRef: accountRef, AccountID: accountID}),
	}
	if err := o.Store.CreateProject(ctx, p, vms, stages); err != nil {
		return err
	}
	input := stageagent.NewDiscoveryInput(projectID, accountRef, sourceVMIDs, mode)
	input.Platform = platform
	if collectionPreference == stageagent.CollectionIMPORT {
		input.CollectionMode = stageagent.CollectionIMPORT
	}
	_, err := o.writeInputArtifact(ctx, tenantID, projectID, input, store.OriginSystem, "")
	return err
}

func (o *Orchestrator) writeInputArtifact(ctx context.Context, tenantID, projectID string, input stageagent.DiscoveryInput, origin, parentID string) (store.Artifact, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return store.Artifact{}, err
	}
	sum := sha256.Sum256(payload)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindDiscoveryInput)
	if err != nil {
		return store.Artifact{}, err
	}
	a := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindDiscoveryInput, Version: ver, SchemaName: stageagent.SchemaDiscoveryInput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: origin, ParentArtifactID: parentID,
	}
	if err := o.Store.CreateArtifact(ctx, a); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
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

// RunDiscovery starts or re-runs Discovery with the given trigger.
func (o *Orchestrator) RunDiscovery(ctx context.Context, tenantID, projectID, trigger, actorID string, inputVersion int) (store.AgentExecution, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.AgentExecution{}, err
	}
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return store.AgentExecution{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	if err != nil {
		return store.AgentExecution{}, err
	}
	switch st.State {
	case store.StageReady, store.StageCompleted, store.StageAwaitingApproval, store.StageValidationFailed, store.StageFailed, store.StageAwaitingInput:
	default:
		if st.State == store.StageRunning {
			return store.AgentExecution{}, ErrBadState
		}
	}

	inputArt, err := o.resolveInput(ctx, tenantID, projectID, st, inputVersion)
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
		AgentID: stageagent.AgentDiscovery, WorkflowType: "STAGE", AttemptNo: attempt,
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
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_STARTED", map[string]any{"execution_id": execID, "attempt_no": attempt, "trigger": trigger})

	env := stageagent.ExecutionEnvelope{
		ExecutionID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		Stage: stageagent.StageDiscovery, AgentID: stageagent.AgentDiscovery,
		AttemptNo: attempt, Trigger: trigger, ExecutionMode: project.ExecutionMode,
		FencingToken: fencing, AccountRef: project.AccountRef,
		InputRef: stageagent.ArtifactRef{ArtifactID: inputArt.ID, Version: inputArt.Version, SHA256: inputArt.SHA256},
		Deadline: o.now().Add(10 * time.Minute),
		Extras:   map[string]string{"account_id": fmt.Sprintf("%d", project.AccountID)},
	}

	result, runErr := o.Agent.Run(ctx, env)
	return o.finishDiscovery(ctx, tenantID, projectID, project, exec, result, runErr, actorID, 0)
}

func (o *Orchestrator) resolveInput(ctx context.Context, tenantID, projectID string, st store.Stage, version int) (store.Artifact, error) {
	if version > 0 {
		return o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindDiscoveryInput, version)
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

func (o *Orchestrator) finishDiscovery(ctx context.Context, tenantID, projectID string, project store.Project, exec store.AgentExecution, result stageagent.ResultEnvelope, runErr error, actorID string, autoRetries int) (store.AgentExecution, error) {
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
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

	if result.Outcome == stageagent.OutcomeFailed || result.OutputArtifactRef == "" {
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		diag := failurerouter.Classify(exec.ID, stageagent.StageDiscovery, exec.FailureCategory, "", exec.AttemptNo, exec.Trigger, autoRetries)
		if diag.RecommendedAction == failurerouter.ActionAutoRetry {
			_ = o.audit(ctx, tenantID, projectID, actorID, "AUTO_RETRY_SCHEDULED", map[string]any{"execution_id": exec.ID})
			st.State = store.StageReady
			_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
			return o.RunDiscovery(ctx, tenantID, projectID, stageagent.TriggerAutoRetry, actorID, 0)
		}
		return o.pauseException(ctx, tenantID, projectID, st, exec, diag, actorID)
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
	report, err := stagevalidate.ValidateDiscovery(ctx, stagevalidate.DiscoveryInput{
		SourceVMIDs: ids, AccountID: project.AccountID, ExecutionMode: project.ExecutionMode,
		ArtifactID: art.ID, ArtifactVersion: art.Version, ArtifactSHA256: art.SHA256,
		ExecutionID: exec.ID, Payload: art.PayloadJSON,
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

	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	st.State = store.StageOutputSubmitted
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)

	switch report.Verdict {
	case stageagent.VerdictAccepted:
		return o.acceptDiscovery(ctx, tenantID, projectID, project, st, exec, art, actorID, report.Acceptance)
	case stageagent.VerdictNeedsInput:
		return o.pauseMissingInfo(ctx, tenantID, projectID, st, exec, result.Blockers, actorID)
	case stageagent.VerdictUnsupported:
		return o.escalate(ctx, tenantID, projectID, st, exec, actorID)
	default:
		st.State = store.StageValidationFailed
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		exec.State = store.ExecFailed
		_ = o.Store.UpdateExecution(ctx, exec)
		diag := failurerouter.Classify(exec.ID, stageagent.StageDiscovery, "validation_rejected", report.Verdict, exec.AttemptNo, exec.Trigger, autoRetries)
		return o.pauseException(ctx, tenantID, projectID, st, exec, diag, actorID)
	}
}

func (o *Orchestrator) acceptDiscovery(ctx context.Context, tenantID, projectID string, project store.Project, st store.Stage, exec store.AgentExecution, art store.Artifact, actorID, acceptance string) (store.AgentExecution, error) {
	if project.ExecutionMode == stageagent.ModeGuided {
		st.State = store.StageAwaitingApproval
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		return exec, nil
	}
	return o.completeDiscovery(ctx, tenantID, projectID, st, exec, art, "", actorID, true)
}

func (o *Orchestrator) completeDiscovery(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, art store.Artifact, approvalID, actorID string, auto bool) (store.AgentExecution, error) {
	_ = o.Store.SupersedeHandoffsFrom(ctx, tenantID, projectID, stageagent.StageDiscovery)
	for _, to := range []string{"SOURCE_DESIGN", "TARGET_DESIGN"} {
		h := store.Handoff{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
			FromStage: stageagent.StageDiscovery, ToStage: to, SourceExecutionID: exec.ID,
			ArtifactID: art.ID, Version: art.Version, SHA256: art.SHA256,
			ContractSchema: stageagent.SchemaDiscoveryOutput, ValidationStatus: stageagent.VerdictAccepted,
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
	// Prepare Source Design input and mark READY.
	if _, err := o.EnsureSourceDesignInput(ctx, tenantID, projectID, art); err == nil {
		if sd, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign); err == nil {
			if sd.State == store.StageNotStarted || sd.State == store.StageReady {
				sd.State = store.StageReady
				_ = o.Store.UpdateStage(ctx, tenantID, sd, sd.StateVersion)
			}
		}
	}
	if auto {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_AUTO_ACCEPTED", map[string]any{"artifact_id": art.ID})
	} else {
		_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_APPROVED", map[string]any{"artifact_id": art.ID, "approval_id": approvalID})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_COMPLETED", map[string]any{"execution_id": exec.ID})
	// Autonomous: start Source Design immediately (§13.3).
	project, _ := o.Store.GetProject(ctx, tenantID, projectID)
	if project.ExecutionMode == stageagent.ModeAutonomous && o.SourceDesign != nil {
		if _, err := o.RunSourceDesign(ctx, tenantID, projectID, stageagent.TriggerInitial, actorID, 0); err != nil {
			_ = o.audit(ctx, tenantID, projectID, actorID, "EXECUTION_FAILED", map[string]any{"stage": stageagent.StageSourceDesign, "error": err.Error()})
		}
	}
	return exec, nil
}

// ApproveDiscovery grants Guided stage approval for the exact artifact version/sha.
func (o *Orchestrator) ApproveDiscovery(ctx context.Context, tenantID, projectID, artifactID string, version int, sha256Sum, approverID string) (store.Approval, error) {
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
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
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
	_, err = o.completeDiscovery(ctx, tenantID, projectID, st, exec, art, approval.ID, approverID, false)
	return approval, err
}

func (o *Orchestrator) pauseMissingInfo(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, blockers []stageagent.Blocker, actorID string) (store.AgentExecution, error) {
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
					"communication_inputs":       map[string]any{"type": "array"},
					"no_communication_confirmed": map[string]any{"type": "boolean"},
				},
			}),
			ResolvableBy: b.ResolvableBy, Status: store.DecisionOpen,
		}
		_ = o.Store.CreateDecision(ctx, d)
		_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_OPENED", map[string]any{"decision_id": d.ID, "code": b.Code})
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "MISSING_INFO"})
	return exec, nil
}

func (o *Orchestrator) pauseException(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, diag failurerouter.Diagnosis, actorID string) (store.AgentExecution, error) {
	st.State = store.StageAwaitingInput
	st.PauseReason = store.DecisionKindException
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	d := store.StageDecision{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID, ExecutionID: exec.ID,
		Kind: store.DecisionKindException, Code: firstCode(diag.Codes), Prompt: "Discovery exception; retry, escalate, or import",
		AnswerSchema: store.MustJSON(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":             map[string]any{"enum": []string{"RETRY", "ESCALATE", "IMPORT"}},
				"import_artifact_id": map[string]any{"type": "string"},
			},
		}),
		ResolvableBy: stageagent.ResolvableOperator, Status: store.DecisionOpen,
	}
	_ = o.Store.CreateDecision(ctx, d)
	_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_OPENED", map[string]any{"decision_id": d.ID, "kind": "EXCEPTION"})
	_ = o.audit(ctx, tenantID, projectID, actorID, "FAILURE_DIAGNOSED", map[string]any{"class": diag.FailureClass, "action": diag.RecommendedAction})
	_ = o.audit(ctx, tenantID, projectID, actorID, "STAGE_PAUSED", map[string]any{"reason": "EXCEPTION"})
	return exec, nil
}

func (o *Orchestrator) escalate(ctx context.Context, tenantID, projectID string, st store.Stage, exec store.AgentExecution, actorID string) (store.AgentExecution, error) {
	st.State = store.StageBlockedEscalation
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	_ = o.Store.UpdateProjectStatus(ctx, tenantID, projectID, store.ProjectBlockedEscalation)
	esc := store.EngineeringEscalation{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceStage: stageagent.StageDiscovery,
		Category: "UNSUPPORTED", Description: "Discovery unsupported evidence", AssignedEngineeringRole: store.RoleEngineer,
		Status: "OPEN", AffectedResourceIDs: store.MustJSON([]string{}), EvidenceRefs: store.MustJSON([]string{exec.OutputArtifactID}),
	}
	_ = o.Store.CreateEscalation(ctx, esc)
	_ = o.audit(ctx, tenantID, projectID, actorID, "ESCALATION_OPENED", map[string]any{"escalation_id": esc.ID})
	return exec, nil
}

// EditDiscoveryInput applies an editable-field patch and optionally re-runs.
func (o *Orchestrator) EditDiscoveryInput(ctx context.Context, tenantID, projectID string, expectedVersion int, baseVersion int, patch map[string]any, reason, actorID string, thenRerun bool) (store.Artifact, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return store.Artifact{}, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	if err != nil {
		return store.Artifact{}, err
	}
	if st.StateVersion != expectedVersion {
		return store.Artifact{}, store.ErrStageVersionMismatch
	}
	if st.State == store.StageRunning || st.State == store.StageOutputSubmitted {
		return store.Artifact{}, ErrBadState
	}
	base, err := o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindDiscoveryInput, baseVersion)
	if err != nil {
		return store.Artifact{}, err
	}
	var input stageagent.DiscoveryInput
	if err := json.Unmarshal(base.PayloadJSON, &input); err != nil {
		return store.Artifact{}, err
	}
	if err := applyDiscoveryPatch(&input, patch); err != nil {
		return store.Artifact{}, err
	}
	art, err := o.writeInputArtifact(ctx, tenantID, projectID, input, store.OriginUserEdit, base.ID)
	if err != nil {
		return store.Artifact{}, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "INPUT_EDITED", map[string]any{"reason": reason, "version": art.Version})
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	if st.State == store.StageAwaitingInput {
		st.State = store.StageReady
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	}
	if thenRerun {
		_, err = o.RunDiscovery(ctx, tenantID, projectID, stageagent.TriggerReExecution, actorID, art.Version)
	}
	return art, err
}

func applyDiscoveryPatch(input *stageagent.DiscoveryInput, patch map[string]any) error {
	b, err := json.Marshal(patch)
	if err != nil {
		return store.ErrInvalid
	}
	var p struct {
		Collection               *stageagent.CollectionOptions    `json:"collection"`
		CommunicationInputs      *[]stageagent.CommunicationInput `json:"communication_inputs"`
		NoCommunicationConfirmed *bool                            `json:"no_communication_confirmed"`
		CollectionMode           *string                          `json:"collection_mode"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return store.ErrInvalid
	}
	// Reject fixed fields if present in raw patch
	for _, forbidden := range []string{"account_ref", "source_vm_ids", "review_mode", "project_id", "schema_version"} {
		if _, ok := patch[forbidden]; ok {
			return store.ErrInvalid
		}
	}
	if p.Collection != nil {
		input.Collection = *p.Collection
	}
	if p.CommunicationInputs != nil {
		input.CommunicationInputs = *p.CommunicationInputs
	}
	if p.NoCommunicationConfirmed != nil {
		input.NoCommunicationConfirmed = *p.NoCommunicationConfirmed
	}
	if p.CollectionMode != nil && *p.CollectionMode == stageagent.CollectionLIVE {
		input.CollectionMode = stageagent.CollectionLIVE
		input.InventoryImportRef = nil
	}
	return nil
}

// ImportInventory implements API 15.8.
func (o *Orchestrator) ImportInventory(ctx context.Context, tenantID, projectID string, expectedVersion int, imp stageagent.InventoryImport, reason, actorID string, thenRerun bool) (importArtifactID string, inputVersion int, err error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return "", 0, err
	}
	project, err := o.Store.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return "", 0, err
	}
	if project.AccountID > 0 && imp.AccountID != project.AccountID {
		return "", 0, store.ErrInvalid
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	if err != nil {
		return "", 0, err
	}
	if st.StateVersion != expectedVersion {
		return "", 0, store.ErrStageVersionMismatch
	}
	if imp.SchemaVersion == "" {
		imp.SchemaVersion = stageagent.SchemaInventoryImport
	}
	payload, err := json.Marshal(imp)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(payload)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindInventoryImport)
	if err != nil {
		return "", 0, err
	}
	impArt := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindInventoryImport, Version: ver, SchemaName: stageagent.SchemaInventoryImport,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "restricted", Origin: store.OriginImport,
	}
	if err := o.Store.CreateArtifact(ctx, impArt); err != nil {
		return "", 0, err
	}
	baseVer := 0
	if st.LatestInputArtifactID != "" {
		if latest, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
			baseVer = latest.Version
		}
	}
	var input stageagent.DiscoveryInput
	if baseVer > 0 {
		base, err := o.Store.GetArtifactByKindVersion(ctx, tenantID, projectID, stageagent.KindDiscoveryInput, baseVer)
		if err != nil {
			return "", 0, err
		}
		_ = json.Unmarshal(base.PayloadJSON, &input)
	} else {
		vms, _ := o.Store.ListProjectVMs(ctx, tenantID, projectID)
		ids := []string{}
		for _, v := range vms {
			ids = append(ids, v.SourceVMID)
		}
		input = stageagent.NewDiscoveryInput(projectID, project.AccountRef, ids, project.ExecutionMode)
	}
	input.CollectionMode = stageagent.CollectionIMPORT
	input.InventoryImportRef = &stageagent.ArtifactRef{ArtifactID: impArt.ID, Version: impArt.Version, SHA256: impArt.SHA256}
	parent := st.LatestInputArtifactID
	inArt, err := o.writeInputArtifact(ctx, tenantID, projectID, input, store.OriginUserEdit, parent)
	if err != nil {
		return "", 0, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "INPUT_EDITED", map[string]any{"reason": reason, "import_artifact_id": impArt.ID})
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	st.State = store.StageReady
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	if thenRerun {
		_, err = o.RunDiscovery(ctx, tenantID, projectID, stageagent.TriggerEdit, actorID, inArt.Version)
	}
	return impArt.ID, inArt.Version, err
}

// AnswerDecision answers an open stage decision (Discovery or Source Design).
func (o *Orchestrator) AnswerDecision(ctx context.Context, tenantID, projectID, decisionID string, expectedVersion int, answer map[string]any, actorID, comment string) error {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return err
	}
	d, err := o.Store.GetDecision(ctx, tenantID, decisionID)
	if err != nil {
		return err
	}
	if d.Status != store.DecisionOpen {
		return store.ErrConflict
	}

	// Route by decision stage.
	sd, sdErr := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageSourceDesign)
	if sdErr == nil && d.StageID == sd.ID {
		return o.AnswerSourceDesignDecision(ctx, tenantID, projectID, sd, d, expectedVersion, answer, actorID, comment)
	}
	pm, pmErr := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageProfileMapping)
	if pmErr == nil && d.StageID == pm.ID {
		return o.AnswerProfileMappingDecision(ctx, tenantID, projectID, pm, d, expectedVersion, answer, actorID, comment)
	}
	td, tdErr := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageTargetDesign)
	if tdErr == nil && d.StageID == td.ID {
		return o.AnswerTargetDesignDecision(ctx, tenantID, projectID, td, d, expectedVersion, answer, actorID, comment)
	}

	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	if err != nil {
		return err
	}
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
			_, err = o.RunDiscovery(ctx, tenantID, projectID, stageagent.TriggerRetry, actorID, 0)
			return err
		case "ESCALATE":
			_ = o.Store.UpdateDecision(ctx, d)
			exec, _ := o.Store.GetExecution(ctx, tenantID, d.ExecutionID)
			_, err = o.escalate(ctx, tenantID, projectID, st, exec, actorID)
			return err
		case "IMPORT":
			_ = o.Store.UpdateDecision(ctx, d)
			return nil // import artifact already created via Import API; operator should call import+rerun
		default:
			return store.ErrInvalid
		}
	}

	// MISSING_INFO / DECISION → input edit
	baseVer := 1
	if st.LatestInputArtifactID != "" {
		if latest, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
			baseVer = latest.Version
		}
	}
	expected := st.StateVersion
	art, err := o.EditDiscoveryInput(ctx, tenantID, projectID, expected, baseVer, answer, comment, actorID, false)
	if err != nil {
		return err
	}
	d.AnswerArtifactID = art.ID
	if err := o.Store.UpdateDecision(ctx, d); err != nil {
		return err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "DECISION_ANSWERED", map[string]any{"decision_id": decisionID})

	open, _ := o.Store.ListDecisions(ctx, tenantID, projectID, store.DecisionOpen)
	stageOpen := 0
	for _, od := range open {
		if od.StageID == st.ID {
			stageOpen++
		}
	}
	if stageOpen == 0 {
		_, err = o.RunDiscovery(ctx, tenantID, projectID, stageagent.TriggerEdit, actorID, art.Version)
	}
	return err
}

func (o *Orchestrator) audit(ctx context.Context, tenantID, projectID, actorID, eventType string, payload map[string]any) error {
	return o.Store.AppendAudit(ctx, store.AuditEvent{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		EventType: eventType, ActorID: actorID, Payload: store.MustJSON(payload),
	})
}

func firstCode(codes []string) string {
	if len(codes) == 0 {
		return "exception"
	}
	return codes[0]
}
