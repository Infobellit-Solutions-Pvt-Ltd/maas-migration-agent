package orchestrator

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/gateway"
	meastarwind "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/starwind"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// StarWindPrecheckResult is returned by POST .../vms/{vm}/starwind/precheck.
type StarWindPrecheckResult struct {
	SourceVMID string   `json:"source_vm_id"`
	Status     string   `json:"status"`
	Checks     []string `json:"checks"`
	ArtifactID string   `json:"artifact_id"`
	Mode       string   `json:"mode"`
}

// StarWindMigrateExecuteResult is returned by POST .../actions/starwind_migrate/execute.
type StarWindMigrateExecuteResult struct {
	SourceVMID         string   `json:"source_vm_id"`
	JobID              string   `json:"job_id"`
	TargetHyperVVMID   string   `json:"target_hyperv_vm_id,omitempty"`
	ConvertedDisks     []string `json:"converted_disks,omitempty"`
	Status             string   `json:"status"`
	ApprovalID         string   `json:"approval_id,omitempty"`
	ResultArtifactID   string   `json:"result_artifact_id,omitempty"`
	DiagnosisRef       string   `json:"diagnosis_ref,omitempty"`
	RecoveryOutcomeRef string   `json:"recovery_outcome_ref,omitempty"`
	Mode               string   `json:"mode"`
}

// RecoveryOutcomeView is returned by GET .../vms/{vm}/recovery-outcome.
type RecoveryOutcomeView struct {
	SchemaVersion      string   `json:"schema_version"`
	ProjectVMID        string   `json:"project_vm_id"`
	SourceVMID         string   `json:"source_vm_id"`
	ArtifactID         string   `json:"artifact_id"`
	MigrateResultRef   string   `json:"migrate_result_ref,omitempty"`
	ReadinessReportRef string   `json:"readiness_report_ref,omitempty"`
	DiagnosisRefs      []string `json:"diagnosis_refs"`
	RetryAttemptRefs   []string `json:"retry_attempt_refs"`
	FinalStatus        string   `json:"final_status"`
	RecordedAt         string   `json:"recorded_at"`
}

// HyperVReadinessOptions lets callers pass optional live/test application evidence flags.
type HyperVReadinessOptions struct {
	HasAppEvidence  *bool    `json:"has_app_evidence,omitempty"`
	ForceFailChecks []string `json:"force_fail_checks,omitempty"`
	ForceInconcl    []string `json:"force_inconclusive_checks,omitempty"`
}

// StarWindFailNext injects a single mock StarWind migrate failure (tests only).
func (o *Orchestrator) StarWindFailNext(sourceVMID string) {
	if o != nil && o.gateway != nil && o.gateway.StarWindEngine() != nil {
		o.gateway.StarWindEngine().FailNext(sourceVMID)
	}
}

// RunStarWindPrecheck runs non-mutating starwind.precheck for a Hyper-V pilot VM.
func (o *Orchestrator) RunStarWindPrecheck(ctx context.Context, actor Actor, projectID, sourceVMID string) (StarWindPrecheckResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return StarWindPrecheckResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return StarWindPrecheckResult{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return StarWindPrecheckResult{}, err
	}
	if project.MigrationPath != pathVMwareToHyperV {
		return StarWindPrecheckResult{}, errValidation("starwind precheck is only valid for VMWARE_TO_HYPERV projects")
	}
	if _, err := findVM(vms, sourceVMID); err != nil {
		return StarWindPrecheckResult{}, err
	}
	reqArt, err := o.latestStarWindRequest(ctx, actor.TenantID, project.ID, sourceVMID)
	if err != nil {
		return StarWindPrecheckResult{}, err
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolStarWindPrecheck,
		ResourceIDs: []string{sourceVMID}, PayloadRef: reqArt.ID, PayloadSHA256: reqArt.SHA256,
		Arguments: reqArt.PayloadBytes,
	})
	if err != nil {
		return StarWindPrecheckResult{}, errConflict(err.Error(), ErrorDetail{Field: "starwind", Issue: "precheck_failed"})
	}
	var pre meastarwind.PrecheckResult
	_ = json.Unmarshal(res.Detail, &pre)
	payload, _ := json.Marshal(map[string]any{
		"schema_version": "starwind-precheck-result.v1",
		"source_vm_id":   sourceVMID,
		"status":         pre.Status,
		"checks":         pre.Checks,
		"mode":           pre.Mode,
	})
	art, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "starwind-precheck-result",
		SchemaName: "starwind-precheck-result.v1", Payload: payload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return StarWindPrecheckResult{}, wrapStore(err)
	}
	_ = o.audit(ctx, o.store, actor, project.ID, "STARWIND_PRECHECK", art.ID, pre.Status, checksum(art))
	return StarWindPrecheckResult{
		SourceVMID: sourceVMID, Status: pre.Status, Checks: pre.Checks, ArtifactID: art.ID, Mode: pre.Mode,
	}, nil
}

// ExecuteStarWindMigrate executes an ACTION-approved starwind_migrate for one VM.
func (o *Orchestrator) ExecuteStarWindMigrate(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (StarWindMigrateExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	if project.MigrationPath != pathVMwareToHyperV {
		return StarWindMigrateExecuteResult{}, errValidation("starwind_migrate is only valid for VMWARE_TO_HYPERV projects")
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return StarWindMigrateExecuteResult{}, wrapStore(err)
	}
	if !strings.EqualFold(artifact.SHA256, req.PayloadSHA256) {
		return StarWindMigrateExecuteResult{}, errConflict("execute must pin the exact starwind-migrate-request sha256", ErrorDetail{Field: "payload_sha256", Issue: "pin_mismatch"})
	}
	var migReq meastarwind.MigrateRequest
	if err := json.Unmarshal(artifact.PayloadBytes, &migReq); err != nil || migReq.SourceVMID == "" {
		return StarWindMigrateExecuteResult{}, errConflict("starwind-migrate-request artifact is invalid")
	}
	vm, err := findVM(vms, migReq.SourceVMID)
	if err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	if err := o.checkWaveExecutionAllowed(ctx, actor.TenantID, project.ID, vm, vms); err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	scope := req.ResourceScope
	if len(scope) == 0 {
		scope = []string{migReq.SourceVMID}
	}
	gwRes, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolStarWindMigrate,
		ResourceIDs: scope, PayloadRef: artifact.ID, PayloadSHA256: artifact.SHA256,
		Arguments: artifact.PayloadBytes,
	})
	if err != nil {
		code := gwRes.ErrorCode
		if code == "" {
			code = "starwind_migrate_failed"
		}
		return StarWindMigrateExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "starwind", Issue: code})
	}
	var migRes meastarwind.MigrateResult
	_ = json.Unmarshal(gwRes.Detail, &migRes)
	return o.recordStarWindMigrateOutcome(ctx, actor, project, vm, artifact, gwRes.InvocationID, migRes)
}

func (o *Orchestrator) recordStarWindMigrateOutcome(
	ctx context.Context, actor Actor, project store.Project, vm store.VM,
	reqArt store.Artifact, approvalID string, migRes meastarwind.MigrateResult,
) (StarWindMigrateExecuteResult, error) {
	resPayload, _ := json.Marshal(map[string]any{
		"schema_version":      "starwind-migrate-result.v1",
		"source_vm_id":        vm.SourceVMID,
		"job_id":              migRes.JobID,
		"target_hyperv_vm_id": migRes.TargetHyperVVMID,
		"converted_disks":     migRes.ConvertedDisks,
		"status":              migRes.Status,
		"message":             migRes.Message,
		"mode":                migRes.Mode,
	})
	resArt, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "starwind-migrate-result",
		SchemaName: "starwind-migrate-result.v1", Payload: resPayload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return StarWindMigrateExecuteResult{}, wrapStore(err)
	}

	rec := store.MigrationRecord{
		TenantID: actor.TenantID, ProjectID: project.ID, SourceVMID: vm.SourceVMID,
		StarWindJobID: migRes.JobID, MigrationPath: pathVMwareToHyperV,
		CurrentStage: "starwind_migrate", Status: migRes.Status,
		MonitoringStatus: "HEALTHY", Readiness: vm.Readiness,
	}
	if existing, err := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, vm.SourceVMID); err == nil {
		rec.ID = existing.ID
	}
	_ = o.store.UpsertMigrationRecord(ctx, rec)
	rec, _ = o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, vm.SourceVMID)
	attemptNo, _ := o.store.NextMigrationAttemptNo(ctx, rec.ID, "starwind_migrate")

	out := StarWindMigrateExecuteResult{
		SourceVMID:       vm.SourceVMID,
		JobID:            migRes.JobID,
		TargetHyperVVMID: migRes.TargetHyperVVMID,
		ConvertedDisks:   migRes.ConvertedDisks,
		Status:           migRes.Status,
		ApprovalID:       approvalID,
		ResultArtifactID: resArt.ID,
		Mode:             migRes.Mode,
	}

	diagID := ""
	if migRes.Status != meastarwind.StatusSucceeded {
		diagPayload, _ := json.Marshal(map[string]any{
			"schema_version":  "diagnosis-report.v1",
			"source_vm_id":    vm.SourceVMID,
			"migration_path":  pathVMwareToHyperV,
			"failed_stage":    "starwind_migrate",
			"request_ref":     reqArt.ID,
			"request_sha256":  reqArt.SHA256,
			"classification":  "RETRY_CANDIDATE",
			"summary":         migRes.Message,
			"evidence_refs":   []string{resArt.ID},
		})
		if dArt, derr := o.store.InsertArtifact(ctx, store.WriteArtifact{
			TenantID: actor.TenantID, ProjectID: project.ID, Kind: "diagnosis-report",
			SchemaName: "diagnosis-report.v1", Payload: diagPayload, Origin: "ORCHESTRATOR",
		}); derr == nil {
			diagID = dArt.ID
			out.DiagnosisRef = diagID
		}
		_ = o.store.UpdateVMHyperV(ctx, actor.TenantID, project.ID, vm.SourceVMID, "", "STARWIND_FAILED", "DEGRADED")
		_ = o.store.UpdateVMReadiness(ctx, actor.TenantID, project.ID, vm.SourceVMID, "NOT_READY", "", diagID)
		o.recordVMFailureException(ctx, actor.TenantID, project.ID, vm.WaveID, vm.SourceVMID, "starwind_migrate", migRes.Message, []string{diagID, resArt.ID})
	} else {
		_ = o.store.UpdateVMHyperV(ctx, actor.TenantID, project.ID, vm.SourceVMID, migRes.TargetHyperVVMID, "MIGRATED", "HEALTHY")
	}

	_ = o.store.InsertMigrationAttempt(ctx, store.MigrationAttempt{
		TenantID: actor.TenantID, ProjectID: project.ID, MigrationRecordID: rec.ID,
		AttemptNo: attemptNo, Stage: "starwind_migrate", Action: gateway.ActionStarWindMigrate,
		Status: migRes.Status, PayloadSHA256: reqArt.SHA256,
		RequestArtifactID: reqArt.ID, ResultArtifactID: resArt.ID,
		DiagnosisArtifactID: diagID, ErrorMessage: migRes.Message,
	})

	if migRes.Status != meastarwind.StatusSucceeded {
		if recView, rerr := o.writeRecoveryOutcome(ctx, actor, project, vm, resArt.ID, "", "FAILED"); rerr == nil {
			out.RecoveryOutcomeRef = recView.ArtifactID
		}
	}
	_ = o.audit(ctx, o.store, actor, project.ID, "STARWIND_MIGRATE_EXECUTED", resArt.ID, migRes.Status, checksum(resArt))
	return out, nil
}

// ExecuteStarWindRetry re-runs a failed Hyper-V starwind_migrate after retry ACTION approval.
func (o *Orchestrator) ExecuteStarWindRetry(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (StarWindMigrateExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	diag, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return StarWindMigrateExecuteResult{}, wrapStore(err)
	}
	if !strings.EqualFold(diag.SHA256, req.PayloadSHA256) {
		return StarWindMigrateExecuteResult{}, errConflict("retry must pin diagnosis sha256")
	}
	var body struct {
		SourceVMID string `json:"source_vm_id"`
		RequestRef string `json:"request_ref"`
	}
	if err := json.Unmarshal(diag.PayloadBytes, &body); err != nil || body.SourceVMID == "" {
		return StarWindMigrateExecuteResult{}, errConflict("diagnosis-report invalid")
	}
	vm, err := findVM(vms, body.SourceVMID)
	if err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	if err := o.checkWaveExecutionAllowed(ctx, actor.TenantID, project.ID, vm, vms); err != nil {
		return StarWindMigrateExecuteResult{}, err
	}
	approval, err := o.store.FindGrantedActionApproval(ctx, actor.TenantID, project.ID, gateway.ActionRetry, diag.ID, diag.SHA256)
	if err != nil {
		return StarWindMigrateExecuteResult{}, errConflict("retry approval required", ErrorDetail{Field: "approval", Issue: "approval_required"})
	}
	if err := o.store.UpdateApprovalStatus(ctx, actor.TenantID, approval.ID, "CONSUMED"); err != nil {
		return StarWindMigrateExecuteResult{}, wrapStore(err)
	}
	var reqArt store.Artifact
	if body.RequestRef != "" {
		reqArt, err = o.store.GetArtifact(ctx, actor.TenantID, project.ID, body.RequestRef)
	} else {
		reqArt, err = o.latestStarWindRequest(ctx, actor.TenantID, project.ID, body.SourceVMID)
	}
	if err != nil {
		return StarWindMigrateExecuteResult{}, wrapStore(err)
	}
	// Controlled retry: after retry ACTION is consumed, mint a one-shot starwind_migrate ACTION and re-run.
	apID := uuid.NewString()
	scope, _ := json.Marshal([]string{body.SourceVMID})
	if err := o.store.InsertApproval(ctx, store.Approval{
		ID: apID, TenantID: actor.TenantID, ProjectID: project.ID, ApprovalType: "ACTION",
		Action: gateway.ActionStarWindMigrate, ResourceScope: scope, PayloadVersion: reqArt.Version,
		PayloadSHA256: reqArt.SHA256, ArtifactID: reqArt.ID, ApproverUserID: actor.UserID, Status: "GRANTED",
	}); err != nil {
		return StarWindMigrateExecuteResult{}, wrapStore(err)
	}
	gwRes, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolStarWindMigrate,
		ResourceIDs: []string{body.SourceVMID}, PayloadRef: reqArt.ID, PayloadSHA256: reqArt.SHA256,
		Arguments: reqArt.PayloadBytes,
	})
	if err != nil {
		return StarWindMigrateExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "starwind", Issue: "retry_failed"})
	}
	var migRes meastarwind.MigrateResult
	_ = json.Unmarshal(gwRes.Detail, &migRes)
	return o.recordStarWindMigrateOutcome(ctx, actor, project, vm, reqArt, approval.ID, migRes)
}

// RunHyperVVMReadiness evaluates BOOT, DISK, CONNECTIVITY, APPLICATION and records readiness-report.v1 + recovery-outcome.v1.
func (o *Orchestrator) RunHyperVVMReadiness(ctx context.Context, actor Actor, projectID, sourceVMID string, opts HyperVReadinessOptions) (ReadinessExecuteResult, error) {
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
	vm, err := findVM(vms, sourceVMID)
	if err != nil {
		return ReadinessExecuteResult{}, err
	}
	rec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, sourceVMID)
	migrateStatus := rec.Status
	migrateResultRef := ""
	var convertedDisks []string
	if arts, err := o.store.ListArtifacts(ctx, actor.TenantID, project.ID); err == nil {
		for _, a := range arts {
			if a.Kind != "starwind-migrate-result" {
				continue
			}
			var mr struct {
				SourceVMID     string   `json:"source_vm_id"`
				ConvertedDisks []string `json:"converted_disks"`
			}
			if json.Unmarshal(a.PayloadBytes, &mr) == nil && mr.SourceVMID == sourceVMID {
				migrateResultRef = a.ID
				convertedDisks = mr.ConvertedDisks
			}
		}
	}
	hasApp := true
	if opts.HasAppEvidence != nil {
		hasApp = *opts.HasAppEvidence
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolValidationHyperVEvaluate,
		ResourceIDs: []string{sourceVMID},
		Arguments: mustJSON(map[string]any{
			"source_vm_id":              sourceVMID,
			"target_hyperv_vm_id":       vm.TargetHyperVVMID,
			"migrate_status":            migrateStatus,
			"converted_disks":           convertedDisks,
			"has_app_evidence":          hasApp,
			"force_fail_checks":         opts.ForceFailChecks,
			"force_inconclusive_checks": opts.ForceInconcl,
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
		"project_vm_id":  vm.ID,
		"source_vm_id":   sourceVMID,
		"migration_path": pathVMwareToHyperV,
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
	diagID := ""
	if result != "READY" {
		diagPayload, _ := json.Marshal(map[string]any{
			"schema_version": "diagnosis-report.v1",
			"source_vm_id":   sourceVMID,
			"migration_path": pathVMwareToHyperV,
			"failed_stage":   "readiness",
			"classification": "OPERATOR_ACTION_REQUIRED",
			"summary":        "Hyper-V readiness returned " + result,
			"evidence_refs":  []string{art.ID},
		})
		if dArt, derr := o.store.InsertArtifact(ctx, store.WriteArtifact{
			TenantID: actor.TenantID, ProjectID: project.ID, Kind: "diagnosis-report",
			SchemaName: "diagnosis-report.v1", Payload: diagPayload, Origin: "ORCHESTRATOR",
		}); derr == nil {
			diagID = dArt.ID
		}
	}
	_ = o.store.UpdateVMReadiness(ctx, actor.TenantID, project.ID, sourceVMID, result, art.ID, diagID)
	if rec.ID != "" {
		rec.Readiness = result
		_ = o.store.UpsertMigrationRecord(ctx, rec)
	}
	_, _ = o.writeRecoveryOutcome(ctx, actor, project, vm, migrateResultRef, art.ID, result)
	if strings.EqualFold(result, "READY") {
		o.onVMCompleted(ctx, actor, project.ID, sourceVMID)
	}
	_ = o.maybeCompleteProject(ctx, actor, project.ID)
	return ReadinessExecuteResult{SourceVMID: sourceVMID, Result: result, ReportRef: art.ID}, nil
}

// GetVMRecoveryOutcome returns the latest immutable recovery-outcome.v1 for one VM.
func (o *Orchestrator) GetVMRecoveryOutcome(ctx context.Context, actor Actor, projectID, sourceVMID string) (RecoveryOutcomeView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return RecoveryOutcomeView{}, err
	}
	if err := requireRead(actor); err != nil {
		return RecoveryOutcomeView{}, err
	}
	rec, err := o.store.LatestRecoveryOutcome(ctx, actor.TenantID, projectID, sourceVMID)
	if err != nil {
		return RecoveryOutcomeView{}, wrapStore(err)
	}
	art, err := o.store.GetArtifact(ctx, actor.TenantID, projectID, rec.ArtifactID)
	if err != nil {
		return RecoveryOutcomeView{}, wrapStore(err)
	}
	var view RecoveryOutcomeView
	if err := json.Unmarshal(art.PayloadBytes, &view); err != nil {
		return RecoveryOutcomeView{}, errConflict("recovery-outcome artifact invalid")
	}
	view.ArtifactID = art.ID
	return view, nil
}

func (o *Orchestrator) writeRecoveryOutcome(
	ctx context.Context, actor Actor, project store.Project, vm store.VM,
	migrateResultRef, readinessReportRef, finalStatus string,
) (RecoveryOutcomeView, error) {
	diagRefs := []string{}
	retryRefs := []string{}
	if rec, err := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, vm.SourceVMID); err == nil {
		if attempts, err := o.store.ListMigrationAttempts(ctx, actor.TenantID, project.ID, rec.ID); err == nil {
			for _, a := range attempts {
				if a.DiagnosisArtifactID != "" {
					diagRefs = append(diagRefs, a.DiagnosisArtifactID)
				}
				if a.AttemptNo > 1 {
					retryRefs = append(retryRefs, a.ID)
				}
			}
		}
	}
	nowStr := o.now().UTC().Format(time.RFC3339)
	view := RecoveryOutcomeView{
		SchemaVersion:      "recovery-outcome.v1",
		ProjectVMID:        vm.ID,
		SourceVMID:         vm.SourceVMID,
		MigrateResultRef:   migrateResultRef,
		ReadinessReportRef: readinessReportRef,
		DiagnosisRefs:      diagRefs,
		RetryAttemptRefs:   retryRefs,
		FinalStatus:        finalStatus,
		RecordedAt:         nowStr,
	}
	payload, _ := json.Marshal(view)
	art, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "recovery-outcome",
		SchemaName: "recovery-outcome.v1", Payload: payload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return RecoveryOutcomeView{}, wrapStore(err)
	}
	_, err = o.store.InsertRecoveryOutcome(ctx, store.RecoveryOutcome{
		TenantID: actor.TenantID, ProjectID: project.ID, ProjectVMID: vm.ID,
		SourceVMID: vm.SourceVMID, ArtifactID: art.ID, FinalStatus: finalStatus,
	})
	if err != nil {
		return RecoveryOutcomeView{}, wrapStore(err)
	}
	_ = o.store.UpdateVMRecoveryOutcome(ctx, actor.TenantID, project.ID, vm.SourceVMID, art.ID)
	view.ArtifactID = art.ID
	_ = o.audit(ctx, o.store, actor, project.ID, "RECOVERY_OUTCOME_RECORDED", art.ID, finalStatus, checksum(art))
	return view, nil
}

func (o *Orchestrator) latestStarWindRequest(ctx context.Context, tenantID, projectID, sourceVMID string) (store.Artifact, error) {
	arts, err := o.store.ListArtifacts(ctx, tenantID, projectID)
	if err != nil {
		return store.Artifact{}, wrapStore(err)
	}
	var found *store.Artifact
	for i := range arts {
		a := arts[i]
		if a.Kind != "starwind-migrate-request" {
			continue
		}
		var req meastarwind.MigrateRequest
		if json.Unmarshal(a.PayloadBytes, &req) == nil && req.SourceVMID == sourceVMID {
			copyA := a
			found = &copyA
		}
	}
	if found == nil {
		return store.Artifact{}, errConflict("starwind-migrate-request artifact not found for VM", ErrorDetail{Field: "source_vm_id", Issue: "missing_migrate_request"})
	}
	return *found, nil
}
