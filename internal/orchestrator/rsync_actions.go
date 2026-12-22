package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/gateway"
	mearsync "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/rsync"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// RsyncStageRequest is used to create a pinned rsync-stage-request artifact.
type RsyncStageRequest struct {
	SourceVMID         string `json:"source_vm_id"`
	Stage              string `json:"stage"`
	ApplicationStopped bool   `json:"application_stopped"`
	FinalDelta         bool   `json:"final_delta"`
}

// RsyncStageArtifactView is returned after preparing a stage request.
type RsyncStageArtifactView struct {
	ArtifactID string `json:"artifact_id"`
	SHA256     string `json:"sha256"`
	Version    int    `json:"version"`
	WorkloadID string `json:"workload_id,omitempty"`
}

// RsyncExecuteResult is returned after executing a gated Rsync stage.
type RsyncExecuteResult struct {
	Status       string `json:"status"`
	Stage        string `json:"stage"`
	WorkloadID   string `json:"workload_id"`
	SourceVMID   string `json:"source_vm_id"`
	ApprovalID   string `json:"approval_id,omitempty"`
	Mode         string `json:"mode,omitempty"`
	DiagnosisRef string `json:"diagnosis_ref,omitempty"`
	CutoverDone  bool   `json:"cutover_done,omitempty"`
}

// ReadinessExecuteResult is returned after validation.
type ReadinessExecuteResult struct {
	SourceVMID string `json:"source_vm_id"`
	Result     string `json:"result"`
	ReportRef  string `json:"report_ref"`
}

// PrepareRsyncStageRequest ensures a workload exists (creates if needed), runs
// non-ACTION stages as required up to the requested stage's predecessor for
// precheck path, and writes a pinned rsync-stage-request artifact.
func (o *Orchestrator) PrepareRsyncStageRequest(ctx context.Context, actor Actor, projectID string, req RsyncStageRequest) (RsyncStageArtifactView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return RsyncStageArtifactView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return RsyncStageArtifactView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return RsyncStageArtifactView{}, err
	}
	req.SourceVMID = strings.TrimSpace(req.SourceVMID)
	req.Stage = strings.TrimSpace(req.Stage)
	if req.SourceVMID == "" || req.Stage == "" {
		return RsyncStageArtifactView{}, errValidation("source_vm_id and stage are required")
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return RsyncStageArtifactView{}, err
	}
	vm, err := findVM(vms, req.SourceVMID)
	if err != nil {
		return RsyncStageArtifactView{}, err
	}
	if vm.TargetVSIID == nil || *vm.TargetVSIID == "" {
		return RsyncStageArtifactView{}, errConflict("VM must be PROVISIONED before Rsync", ErrorDetail{Field: "source_vm_id", Issue: "not_provisioned"})
	}
	target := *vm.TargetVSIID
	workloadID := vm.RsyncWorkloadID
	if workloadID == "" {
		wlRes, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
			TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
			AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartWorkload,
			ResourceIDs: []string{req.SourceVMID},
			Arguments: mustJSON(map[string]any{"source_vm_id": req.SourceVMID, "target_vsi_id": target}),
		})
		if err != nil {
			return RsyncStageArtifactView{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "start_workload_failed"})
		}
		var wl mearsync.Workload
		_ = json.Unmarshal(wlRes.Detail, &wl)
		workloadID = wl.ID
		_ = o.persistRsyncState(ctx, actor, project.ID, req.SourceVMID, target, workloadID, "", mearsync.StatusPending, "RSYNC_READY", "HEALTHY", false)
	}

	// Auto-run precheck when preparing initial-sync if not yet done.
	recStage := vm.RsyncStage
	if rec, err := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, req.SourceVMID); err == nil {
		recStage = rec.CurrentStage
	}
	if req.Stage == mearsync.StageInitialSync && recStage == "" {
		pre, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
			TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
			AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
			ResourceIDs: []string{req.SourceVMID},
			Arguments: mustJSON(map[string]any{"workload_id": workloadID, "stage": mearsync.StagePrecheck}),
		})
		if err != nil {
			return RsyncStageArtifactView{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "precheck_failed"})
		}
		var sr mearsync.StageResult
		_ = json.Unmarshal(pre.Detail, &sr)
		_ = o.persistRsyncState(ctx, actor, project.ID, req.SourceVMID, target, workloadID, sr.Stage, sr.Status, "RSYNC_RUNNING", "HEALTHY", false)
		recStage = mearsync.StagePrecheck
	}

	payload, err := json.Marshal(map[string]any{
		"schema_version":      "rsync-stage-request.v1",
		"source_vm_id":        req.SourceVMID,
		"target_vsi_id":       target,
		"workload_id":         workloadID,
		"stage":               req.Stage,
		"application_stopped": req.ApplicationStopped,
		"final_delta":         req.FinalDelta,
		"prior_stage":         recStage,
	})
	if err != nil {
		return RsyncStageArtifactView{}, err
	}
	if containsSecret(payload) {
		return RsyncStageArtifactView{}, errOutOfScope("rsync stage request contains secret material")
	}
	art, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "rsync-stage-request",
		SchemaName: "rsync-stage-request.v1", Payload: payload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return RsyncStageArtifactView{}, wrapStore(err)
	}
	return RsyncStageArtifactView{ArtifactID: art.ID, SHA256: art.SHA256, Version: art.Version, WorkloadID: workloadID}, nil
}

// ExecuteRsyncStage runs an ACTION-gated Rsync stage from a pinned request artifact.
func (o *Orchestrator) ExecuteRsyncStage(ctx context.Context, actor Actor, projectID, action string, req ActionApproveRequest) (RsyncExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return RsyncExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return RsyncExecuteResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return RsyncExecuteResult{}, err
	}
	if o.gateway == nil {
		return RsyncExecuteResult{}, errConflict("tool gateway is unavailable")
	}
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case gateway.ActionRsyncInitialSync, gateway.ActionRsyncDeltaSync, gateway.ActionRsyncFinalDelta:
	default:
		return RsyncExecuteResult{}, errValidation("unsupported rsync action", ErrorDetail{Field: "action", Issue: "unsupported"})
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return RsyncExecuteResult{}, err
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return RsyncExecuteResult{}, wrapStore(err)
	}
	if !strings.EqualFold(artifact.SHA256, req.PayloadSHA256) {
		return RsyncExecuteResult{}, errConflict("execute must pin the exact sha256", ErrorDetail{Field: "payload_sha256", Issue: "pin_mismatch"})
	}
	var body struct {
		SourceVMID         string `json:"source_vm_id"`
		WorkloadID         string `json:"workload_id"`
		Stage              string `json:"stage"`
		ApplicationStopped bool   `json:"application_stopped"`
		FinalDelta         bool   `json:"final_delta"`
		TargetVSIID        string `json:"target_vsi_id"`
	}
	if err := json.Unmarshal(artifact.PayloadBytes, &body); err != nil {
		return RsyncExecuteResult{}, errConflict("rsync-stage-request artifact is invalid")
	}
	if len(req.ResourceScope) == 1 && req.ResourceScope[0] != body.SourceVMID {
		return RsyncExecuteResult{}, errConflict("resource_scope must match request source_vm_id")
	}
	scope := req.ResourceScope
	if len(scope) == 0 {
		scope = []string{body.SourceVMID}
	}
	if action == gateway.ActionRsyncFinalDelta {
		body.FinalDelta = true
		if !body.ApplicationStopped {
			return RsyncExecuteResult{}, errValidation("application_stopped required for final delta")
		}
	}
	vm, err := findVM(vms, body.SourceVMID)
	if err != nil {
		return RsyncExecuteResult{}, err
	}
	if err := o.checkWaveExecutionAllowed(ctx, actor.TenantID, project.ID, vm, vms); err != nil {
		return RsyncExecuteResult{}, err
	}
	target := body.TargetVSIID
	if target == "" && vm.TargetVSIID != nil {
		target = *vm.TargetVSIID
	}

	gwRes, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
		ResourceIDs: scope, PayloadRef: artifact.ID, PayloadSHA256: artifact.SHA256,
		Arguments: mustJSON(map[string]any{
			"workload_id": body.WorkloadID, "stage": body.Stage,
			"application_stopped": body.ApplicationStopped, "final_delta": body.FinalDelta,
			"action": action,
		}),
	})
	if err != nil {
		code := gwRes.ErrorCode
		if code == "approval_required" || code == "scope_mismatch" {
			return RsyncExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "approval", Issue: code})
		}
		return RsyncExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: code})
	}
	var stageRes mearsync.StageResult
	_ = json.Unmarshal(gwRes.Detail, &stageRes)

	resultPayload, _ := json.Marshal(map[string]any{
		"schema_version": "rsync-stage-result.v1",
		"workload_id":    stageRes.WorkloadID,
		"stage":          stageRes.Stage,
		"status":         stageRes.Status,
		"final_delta":    body.FinalDelta,
		"mode":           stageRes.Mode,
		"request_ref":    map[string]any{"artifact_id": artifact.ID, "sha256": artifact.SHA256},
	})
	resultArt, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "rsync-stage-result",
		SchemaName: "rsync-stage-result.v1", Payload: resultPayload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return RsyncExecuteResult{}, wrapStore(err)
	}

	out := RsyncExecuteResult{
		Status: stageRes.Status, Stage: stageRes.Stage, WorkloadID: body.WorkloadID,
		SourceVMID: body.SourceVMID, ApprovalID: gwRes.InvocationID, Mode: stageRes.Mode,
		CutoverDone: body.FinalDelta && stageRes.Status == mearsync.StatusSucceeded,
	}

	lifecycle := "RSYNC_RUNNING"
	mon := "HEALTHY"
	cutover := body.FinalDelta && stageRes.Status == mearsync.StatusSucceeded
	if stageRes.Status == mearsync.StatusFailed {
		lifecycle = "RSYNC_FAILED"
		mon = "DEGRADED"
		diagRef, _ := o.writeDiagnosis(ctx, actor, project.ID, body.SourceVMID, body.WorkloadID, stageRes.Stage, "injected or echo stage failure")
		out.DiagnosisRef = diagRef
		_ = o.store.UpdateVMReadiness(ctx, actor.TenantID, project.ID, body.SourceVMID, "", "", diagRef)
	}
	_ = o.persistRsyncState(ctx, actor, project.ID, body.SourceVMID, target, body.WorkloadID, stageRes.Stage, stageRes.Status, lifecycle, mon, cutover)

	rec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, body.SourceVMID)
	if rec.ID != "" {
		n, _ := o.store.NextMigrationAttemptNo(ctx, rec.ID, stageRes.Stage)
		_ = o.store.InsertMigrationAttempt(ctx, store.MigrationAttempt{
			TenantID: actor.TenantID, ProjectID: project.ID, MigrationRecordID: rec.ID,
			AttemptNo: n, Stage: stageRes.Stage, Action: action, Status: stageRes.Status,
			PayloadSHA256: artifact.SHA256, RequestArtifactID: artifact.ID, ResultArtifactID: resultArt.ID,
			DiagnosisArtifactID: out.DiagnosisRef, ErrorMessage: "",
		})
		raw, _ := json.Marshal(stageRes)
		_ = o.store.InsertMigrationObservation(ctx, actor.TenantID, project.ID, rec.ID, stageRes.Status, mon, stageRes.Stage, raw, false)
	}

	if cutover {
		cutPayload, _ := json.Marshal(map[string]any{
			"schema_version": "cutover-outcome.v1",
			"source_vm_id":   body.SourceVMID,
			"workload_id":    body.WorkloadID,
			"approval_id":    gwRes.InvocationID,
			"stage":          stageRes.Stage,
			"status":         stageRes.Status,
		})
		_, _ = o.store.InsertArtifact(ctx, store.WriteArtifact{
			TenantID: actor.TenantID, ProjectID: project.ID, Kind: "cutover-outcome",
			SchemaName: "cutover-outcome.v1", Payload: cutPayload, Origin: "ORCHESTRATOR",
		})
		// Auto postcheck + report after successful cutover.
		for _, stg := range []string{mearsync.StagePostcheck, mearsync.StageReport} {
			pr, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
				TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
				AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
				ResourceIDs: scope,
				Arguments: mustJSON(map[string]any{"workload_id": body.WorkloadID, "stage": stg}),
			})
			if err != nil {
				return out, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "post_cutover_failed"})
			}
			var sr mearsync.StageResult
			_ = json.Unmarshal(pr.Detail, &sr)
			_ = o.persistRsyncState(ctx, actor, project.ID, body.SourceVMID, target, body.WorkloadID, sr.Stage, sr.Status, "RSYNC_RUNNING", "HEALTHY", true)
		}
	}

	_ = o.audit(ctx, o.store, actor, project.ID, "RSYNC_STAGE_EXECUTED", artifact.ID, action, checksum(artifact))
	return out, nil
}

// ExecuteRsyncRetry re-runs a failed stage after diagnosis ACTION approval.
func (o *Orchestrator) ExecuteRsyncRetry(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (RsyncExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return RsyncExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return RsyncExecuteResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return RsyncExecuteResult{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return RsyncExecuteResult{}, err
	}
	diag, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return RsyncExecuteResult{}, wrapStore(err)
	}
	if !strings.EqualFold(diag.SHA256, req.PayloadSHA256) {
		return RsyncExecuteResult{}, errConflict("retry must pin diagnosis sha256")
	}
	var body struct {
		SourceVMID string `json:"source_vm_id"`
		WorkloadID string `json:"workload_id"`
		Stage      string `json:"failed_stage"`
	}
	if err := json.Unmarshal(diag.PayloadBytes, &body); err != nil {
		return RsyncExecuteResult{}, errConflict("diagnosis-report invalid")
	}
	vm, err := findVM(vms, body.SourceVMID)
	if err != nil {
		return RsyncExecuteResult{}, err
	}
	if err := o.checkWaveExecutionAllowed(ctx, actor.TenantID, project.ID, vm, vms); err != nil {
		return RsyncExecuteResult{}, err
	}
	target := ""
	if vm.TargetVSIID != nil {
		target = *vm.TargetVSIID
	}
	if body.WorkloadID == "" {
		body.WorkloadID = vm.RsyncWorkloadID
	}
	approval, err := o.store.FindGrantedActionApproval(ctx, actor.TenantID, project.ID, gateway.ActionRetry, diag.ID, diag.SHA256)
	if err != nil {
		return RsyncExecuteResult{}, errConflict("retry approval required", ErrorDetail{Field: "approval", Issue: "approval_required"})
	}
	if err := o.store.UpdateApprovalStatus(ctx, actor.TenantID, approval.ID, "CONSUMED"); err != nil {
		return RsyncExecuteResult{}, wrapStore(err)
	}

	// Controlled retry: after retry ACTION is consumed, mint a one-shot stage ACTION and re-run.
	prep, err := o.PrepareRsyncStageRequest(ctx, actor, project.ID, RsyncStageRequest{SourceVMID: body.SourceVMID, Stage: body.Stage})
	if err != nil {
		return RsyncExecuteResult{}, err
	}
	if prep.WorkloadID != "" {
		body.WorkloadID = prep.WorkloadID
	}
	stageAction := mearsync.ActionForStage(body.Stage, false)
	if stageAction == "" {
		stageAction = gateway.ActionRsyncInitialSync
	}
	apID := uuid.NewString()
	scope, _ := json.Marshal([]string{body.SourceVMID})
	if err := o.store.InsertApproval(ctx, store.Approval{
		ID: apID, TenantID: actor.TenantID, ProjectID: project.ID, ApprovalType: "ACTION",
		Action: stageAction, ResourceScope: scope, PayloadVersion: prep.Version,
		PayloadSHA256: prep.SHA256, ArtifactID: prep.ArtifactID, ApproverUserID: actor.UserID, Status: "GRANTED",
	}); err != nil {
		return RsyncExecuteResult{}, wrapStore(err)
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
		ResourceIDs: []string{body.SourceVMID}, PayloadRef: prep.ArtifactID, PayloadSHA256: prep.SHA256,
		Arguments: mustJSON(map[string]any{
			"workload_id": body.WorkloadID, "stage": body.Stage, "action": stageAction,
		}),
	})
	if err != nil {
		return RsyncExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "retry_failed"})
	}
	var stageRes mearsync.StageResult
	_ = json.Unmarshal(res.Detail, &stageRes)
	_ = o.persistRsyncState(ctx, actor, project.ID, body.SourceVMID, target, body.WorkloadID, stageRes.Stage, stageRes.Status, "RSYNC_RUNNING", "HEALTHY", false)
	return RsyncExecuteResult{
		Status: stageRes.Status, Stage: stageRes.Stage, WorkloadID: body.WorkloadID,
		SourceVMID: body.SourceVMID, ApprovalID: approval.ID, Mode: stageRes.Mode,
	}, nil
}

// RunVMReadiness evaluates validation tools and stores readiness-report.v1.
func (o *Orchestrator) RunVMReadiness(ctx context.Context, actor Actor, projectID, sourceVMID string) (ReadinessExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ReadinessExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return ReadinessExecuteResult{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return ReadinessExecuteResult{}, err
	}
	if project.MigrationPath == pathVMwareToHyperV {
		return o.RunHyperVVMReadiness(ctx, actor, projectID, sourceVMID, HyperVReadinessOptions{})
	}
	vm, err := findVM(vms, sourceVMID)
	if err != nil {
		return ReadinessExecuteResult{}, err
	}
	target := ""
	if vm.TargetVSIID != nil {
		target = *vm.TargetVSIID
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolValidationEvaluate,
		ResourceIDs: []string{sourceVMID},
		Arguments: mustJSON(map[string]any{
			"source_vm_id": sourceVMID, "target_vsi_id": target,
			"rsync_stage": vm.RsyncStage, "rsync_status": vm.RsyncStatus,
		}),
	})
	if err != nil {
		return ReadinessExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "validation", Issue: "failed"})
	}
	var rep map[string]any
	_ = json.Unmarshal(res.Detail, &rep)
	result, _ := rep["result"].(string)
	payload, _ := json.Marshal(map[string]any{
		"schema_version": "readiness-report.v1",
		"project_vm_id":  sourceVMID,
		"result":         result,
		"checks":         rep["checks"],
	})
	art, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "readiness-report",
		SchemaName: "readiness-report.v1", Payload: payload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return ReadinessExecuteResult{}, wrapStore(err)
	}
	_ = o.store.UpdateVMReadiness(ctx, actor.TenantID, project.ID, sourceVMID, result, art.ID, "")
	if rec, err := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, sourceVMID); err == nil {
		rec.Readiness = result
		_ = o.store.UpsertMigrationRecord(ctx, rec)
	}
	if strings.EqualFold(result, "READY") {
		o.onVMCompleted(ctx, actor, project.ID, sourceVMID)
	}
	_ = o.maybeCompleteProject(ctx, actor, project.ID)
	return ReadinessExecuteResult{SourceVMID: sourceVMID, Result: result, ReportRef: art.ID}, nil
}

// PollVMRsync refreshes status/monitoring from Echo and persists observation.
func (o *Orchestrator) PollVMRsync(ctx context.Context, actor Actor, projectID, sourceVMID string) (VMView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return VMView{}, err
	}
	if err := requireRead(actor); err != nil {
		return VMView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return VMView{}, err
	}
	vm, err := findVM(vms, sourceVMID)
	if err != nil {
		return VMView{}, err
	}
	if vm.RsyncWorkloadID == "" {
		return vmView(vm), nil
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStatus,
		ResourceIDs: []string{sourceVMID},
		Arguments: mustJSON(map[string]any{"workload_id": vm.RsyncWorkloadID}),
	})
	if err != nil {
		_ = o.store.UpdateVMRsync(ctx, actor.TenantID, project.ID, sourceVMID, vm.RsyncWorkloadID, vm.RsyncStage, mearsync.StatusUnknown, "", "DEGRADED", vm.RsyncCutoverConfirmed)
		vms2, _ := o.store.ListVMs(ctx, actor.TenantID, project.ID)
		vm2, _ := findVM(vms2, sourceVMID)
		return vmView(vm2), nil
	}
	var poll mearsync.PollResult
	_ = json.Unmarshal(res.Detail, &poll)
	target := ""
	if vm.TargetVSIID != nil {
		target = *vm.TargetVSIID
	}
	_ = o.persistRsyncState(ctx, actor, project.ID, sourceVMID, target, vm.RsyncWorkloadID, poll.Stage, poll.Status, "", poll.MonitoringStatus, vm.RsyncCutoverConfirmed)
	if rec, err := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, sourceVMID); err == nil {
		raw, _ := json.Marshal(poll)
		_ = o.store.InsertMigrationObservation(ctx, actor.TenantID, project.ID, rec.ID, poll.Status, poll.MonitoringStatus, poll.Stage, raw, false)
	}
	vms2, _ := o.store.ListVMs(ctx, actor.TenantID, project.ID)
	vm2, _ := findVM(vms2, sourceVMID)
	return vmView(vm2), nil
}

func (o *Orchestrator) persistRsyncState(ctx context.Context, actor Actor, projectID, sourceVMID, target, workloadID, stage, status, lifecycle, monitoring string, cutover bool) error {
	if monitoring == "" {
		monitoring = "HEALTHY"
	}
	if err := o.store.UpdateVMRsync(ctx, actor.TenantID, projectID, sourceVMID, workloadID, stage, status, lifecycle, monitoring, cutover); err != nil {
		return err
	}
	ready := "NOT_STARTED"
	if rec, err := o.store.GetMigrationRecord(ctx, actor.TenantID, projectID, sourceVMID); err == nil {
		ready = rec.Readiness
	}
	return o.store.UpsertMigrationRecord(ctx, store.MigrationRecord{
		TenantID: actor.TenantID, ProjectID: projectID, SourceVMID: sourceVMID, TargetVSIID: target,
		RsyncWorkloadID: workloadID, CurrentStage: stage, Status: status,
		RsyncCutoverConfirmed: cutover, MonitoringStatus: monitoring, Readiness: ready,
	})
}

func (o *Orchestrator) writeDiagnosis(ctx context.Context, actor Actor, projectID, sourceVMID, workloadID, stage, summary string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"schema_version":         "diagnosis-report.v1",
		"source_vm_id":           sourceVMID,
		"workload_id":            workloadID,
		"failed_stage":           stage,
		"failure_summary":        summary,
		"classification":         "RETRY_CANDIDATE",
		"recommended_actions":    []string{"operator_approved_retry"},
		"root_cause_confidence":  0.5,
	})
	art, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: projectID, Kind: "diagnosis-report",
		SchemaName: "diagnosis-report.v1", Payload: payload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return "", err
	}
	return art.ID, nil
}

func (o *Orchestrator) maybeCompleteProject(ctx context.Context, actor Actor, projectID string) error {
	project, err := o.store.GetProject(ctx, actor.TenantID, projectID)
	if err != nil {
		return err
	}
	vms, err := o.store.ListVMs(ctx, actor.TenantID, projectID)
	if err != nil || len(vms) == 0 {
		return err
	}
	for _, vm := range vms {
		if project.MigrationPath == pathVMwareToHyperV {
			if vm.TargetHyperVVMID == "" || vm.Readiness != "READY" {
				return nil
			}
			continue
		}
		if !vm.RsyncCutoverConfirmed || vm.Readiness != "READY" {
			return nil
		}
	}
	return o.store.UpdateProjectStatus(ctx, actor.TenantID, projectID, "COMPLETED")
}

// RsyncFailNext injects a mock failure for tests.
func (o *Orchestrator) RsyncFailNext(workloadID, stage string) {
	if o != nil && o.rsync != nil {
		o.rsync.FailNextStage(workloadID, stage)
	}
}

func findVM(vms []store.VM, sourceVMID string) (store.VM, error) {
	for _, vm := range vms {
		if vm.SourceVMID == sourceVMID {
			return vm, nil
		}
	}
	return store.VM{}, errNotFound("vm not found")
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

