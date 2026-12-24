package orchestrator

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/gateway"
	mearsync "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/rsync"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// RsyncStageRequest is used to create a pinned rsync-stage-request artifact.
type RsyncStageRequest struct {
	SourceVMID         string                 `json:"source_vm_id"`
	Stage              string                 `json:"stage"`
	ApplicationStopped bool                   `json:"application_stopped"`
	FinalDelta         bool                   `json:"final_delta"`
	Source             *mearsync.HostEndpoint `json:"source,omitempty"`
	Destination        *mearsync.HostEndpoint `json:"destination,omitempty"`
	WholeServer        *bool                  `json:"whole_server,omitempty"`
	Exclude            []string               `json:"exclude,omitempty"`
	ExtraMounts        []string               `json:"extra_mounts,omitempty"`
	BandwidthLimitKbps int                    `json:"rsync_bandwidth_limit_kbps,omitempty"`
	RecoveryEnabled    *bool                  `json:"recovery_enabled,omitempty"`
}

// RsyncStageArtifactView is returned after preparing a stage or lock-release request.
type RsyncStageArtifactView struct {
	ArtifactID string `json:"artifact_id"`
	SHA256     string `json:"sha256"`
	Version    int    `json:"version"`
	WorkloadID string `json:"workload_id,omitempty"`
}

// RsyncExecuteResult is returned after executing a gated Rsync stage.
type RsyncExecuteResult struct {
	Status        string   `json:"status"`
	Stage         string   `json:"stage"`
	WorkloadID    string   `json:"workload_id"`
	SourceVMID    string   `json:"source_vm_id"`
	ApprovalID    string   `json:"approval_id,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	DiagnosisRef  string   `json:"diagnosis_ref,omitempty"`
	CutoverDone   bool     `json:"cutover_done,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
	FailureReason string   `json:"failure_reason,omitempty"`
}

// RsyncConnectivityRequest specifies optional host:port overrides for TCP pre-flight.
type RsyncConnectivityRequest struct {
	Source      *mearsync.ConnectivityTarget `json:"source,omitempty"`
	Destination *mearsync.ConnectivityTarget `json:"destination,omitempty"`
}

// RsyncLockView decorates an Echo destination lock with project VM ownership.
type RsyncLockView struct {
	mearsync.LockRecord
	SourceVMID string `json:"source_vm_id,omitempty"`
	Mine       bool   `json:"mine"`
}

// RsyncReleaseLockRequest prepares a pinned rsync-release-lock-request artifact.
type RsyncReleaseLockRequest struct {
	Confirm string `json:"confirm"`
}

// RsyncReleaseLockResult is returned after executing an approved lock release.
type RsyncReleaseLockResult struct {
	WorkloadID  string                       `json:"workload_id"`
	SourceVMID  string                       `json:"source_vm_id"`
	Destination string                       `json:"destination"`
	ApprovalID  string                       `json:"approval_id,omitempty"`
	Result      mearsync.ReleaseLockResponse `json:"result"`
}

// ReadinessExecuteResult is returned after validation.
type ReadinessExecuteResult struct {
	SourceVMID string `json:"source_vm_id"`
	Result     string `json:"result"`
	ReportRef  string `json:"report_ref"`
}

type rsyncMeta struct {
	Source          *mearsync.HostEndpoint
	Destination     *mearsync.HostEndpoint
	SyncOptions     *mearsync.SyncOptions
	RecoveryEnabled bool
	Warnings        []string
	FailureReason   string
	ProgressPercent int
}

func loadSavedRsyncMeta(rec store.MigrationRecord) rsyncMeta {
	meta := rsyncMeta{
		RecoveryEnabled: true,
		FailureReason:   rec.RsyncFailureReason,
		ProgressPercent: rec.RsyncProgressPercent,
	}
	if rec.ID != "" {
		meta.RecoveryEnabled = rec.RsyncRecoveryEnabled
	}
	if len(rec.RsyncSource) > 2 {
		var ep mearsync.HostEndpoint
		if json.Unmarshal(rec.RsyncSource, &ep) == nil && (ep.IP != "" || ep.Path != "") {
			meta.Source = &ep
		}
	}
	if len(rec.RsyncDestination) > 2 {
		var ep mearsync.HostEndpoint
		if json.Unmarshal(rec.RsyncDestination, &ep) == nil && (ep.IP != "" || ep.Path != "") {
			meta.Destination = &ep
		}
	}
	if len(rec.RsyncSyncOptions) > 2 {
		var opts mearsync.SyncOptions
		if json.Unmarshal(rec.RsyncSyncOptions, &opts) == nil && (opts.Direction != "" || opts.WholeServer || len(opts.Exclude) > 0 || len(opts.ExtraMounts) > 0 || opts.RsyncBandwidthLimitKbps > 0) {
			meta.SyncOptions = &opts
		}
	}
	if len(rec.RsyncWarnings) > 2 {
		var w []string
		if json.Unmarshal(rec.RsyncWarnings, &w) == nil && len(w) > 0 {
			meta.Warnings = w
		}
	}
	return meta
}

// resolveRsyncConfig merges request overrides with saved migration_record config
// and enforces Echo v1.2 endpoint, whole-server, exclude, and extra_mounts rules.
func resolveRsyncConfig(req RsyncStageRequest, saved rsyncMeta, liveMode bool) (mearsync.HostEndpoint, mearsync.HostEndpoint, *mearsync.SyncOptions, bool, error) {
	wholeServer := false
	var excludes, extraMounts []string
	bw := 0
	if saved.SyncOptions != nil {
		wholeServer = saved.SyncOptions.WholeServer
		excludes = saved.SyncOptions.Exclude
		extraMounts = saved.SyncOptions.ExtraMounts
		bw = saved.SyncOptions.RsyncBandwidthLimitKbps
	}
	if req.WholeServer != nil {
		wholeServer = *req.WholeServer
	}
	if req.Exclude != nil {
		excludes = req.Exclude
	}
	if req.ExtraMounts != nil {
		extraMounts = req.ExtraMounts
	}
	if req.BandwidthLimitKbps > 0 {
		bw = req.BandwidthLimitKbps
	}
	recovery := saved.RecoveryEnabled
	if req.RecoveryEnabled != nil {
		recovery = *req.RecoveryEnabled
	}

	var src, dst mearsync.HostEndpoint
	hasEndpoints := req.Source != nil || req.Destination != nil || saved.Source != nil || saved.Destination != nil || liveMode
	if hasEndpoints {
		var rawSrc, rawDst mearsync.HostEndpoint
		var fbSrcIP, fbSrcUser, fbDstIP, fbDstUser string
		var fbSrcPort, fbDstPort int
		if saved.Source != nil {
			fbSrcIP, fbSrcUser, fbSrcPort = saved.Source.IP, saved.Source.User, saved.Source.Port
			rawSrc.Path = saved.Source.Path
		}
		if saved.Destination != nil {
			fbDstIP, fbDstUser, fbDstPort = saved.Destination.IP, saved.Destination.User, saved.Destination.Port
			rawDst.Path = saved.Destination.Path
		}
		if req.Source != nil {
			rawSrc = *req.Source
			if rawSrc.Path == "" && saved.Source != nil {
				rawSrc.Path = saved.Source.Path
			}
		}
		if req.Destination != nil {
			rawDst = *req.Destination
			if rawDst.Path == "" && saved.Destination != nil {
				rawDst.Path = saved.Destination.Path
			}
		}
		var err error
		src, err = mearsync.NormalizeEndpoint(rawSrc, fbSrcIP, fbSrcUser, fbSrcPort, wholeServer)
		if err != nil {
			return src, dst, nil, recovery, errValidation("source: " + err.Error())
		}
		dst, err = mearsync.NormalizeEndpoint(rawDst, fbDstIP, fbDstUser, fbDstPort, wholeServer)
		if err != nil {
			return src, dst, nil, recovery, errValidation("destination: " + err.Error())
		}
	}

	if err := mearsync.ValidateExcludes(excludes, src.Path, wholeServer); err != nil {
		return src, dst, nil, recovery, errValidation(err.Error())
	}
	if err := mearsync.ValidateExtraMounts(extraMounts, wholeServer); err != nil {
		return src, dst, nil, recovery, errValidation(err.Error())
	}
	syncOpts := mearsync.BuildSyncOptions(wholeServer, excludes, extraMounts, bw)
	return src, dst, syncOpts, recovery, nil
}

// PrepareRsyncStageRequest ensures a workload exists (creates if needed), validates
// Echo v1.2 endpoints & copy content, runs non-ACTION precheck when preparing
// initial-sync, and writes a pinned rsync-stage-request artifact.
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
	if !mearsync.KnownStage(req.Stage) {
		return RsyncStageArtifactView{}, errValidation("unknown rsync stage", ErrorDetail{Field: "stage", Issue: "invalid"})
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

	existingRec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, req.SourceVMID)
	savedMeta := loadSavedRsyncMeta(existingRec)
	liveMode := o.rsync != nil && o.rsync.Mode() == mearsync.ModeLive
	src, dst, syncOpts, recovery, err := resolveRsyncConfig(req, savedMeta, liveMode)
	if err != nil {
		return RsyncStageArtifactView{}, err
	}

	meta := rsyncMeta{
		SyncOptions:     syncOpts,
		RecoveryEnabled: recovery,
		Warnings:        savedMeta.Warnings,
		FailureReason:   savedMeta.FailureReason,
		ProgressPercent: savedMeta.ProgressPercent,
	}
	if src.IP != "" || src.Path != "" {
		meta.Source = &src
	}
	if dst.IP != "" || dst.Path != "" {
		meta.Destination = &dst
	}

	workloadID := vm.RsyncWorkloadID
	if workloadID == "" {
		wlRes, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
			TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
			AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartWorkload,
			ResourceIDs: []string{req.SourceVMID},
			Arguments:   mustJSON(map[string]any{"source_vm_id": req.SourceVMID, "target_vsi_id": target}),
		})
		if err != nil {
			return RsyncStageArtifactView{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "start_workload_failed"})
		}
		var wl mearsync.Workload
		_ = json.Unmarshal(wlRes.Detail, &wl)
		workloadID = wl.ID
		_ = o.persistRsyncState(ctx, actor, project.ID, req.SourceVMID, target, workloadID, "", mearsync.StatusPending, "RSYNC_READY", "HEALTHY", false, meta)
	}

	// Auto-run precheck when preparing initial-sync if not yet done.
	recStage := vm.RsyncStage
	if existingRec.ID != "" {
		recStage = existingRec.CurrentStage
	}
	if req.Stage == mearsync.StageInitialSync && recStage == "" {
		preArgs := map[string]any{
			"workload_id":      workloadID,
			"stage":            mearsync.StagePrecheck,
			"source":           src,
			"destination":      dst,
			"recovery_enabled": recovery,
			"sync_options":     syncOpts,
		}
		pre, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
			TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
			AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
			ResourceIDs: []string{req.SourceVMID},
			Arguments:   mustJSON(preArgs),
		})
		if err != nil {
			return RsyncStageArtifactView{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "precheck_failed"})
		}
		var sr mearsync.StageResult
		_ = json.Unmarshal(pre.Detail, &sr)
		if len(sr.Warnings) > 0 {
			meta.Warnings = sr.Warnings
		}
		_ = o.persistRsyncState(ctx, actor, project.ID, req.SourceVMID, target, workloadID, sr.Stage, sr.Status, "RSYNC_RUNNING", "HEALTHY", false, meta)
		recStage = mearsync.StagePrecheck
	}

	payloadMap := map[string]any{
		"schema_version":      "rsync-stage-request.v1",
		"source_vm_id":        req.SourceVMID,
		"target_vsi_id":       target,
		"workload_id":         workloadID,
		"stage":               req.Stage,
		"application_stopped": req.ApplicationStopped,
		"final_delta":         req.FinalDelta,
		"prior_stage":         recStage,
		"recovery_enabled":    recovery,
		"sync_options":        syncOpts,
	}
	if meta.Source != nil {
		payloadMap["source"] = meta.Source
	}
	if meta.Destination != nil {
		payloadMap["destination"] = meta.Destination
	}
	payload, err := json.Marshal(payloadMap)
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
		SourceVMID         string                 `json:"source_vm_id"`
		WorkloadID         string                 `json:"workload_id"`
		Stage              string                 `json:"stage"`
		ApplicationStopped bool                   `json:"application_stopped"`
		FinalDelta         bool                   `json:"final_delta"`
		TargetVSIID        string                 `json:"target_vsi_id"`
		Source             *mearsync.HostEndpoint `json:"source,omitempty"`
		Destination        *mearsync.HostEndpoint `json:"destination,omitempty"`
		RecoveryEnabled    *bool                  `json:"recovery_enabled,omitempty"`
		SyncOptions        *mearsync.SyncOptions  `json:"sync_options,omitempty"`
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

	existingRec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, body.SourceVMID)
	meta := loadSavedRsyncMeta(existingRec)
	if body.Source != nil {
		meta.Source = body.Source
	}
	if body.Destination != nil {
		meta.Destination = body.Destination
	}
	if body.SyncOptions != nil {
		meta.SyncOptions = body.SyncOptions
	}
	if body.RecoveryEnabled != nil {
		meta.RecoveryEnabled = *body.RecoveryEnabled
	}

	invokeArgs := map[string]any{
		"workload_id":         body.WorkloadID,
		"stage":               body.Stage,
		"application_stopped": body.ApplicationStopped,
		"final_delta":         body.FinalDelta,
		"action":              action,
		"recovery_enabled":    meta.RecoveryEnabled,
		"sync_options":        meta.SyncOptions,
	}
	if meta.Source != nil {
		invokeArgs["source"] = *meta.Source
	}
	if meta.Destination != nil {
		invokeArgs["destination"] = *meta.Destination
	}

	gwRes, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
		ResourceIDs: scope, PayloadRef: artifact.ID, PayloadSHA256: artifact.SHA256,
		Arguments: mustJSON(invokeArgs),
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
		"warnings":       stageRes.Warnings,
		"failure_reason": stageRes.FailureReason,
		"request_ref":    map[string]any{"artifact_id": artifact.ID, "sha256": artifact.SHA256},
	})
	resultArt, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "rsync-stage-result",
		SchemaName: "rsync-stage-result.v1", Payload: resultPayload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return RsyncExecuteResult{}, wrapStore(err)
	}

	if len(stageRes.Warnings) > 0 {
		meta.Warnings = stageRes.Warnings
	}
	meta.FailureReason = stageRes.FailureReason

	out := RsyncExecuteResult{
		Status: stageRes.Status, Stage: stageRes.Stage, WorkloadID: body.WorkloadID,
		SourceVMID: body.SourceVMID, ApprovalID: gwRes.InvocationID, Mode: stageRes.Mode,
		CutoverDone:   body.FinalDelta && stageRes.Status == mearsync.StatusSucceeded,
		Warnings:      stageRes.Warnings,
		FailureReason: stageRes.FailureReason,
	}

	lifecycle := "RSYNC_RUNNING"
	mon := "HEALTHY"
	cutover := body.FinalDelta && stageRes.Status == mearsync.StatusSucceeded
	if stageRes.Status == mearsync.StatusFailed {
		lifecycle = "RSYNC_FAILED"
		mon = "DEGRADED"
		summary := stageRes.FailureReason
		if summary == "" {
			summary = stageRes.Message
		}
		if summary == "" {
			summary = "injected or echo stage failure"
		}
		diagRef, _ := o.writeDiagnosis(ctx, actor, project.ID, body.SourceVMID, body.WorkloadID, stageRes.Stage, summary)
		out.DiagnosisRef = diagRef
		_ = o.store.UpdateVMReadiness(ctx, actor.TenantID, project.ID, body.SourceVMID, "", "", diagRef)
		o.recordVMFailureException(ctx, actor.TenantID, project.ID, vm.WaveID, body.SourceVMID, "rsync_"+stageRes.Stage, summary, []string{diagRef, resultArt.ID})
	}
	_ = o.persistRsyncState(ctx, actor, project.ID, body.SourceVMID, target, body.WorkloadID, stageRes.Stage, stageRes.Status, lifecycle, mon, cutover, meta)

	rec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, body.SourceVMID)
	if rec.ID != "" {
		n, _ := o.store.NextMigrationAttemptNo(ctx, rec.ID, stageRes.Stage)
		_ = o.store.InsertMigrationAttempt(ctx, store.MigrationAttempt{
			TenantID: actor.TenantID, ProjectID: project.ID, MigrationRecordID: rec.ID,
			AttemptNo: n, Stage: stageRes.Stage, Action: action, Status: stageRes.Status,
			PayloadSHA256: artifact.SHA256, RequestArtifactID: artifact.ID, ResultArtifactID: resultArt.ID,
			DiagnosisArtifactID: out.DiagnosisRef, ErrorMessage: stageRes.FailureReason,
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
		// Auto postcheck + report after successful cutover (carrying endpoints + sync_options).
		for _, stg := range []string{mearsync.StagePostcheck, mearsync.StageReport} {
			postArgs := map[string]any{
				"workload_id":      body.WorkloadID,
				"stage":            stg,
				"recovery_enabled": meta.RecoveryEnabled,
				"sync_options":     meta.SyncOptions,
			}
			if meta.Source != nil {
				postArgs["source"] = *meta.Source
			}
			if meta.Destination != nil {
				postArgs["destination"] = *meta.Destination
			}
			pr, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
				TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
				AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
				ResourceIDs: scope,
				Arguments:   mustJSON(postArgs),
			})
			if err != nil {
				return out, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "post_cutover_failed"})
			}
			var sr mearsync.StageResult
			_ = json.Unmarshal(pr.Detail, &sr)
			_ = o.persistRsyncState(ctx, actor, project.ID, body.SourceVMID, target, body.WorkloadID, sr.Stage, sr.Status, "RSYNC_RUNNING", "HEALTHY", true, meta)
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

	existingRec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, body.SourceVMID)
	meta := loadSavedRsyncMeta(existingRec)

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
	retryArgs := map[string]any{
		"workload_id":      body.WorkloadID,
		"stage":            body.Stage,
		"action":           stageAction,
		"recovery_enabled": meta.RecoveryEnabled,
		"sync_options":     meta.SyncOptions,
	}
	if meta.Source != nil {
		retryArgs["source"] = *meta.Source
	}
	if meta.Destination != nil {
		retryArgs["destination"] = *meta.Destination
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStartStage,
		ResourceIDs: []string{body.SourceVMID}, PayloadRef: prep.ArtifactID, PayloadSHA256: prep.SHA256,
		Arguments: mustJSON(retryArgs),
	})
	if err != nil {
		return RsyncExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "retry_failed"})
	}
	var stageRes mearsync.StageResult
	_ = json.Unmarshal(res.Detail, &stageRes)
	meta.FailureReason = stageRes.FailureReason
	_ = o.persistRsyncState(ctx, actor, project.ID, body.SourceVMID, target, body.WorkloadID, stageRes.Stage, stageRes.Status, "RSYNC_RUNNING", "HEALTHY", false, meta)
	return RsyncExecuteResult{
		Status: stageRes.Status, Stage: stageRes.Stage, WorkloadID: body.WorkloadID,
		SourceVMID: body.SourceVMID, ApprovalID: approval.ID, Mode: stageRes.Mode,
		Warnings: stageRes.Warnings, FailureReason: stageRes.FailureReason,
	}, nil
}

// CheckVMRsyncConnectivity runs a read-only TCP SSH-port pre-flight check for a VM.
func (o *Orchestrator) CheckVMRsyncConnectivity(ctx context.Context, actor Actor, projectID, sourceVMID string, req RsyncConnectivityRequest) (map[string]mearsync.ConnectivityResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	if _, err := findVM(vms, sourceVMID); err != nil {
		return nil, err
	}
	rec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, sourceVMID)
	meta := loadSavedRsyncMeta(rec)

	var src, dst mearsync.ConnectivityTarget
	if meta.Source != nil {
		src = mearsync.ConnectivityTarget{IP: meta.Source.IP, Port: meta.Source.Port}
	}
	if meta.Destination != nil {
		dst = mearsync.ConnectivityTarget{IP: meta.Destination.IP, Port: meta.Destination.Port}
	}
	if req.Source != nil {
		src = *req.Source
	}
	if req.Destination != nil {
		dst = *req.Destination
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncConnectivity,
		ResourceIDs: []string{sourceVMID},
		Arguments:   mustJSON(map[string]any{"source": src, "destination": dst}),
	})
	if err != nil {
		return nil, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "connectivity_failed"})
	}
	var out map[string]mearsync.ConnectivityResult
	_ = json.Unmarshal(res.Detail, &out)
	return out, nil
}

// GetVMRsyncStageReport fetches GET /migrations/{id}/stages/{stage} via Tool Gateway.
func (o *Orchestrator) GetVMRsyncStageReport(ctx context.Context, actor Actor, projectID, sourceVMID, stage string) (map[string]any, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	if !mearsync.KnownStage(stage) {
		return nil, errValidation("unknown rsync stage")
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	vm, err := findVM(vms, sourceVMID)
	if err != nil {
		return nil, err
	}
	if vm.RsyncWorkloadID == "" {
		return nil, errConflict("vm has no rsync workload yet")
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStageReport,
		ResourceIDs: []string{sourceVMID},
		Arguments:   mustJSON(map[string]any{"workload_id": vm.RsyncWorkloadID, "stage": stage}),
	})
	if err != nil {
		return nil, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "stage_report_failed"})
	}
	var out map[string]any
	_ = json.Unmarshal(res.Detail, &out)
	return out, nil
}

// GetVMRsyncStageEvents fetches incremental Echo stage events via Tool Gateway.
func (o *Orchestrator) GetVMRsyncStageEvents(ctx context.Context, actor Actor, projectID, sourceVMID, stage string, since int64, limit int) (mearsync.StageEventsResponse, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return mearsync.StageEventsResponse{}, err
	}
	if err := requireRead(actor); err != nil {
		return mearsync.StageEventsResponse{}, err
	}
	if !mearsync.KnownStage(stage) {
		return mearsync.StageEventsResponse{}, errValidation("unknown rsync stage")
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return mearsync.StageEventsResponse{}, err
	}
	vm, err := findVM(vms, sourceVMID)
	if err != nil {
		return mearsync.StageEventsResponse{}, err
	}
	if vm.RsyncWorkloadID == "" {
		return mearsync.StageEventsResponse{}, errConflict("vm has no rsync workload yet")
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncEvents,
		ResourceIDs: []string{sourceVMID},
		Arguments:   mustJSON(map[string]any{"workload_id": vm.RsyncWorkloadID, "stage": stage, "since": since, "limit": limit}),
	})
	if err != nil {
		return mearsync.StageEventsResponse{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "stage_events_failed"})
	}
	var out mearsync.StageEventsResponse
	_ = json.Unmarshal(res.Detail, &out)
	return out, nil
}

// ListRsyncLocks returns Echo's held destination locks annotated with project VM ownership.
func (o *Orchestrator) ListRsyncLocks(ctx context.Context, actor Actor, projectID string) ([]RsyncLockView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncLocks,
	})
	if err != nil {
		return nil, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: "locks_failed"})
	}
	var raw struct {
		Locks []mearsync.LockRecord `json:"locks"`
	}
	_ = json.Unmarshal(res.Detail, &raw)
	byWorkload := map[string]string{}
	for _, vm := range vms {
		if vm.RsyncWorkloadID != "" {
			byWorkload[vm.RsyncWorkloadID] = vm.SourceVMID
		}
	}
	out := make([]RsyncLockView, 0, len(raw.Locks))
	for _, lock := range raw.Locks {
		view := RsyncLockView{LockRecord: lock}
		if srcID, ok := byWorkload[strings.TrimSpace(lock.MigrationID)]; ok {
			view.SourceVMID = srcID
			view.Mine = true
		}
		out = append(out, view)
	}
	return out, nil
}

// PrepareRsyncReleaseLock writes a pinned rsync-release-lock-request artifact for
// ACTION approval. The destination host is always derived from the VM's stored
// endpoint (or TargetVSIID in mock mode), never arbitrary caller input.
func (o *Orchestrator) PrepareRsyncReleaseLock(ctx context.Context, actor Actor, projectID, sourceVMID, confirm string) (RsyncStageArtifactView, error) {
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
	if strings.TrimSpace(confirm) != mearsync.RemoteWritersStopped {
		return RsyncStageArtifactView{}, errValidation("releasing a destination lock requires confirm " + mearsync.RemoteWritersStopped)
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return RsyncStageArtifactView{}, err
	}
	vm, err := findVM(vms, sourceVMID)
	if err != nil {
		return RsyncStageArtifactView{}, err
	}
	if vm.RsyncWorkloadID == "" {
		return RsyncStageArtifactView{}, errConflict("vm has no rsync workload")
	}
	rec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, sourceVMID)
	meta := loadSavedRsyncMeta(rec)
	destHost := ""
	if meta.Destination != nil {
		destHost = strings.TrimSpace(meta.Destination.IP)
	}
	if destHost == "" && vm.TargetVSIID != nil {
		destHost = strings.TrimSpace(*vm.TargetVSIID)
	}
	if destHost == "" {
		return RsyncStageArtifactView{}, errConflict("vm has no saved destination address")
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": "rsync-release-lock-request.v1",
		"source_vm_id":   sourceVMID,
		"workload_id":    vm.RsyncWorkloadID,
		"dest_host":      destHost,
		"confirm":        mearsync.RemoteWritersStopped,
	})
	if err != nil {
		return RsyncStageArtifactView{}, err
	}
	art, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "rsync-release-lock-request",
		SchemaName: "rsync-release-lock-request.v1", Payload: payload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return RsyncStageArtifactView{}, wrapStore(err)
	}
	return RsyncStageArtifactView{ArtifactID: art.ID, SHA256: art.SHA256, Version: art.Version, WorkloadID: vm.RsyncWorkloadID}, nil
}

// ExecuteRsyncReleaseLock releases a held destination lock after ACTION approval.
func (o *Orchestrator) ExecuteRsyncReleaseLock(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (RsyncReleaseLockResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return RsyncReleaseLockResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return RsyncReleaseLockResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return RsyncReleaseLockResult{}, err
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return RsyncReleaseLockResult{}, err
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return RsyncReleaseLockResult{}, wrapStore(err)
	}
	if !strings.EqualFold(artifact.SHA256, req.PayloadSHA256) {
		return RsyncReleaseLockResult{}, errConflict("execute must pin the exact sha256", ErrorDetail{Field: "payload_sha256", Issue: "pin_mismatch"})
	}
	var body struct {
		SourceVMID string `json:"source_vm_id"`
		WorkloadID string `json:"workload_id"`
		DestHost   string `json:"dest_host"`
		Confirm    string `json:"confirm"`
	}
	if err := json.Unmarshal(artifact.PayloadBytes, &body); err != nil {
		return RsyncReleaseLockResult{}, errConflict("rsync-release-lock-request artifact is invalid")
	}
	scope := req.ResourceScope
	if len(scope) == 0 {
		scope = []string{body.SourceVMID}
	}
	gwRes, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncReleaseLock,
		ResourceIDs: scope, PayloadRef: artifact.ID, PayloadSHA256: artifact.SHA256,
		Arguments: mustJSON(map[string]any{
			"workload_id": body.WorkloadID,
			"dest_host":   body.DestHost,
			"confirm":     body.Confirm,
		}),
	})
	if err != nil {
		code := gwRes.ErrorCode
		if code == "approval_required" || code == "scope_mismatch" {
			return RsyncReleaseLockResult{}, errConflict(err.Error(), ErrorDetail{Field: "approval", Issue: code})
		}
		return RsyncReleaseLockResult{}, errConflict(err.Error(), ErrorDetail{Field: "rsync", Issue: code})
	}
	var releaseRes mearsync.ReleaseLockResponse
	_ = json.Unmarshal(gwRes.Detail, &releaseRes)
	_ = o.audit(ctx, o.store, actor, project.ID, "RSYNC_LOCK_RELEASED", artifact.ID, body.DestHost, checksum(artifact))
	return RsyncReleaseLockResult{
		WorkloadID: body.WorkloadID, SourceVMID: body.SourceVMID, Destination: body.DestHost,
		ApprovalID: gwRes.InvocationID, Result: releaseRes,
	}, nil
}

// StartRsyncReconciler polls open Rsync workloads every 60 seconds so finished
// or failed live Echo migrations close their records even when nobody is polling.
func (o *Orchestrator) StartRsyncReconciler(ctx context.Context) {
	if o == nil || o.store == nil || o.gateway == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			o.ReconcileRsyncOnce(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// ReconcileRsyncOnce checks every open Rsync migration record against Echo and
// persists terminal outcomes (SUCCEEDED, FAILED, CANCELLED).
func (o *Orchestrator) ReconcileRsyncOnce(ctx context.Context) {
	if o == nil || o.store == nil || o.gateway == nil {
		return
	}
	recs, err := o.store.ListOpenRsyncMigrationRecords(ctx)
	if err != nil {
		return
	}
	for _, rec := range recs {
		if ctx.Err() != nil {
			return
		}
		pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		res, err := o.gateway.Invoke(pollCtx, gateway.ToolRequest{
			TenantID: rec.TenantID, ProjectID: rec.ProjectID, ExecutionID: uuid.NewString(),
			AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncStatus,
			ResourceIDs: []string{rec.SourceVMID},
			Arguments:   mustJSON(map[string]any{"workload_id": rec.RsyncWorkloadID}),
		})
		cancel()
		if err != nil {
			continue
		}
		var poll mearsync.PollResult
		if json.Unmarshal(res.Detail, &poll) != nil {
			continue
		}
		if poll.Status != mearsync.StatusSucceeded && poll.Status != mearsync.StatusFailed && poll.Status != mearsync.StatusCancelled {
			continue
		}
		lifecycle := "RSYNC_RUNNING"
		if poll.Status == mearsync.StatusFailed {
			lifecycle = "RSYNC_FAILED"
		} else if poll.Status == mearsync.StatusCancelled {
			lifecycle = "STOPPED"
		}
		actor := Actor{TenantID: rec.TenantID, UserID: "system-reconciler"}
		meta := loadSavedRsyncMeta(rec)
		meta.FailureReason = poll.FailureReason
		meta.ProgressPercent = poll.ProgressPercent
		_ = o.persistRsyncState(ctx, actor, rec.ProjectID, rec.SourceVMID, rec.TargetVSIID, rec.RsyncWorkloadID, poll.Stage, poll.Status, lifecycle, poll.MonitoringStatus, rec.RsyncCutoverConfirmed, meta)
		raw, _ := json.Marshal(poll)
		_ = o.store.InsertMigrationObservation(ctx, rec.TenantID, rec.ProjectID, rec.ID, poll.Status, poll.MonitoringStatus, poll.Stage, raw, false)
	}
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
		Arguments:   mustJSON(map[string]any{"workload_id": vm.RsyncWorkloadID}),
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
	rec, _ := o.store.GetMigrationRecord(ctx, actor.TenantID, project.ID, sourceVMID)
	meta := loadSavedRsyncMeta(rec)
	meta.FailureReason = poll.FailureReason
	meta.ProgressPercent = poll.ProgressPercent
	_ = o.persistRsyncState(ctx, actor, project.ID, sourceVMID, target, vm.RsyncWorkloadID, poll.Stage, poll.Status, "", poll.MonitoringStatus, vm.RsyncCutoverConfirmed, meta)
	if rec.ID != "" {
		raw, _ := json.Marshal(poll)
		_ = o.store.InsertMigrationObservation(ctx, actor.TenantID, project.ID, rec.ID, poll.Status, poll.MonitoringStatus, poll.Stage, raw, false)
	}
	vms2, _ := o.store.ListVMs(ctx, actor.TenantID, project.ID)
	vm2, _ := findVM(vms2, sourceVMID)
	return vmView(vm2), nil
}

func (o *Orchestrator) persistRsyncState(ctx context.Context, actor Actor, projectID, sourceVMID, target, workloadID, stage, status, lifecycle, monitoring string, cutover bool, meta rsyncMeta) error {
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
	var srcRaw, dstRaw, optsRaw, warnRaw json.RawMessage
	if meta.Source != nil {
		srcRaw = mustJSON(meta.Source)
	}
	if meta.Destination != nil {
		dstRaw = mustJSON(meta.Destination)
	}
	if meta.SyncOptions != nil {
		optsRaw = mustJSON(meta.SyncOptions)
	}
	if len(meta.Warnings) > 0 {
		warnRaw = mustJSON(meta.Warnings)
	}
	return o.store.UpsertMigrationRecord(ctx, store.MigrationRecord{
		TenantID: actor.TenantID, ProjectID: projectID, SourceVMID: sourceVMID, TargetVSIID: target,
		RsyncWorkloadID: workloadID, CurrentStage: stage, Status: status,
		RsyncCutoverConfirmed: cutover, MonitoringStatus: monitoring, Readiness: ready,
		RsyncSource: srcRaw, RsyncDestination: dstRaw, RsyncSyncOptions: optsRaw,
		RsyncRecoveryEnabled: meta.RecoveryEnabled, RsyncWarnings: warnRaw,
		RsyncFailureReason: meta.FailureReason, RsyncProgressPercent: meta.ProgressPercent,
	})
}

func (o *Orchestrator) writeDiagnosis(ctx context.Context, actor Actor, projectID, sourceVMID, workloadID, stage, summary string) (string, error) {
	recommended := []string{"operator_approved_retry"}
	if strings.Contains(summary, "Destination lock: kept") {
		recommended = []string{"verify_remote_writers_stopped", "rsync_release_lock", "operator_approved_retry"}
	}
	payload, _ := json.Marshal(map[string]any{
		"schema_version":        "diagnosis-report.v1",
		"source_vm_id":          sourceVMID,
		"workload_id":           workloadID,
		"failed_stage":          stage,
		"failure_summary":       summary,
		"classification":        "RETRY_CANDIDATE",
		"recommended_actions":   recommended,
		"root_cause_confidence": 0.5,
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
