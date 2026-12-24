// Package gateway is the Tool Gateway boundary for protected Terraform / Rsync / validation tools.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	mearsync "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/rsync"
	meastarwind "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/starwind"
	meatf "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/terraform"
	meaval "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/validation"
)

const (
	ToolTerraformPlan               = "terraform.plan"
	ToolTerraformApply              = "terraform.apply"
	ActionTerraformApply            = "terraform_apply"
	ActionTerraformApplyLandingZone = "terraform_apply_landing_zone"
	ActionTerraformApplyWaveVSIs    = "terraform_apply_wave_vsis"

	ToolRsyncHealth        = "rsync.health"
	ToolRsyncStartWorkload = "rsync.start_workload"
	ToolRsyncStartStage    = "rsync.start_stage"
	ToolRsyncStatus        = "rsync.status"
	ToolRsyncEvents        = "rsync.events"
	ToolRsyncStageReport   = "rsync.stage_report"
	ToolRsyncLocks         = "rsync.locks"
	ToolRsyncReleaseLock   = "rsync.release_lock"
	ToolRsyncConnectivity  = "rsync.connectivity"
	ToolRsyncAction        = "rsync.action"

	ActionRsyncInitialSync = "rsync_initial_sync"
	ActionRsyncDeltaSync   = "rsync_delta_sync"
	ActionRsyncFinalDelta  = "rsync_final_delta"
	ActionRsyncReleaseLock = "rsync_release_lock"
	ActionStarWindMigrate  = "starwind_migrate"
	ActionRetry            = "retry"

	ToolStarWindPrecheck = "starwind.precheck"
	ToolStarWindMigrate  = "starwind.migrate"

	ToolValidationBoot           = "validation.boot"
	ToolValidationDisk           = "validation.disk"
	ToolValidationConnectivity   = "validation.connectivity"
	ToolValidationService        = "validation.service"
	ToolValidationApplication    = "validation.application"
	ToolValidationEvaluate       = "validation.evaluate"
	ToolValidationHyperVEvaluate = "validation.hyperv.evaluate"
)

// ToolRequest is the design ToolRequest surface (no credentials).
type ToolRequest struct {
	TenantID      string
	ProjectID     string
	ExecutionID   string
	AgentID       string
	ToolName      string
	ResourceIDs   []string
	PayloadRef    string
	PayloadSHA256 string
	Arguments     json.RawMessage
}

// ToolResult is returned to callers without secrets.
type ToolResult struct {
	InvocationID string
	Status       string
	ResultRef    string
	ErrorCode    string
	Detail       json.RawMessage
}

// ApprovalRecord is the gateway's view of an ACTION approval.
type ApprovalRecord struct {
	ID            string
	Action        string
	ArtifactID    string
	PayloadSHA256 string
	ResourceScope []string
	Status        string
}

// Approvals looks up and consumes ACTION approvals.
type Approvals interface {
	FindGrantedAction(ctx context.Context, tenantID, projectID, action, artifactID, sha256 string) (ApprovalRecord, error)
	ConsumeAction(ctx context.Context, tenantID, approvalID string) error
}

// Gateway enforces approval before mutating tools.
type Gateway struct {
	engine     *meatf.Engine
	rsync      *mearsync.Engine
	starwind   *meastarwind.Engine
	validation *meaval.Runner
	approvals  Approvals
}

// New constructs a gateway with Terraform only (backward compatible).
func New(engine *meatf.Engine, approvals Approvals) *Gateway {
	return NewWithRsync(engine, mearsync.NewEngine(mearsync.Config{}), meaval.New(), approvals)
}

// NewWithRsync constructs a full MEA gateway (including StarWind V2V).
func NewWithRsync(engine *meatf.Engine, rsyncEng *mearsync.Engine, val *meaval.Runner, approvals Approvals) *Gateway {
	if rsyncEng == nil {
		rsyncEng = mearsync.NewEngine(mearsync.Config{})
	}
	if val == nil {
		val = meaval.New()
	}
	return &Gateway{
		engine:     engine,
		rsync:      rsyncEng,
		starwind:   meastarwind.NewEngine(meastarwind.Config{}),
		validation: val,
		approvals:  approvals,
	}
}

// StarWindEngine exposes the StarWind engine for orchestrator helpers/tests.
func (g *Gateway) StarWindEngine() *meastarwind.Engine {
	if g == nil {
		return nil
	}
	return g.starwind
}

// RsyncEngine exposes the rsync engine for orchestrator helpers/tests.
func (g *Gateway) RsyncEngine() *mearsync.Engine {
	if g == nil {
		return nil
	}
	return g.rsync
}

// Invoke routes terraform / rsync / validation tools.
func (g *Gateway) Invoke(ctx context.Context, req ToolRequest) (ToolResult, error) {
	if g == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "gateway_unavailable"}, errors.New("gateway unavailable")
	}
	switch req.ToolName {
	case ToolTerraformPlan:
		return g.plan(ctx, req)
	case ToolTerraformApply:
		return g.apply(ctx, req)
	case ToolRsyncHealth:
		return g.rsyncHealth(ctx)
	case ToolRsyncStartWorkload:
		return g.rsyncStartWorkload(ctx, req)
	case ToolRsyncStartStage:
		return g.rsyncStartStage(ctx, req)
	case ToolRsyncStatus:
		return g.rsyncStatus(ctx, req)
	case ToolRsyncEvents:
		return g.rsyncEvents(ctx, req)
	case ToolRsyncStageReport:
		return g.rsyncStageReport(ctx, req)
	case ToolRsyncLocks:
		return g.rsyncLocks(ctx)
	case ToolRsyncReleaseLock:
		return g.rsyncReleaseLock(ctx, req)
	case ToolRsyncConnectivity:
		return g.rsyncConnectivity(ctx, req)
	case ToolRsyncAction:
		return g.rsyncAction(ctx, req)
	case ToolStarWindPrecheck:
		return g.starwindPrecheck(ctx, req)
	case ToolStarWindMigrate:
		return g.starwindMigrate(ctx, req)
	case ToolValidationBoot, ToolValidationConnectivity, ToolValidationService, ToolValidationApplication, ToolValidationEvaluate:
		return g.validationEvaluate(ctx, req)
	case ToolValidationDisk, ToolValidationHyperVEvaluate:
		return g.validationHyperVEvaluate(ctx, req)
	default:
		return ToolResult{Status: "FAILED", ErrorCode: "unknown_tool"}, errors.New("unknown tool")
	}
}

type planArgs struct {
	Region      string   `json:"region"`
	Zone        string   `json:"zone"`
	Prefix      string   `json:"prefix"`
	Scope       string   `json:"scope,omitempty"`
	SourceVMIDs []string `json:"source_vm_ids"`
}

func (g *Gateway) plan(ctx context.Context, req ToolRequest) (ToolResult, error) {
	if g.engine == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "gateway_unavailable"}, errors.New("terraform engine unavailable")
	}
	var args planArgs
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
		}
	}
	if len(args.SourceVMIDs) == 0 && args.Scope != "landing_zone" {
		args.SourceVMIDs = req.ResourceIDs
	}
	result, err := g.engine.Plan(ctx, meatf.PlanInput{
		TenantID: req.TenantID, ProjectID: req.ProjectID, ExecutionID: req.ExecutionID,
		Region: args.Region, Zone: args.Zone, Prefix: args.Prefix, Scope: args.Scope, SourceVMIDs: args.SourceVMIDs,
	})
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "plan_failed"}, err
	}
	detail, _ := json.Marshal(map[string]any{
		"plan_sha256": result.PlanSHA256, "work_dir": result.WorkDir,
		"summary": result.Summary, "resource_list": result.ResourceList, "mode": result.Mode,
		"tfvars": result.TfvarsContent, "scope": args.Scope,
	})
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type applyArgs struct {
	WorkDir     string   `json:"work_dir"`
	Action      string   `json:"action,omitempty"`
	Scope       string   `json:"scope,omitempty"`
	SourceVMIDs []string `json:"source_vm_ids"`
}

func (g *Gateway) apply(ctx context.Context, req ToolRequest) (ToolResult, error) {
	if g.engine == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "gateway_unavailable"}, errors.New("terraform engine unavailable")
	}
	if g.approvals == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("approval store required")
	}
	if strings.TrimSpace(req.PayloadRef) == "" || strings.TrimSpace(req.PayloadSHA256) == "" {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("payload pin required")
	}
	var args applyArgs
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
		}
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		action = ActionTerraformApply
	}
	approval, err := g.approvals.FindGrantedAction(ctx, req.TenantID, req.ProjectID, action, req.PayloadRef, req.PayloadSHA256)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, err
	}
	if action != ActionTerraformApplyLandingZone && !scopeCovers(approval.ResourceScope, req.ResourceIDs) {
		return ToolResult{Status: "FAILED", ErrorCode: "scope_mismatch"}, errors.New("resource scope mismatch")
	}
	vms := args.SourceVMIDs
	if len(vms) == 0 && args.Scope != "landing_zone" {
		vms = req.ResourceIDs
	}
	applied, err := g.engine.ApplyScoped(ctx, args.WorkDir, args.Scope, vms)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "apply_failed"}, err
	}
	if err := g.approvals.ConsumeAction(ctx, req.TenantID, approval.ID); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "consume_failed"}, err
	}
	detail, _ := json.Marshal(applied)
	return ToolResult{
		InvocationID: approval.ID, Status: "SUCCEEDED", ResultRef: req.PayloadRef, Detail: detail,
	}, nil
}

func (g *Gateway) rsyncHealth(ctx context.Context) (ToolResult, error) {
	if err := g.rsync.Health(ctx); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_unhealthy"}, err
	}
	detail, _ := json.Marshal(map[string]any{"ok": true, "mode": g.rsync.Mode()})
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type startWorkloadArgs struct {
	SourceVMID  string `json:"source_vm_id"`
	TargetVSIID string `json:"target_vsi_id"`
}

func (g *Gateway) rsyncStartWorkload(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args startWorkloadArgs
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
		}
	}
	if args.SourceVMID == "" && len(req.ResourceIDs) > 0 {
		args.SourceVMID = req.ResourceIDs[0]
	}
	wl, err := g.rsync.StartWorkload(ctx, args.SourceVMID, args.TargetVSIID)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_start_workload_failed"}, err
	}
	detail, _ := json.Marshal(wl)
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type startStageArgs struct {
	WorkloadID         string                `json:"workload_id"`
	Stage              string                `json:"stage"`
	ApplicationStopped bool                  `json:"application_stopped"`
	FinalDelta         bool                  `json:"final_delta"`
	Action             string                `json:"action"` // expected ACTION name for mutating stages
	Source             mearsync.HostEndpoint `json:"source,omitempty"`
	Destination        mearsync.HostEndpoint `json:"destination,omitempty"`
	RecoveryEnabled    *bool                 `json:"recovery_enabled,omitempty"`
	SyncOptions        *mearsync.SyncOptions `json:"sync_options,omitempty"`
}

func (g *Gateway) rsyncStartStage(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args startStageArgs
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
		}
	}
	needsAction := mearsync.StageRequiresAction(args.Stage, args.FinalDelta)
	var approvalID string
	if needsAction {
		if g.approvals == nil {
			return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("approval store required")
		}
		action := args.Action
		if action == "" {
			action = mearsync.ActionForStage(args.Stage, args.FinalDelta)
		}
		if strings.TrimSpace(req.PayloadRef) == "" || strings.TrimSpace(req.PayloadSHA256) == "" {
			return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("payload pin required")
		}
		approval, err := g.approvals.FindGrantedAction(ctx, req.TenantID, req.ProjectID, action, req.PayloadRef, req.PayloadSHA256)
		if err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, err
		}
		if !scopeCovers(approval.ResourceScope, req.ResourceIDs) {
			return ToolResult{Status: "FAILED", ErrorCode: "scope_mismatch"}, errors.New("resource scope mismatch")
		}
		approvalID = approval.ID
	}
	res, err := g.rsync.StartStage(ctx, mearsync.StartStageInput{
		WorkloadID: args.WorkloadID, Stage: args.Stage,
		ApplicationStopped: args.ApplicationStopped, FinalDelta: args.FinalDelta,
		Source: args.Source, Destination: args.Destination,
		RecoveryEnabled: args.RecoveryEnabled, SyncOptions: args.SyncOptions,
	})
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_start_stage_failed"}, err
	}
	if needsAction && approvalID != "" {
		if err := g.approvals.ConsumeAction(ctx, req.TenantID, approvalID); err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "consume_failed"}, err
		}
	}
	detail, _ := json.Marshal(res)
	return ToolResult{InvocationID: approvalID, Status: "SUCCEEDED", ResultRef: req.PayloadRef, Detail: detail}, nil
}

type statusArgs struct {
	WorkloadID string `json:"workload_id"`
}

func (g *Gateway) rsyncStatus(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args statusArgs
	_ = json.Unmarshal(req.Arguments, &args)
	poll, err := g.rsync.Status(ctx, args.WorkloadID)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_status_failed"}, err
	}
	detail, _ := json.Marshal(poll)
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type stageEventsArgs struct {
	WorkloadID string `json:"workload_id"`
	Stage      string `json:"stage"`
	Since      int64  `json:"since"`
	Limit      int    `json:"limit"`
}

func (g *Gateway) rsyncEvents(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args stageEventsArgs
	_ = json.Unmarshal(req.Arguments, &args)
	if strings.TrimSpace(args.Stage) != "" {
		ev, err := g.rsync.StageEvents(ctx, args.WorkloadID, args.Stage, args.Since, args.Limit)
		if err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "rsync_events_failed"}, err
		}
		detail, _ := json.Marshal(ev)
		return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
	}
	ev, err := g.rsync.Events(ctx, args.WorkloadID)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_events_failed"}, err
	}
	detail, _ := json.Marshal(map[string]any{"events": ev})
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type stageReportArgs struct {
	WorkloadID string `json:"workload_id"`
	Stage      string `json:"stage"`
}

func (g *Gateway) rsyncStageReport(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args stageReportArgs
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
	}
	report, err := g.rsync.StageReport(ctx, args.WorkloadID, args.Stage)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_stage_report_failed"}, err
	}
	detail, _ := json.Marshal(map[string]any{
		"workload_id": args.WorkloadID,
		"stage":       args.Stage,
		"report":      report,
	})
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

func (g *Gateway) rsyncLocks(ctx context.Context) (ToolResult, error) {
	locks, err := g.rsync.Locks(ctx)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_locks_failed"}, err
	}
	detail, _ := json.Marshal(map[string]any{"locks": locks})
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type releaseLockArgs struct {
	WorkloadID string `json:"workload_id"`
	DestHost   string `json:"dest_host"`
	Confirm    string `json:"confirm"`
}

func (g *Gateway) rsyncReleaseLock(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args releaseLockArgs
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
	}
	if strings.TrimSpace(args.Confirm) != mearsync.RemoteWritersStopped {
		return ToolResult{Status: "FAILED", ErrorCode: "confirm_required"}, errors.New("confirm must be " + mearsync.RemoteWritersStopped)
	}
	if g.approvals == nil || strings.TrimSpace(req.PayloadRef) == "" || strings.TrimSpace(req.PayloadSHA256) == "" {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("approval required for rsync.release_lock")
	}
	approval, err := g.approvals.FindGrantedAction(ctx, req.TenantID, req.ProjectID, ActionRsyncReleaseLock, req.PayloadRef, req.PayloadSHA256)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, err
	}
	if !scopeCovers(approval.ResourceScope, req.ResourceIDs) {
		return ToolResult{Status: "FAILED", ErrorCode: "scope_mismatch"}, errors.New("resource scope mismatch")
	}
	res, err := g.rsync.ReleaseLock(ctx, args.WorkloadID, args.DestHost, args.Confirm)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_release_lock_failed"}, err
	}
	if err := g.approvals.ConsumeAction(ctx, req.TenantID, approval.ID); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "consume_failed"}, err
	}
	detail, _ := json.Marshal(res)
	return ToolResult{InvocationID: approval.ID, Status: "SUCCEEDED", ResultRef: req.PayloadRef, Detail: detail}, nil
}

type connectivityArgs struct {
	Source      mearsync.ConnectivityTarget `json:"source"`
	Destination mearsync.ConnectivityTarget `json:"destination"`
}

func (g *Gateway) rsyncConnectivity(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args connectivityArgs
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
	}
	res := mearsync.CheckConnectivity(ctx, args.Source, args.Destination)
	detail, _ := json.Marshal(res)
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type actionArgs struct {
	WorkloadID     string `json:"workload_id"`
	Action         string `json:"action"`
	Reason         string `json:"reason,omitempty"`
	Stage          string `json:"stage,omitempty"`
	Operation      string `json:"operation,omitempty"`
	ConfirmStopped bool   `json:"confirm_stopped,omitempty"`
}

func (g *Gateway) rsyncAction(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args actionArgs
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
	}
	actionIn := mearsync.ActionInput{
		WorkloadID: args.WorkloadID, Action: args.Action,
		Reason: args.Reason, Stage: args.Stage,
		Operation: args.Operation, ConfirmStopped: args.ConfirmStopped,
	}
	// Mutating control actions require retry-style ACTION when payload pin present; cancel/recover need ACTION.
	mutating := args.Action == "cancel" || args.Action == "recover" || args.Action == "pause"
	if mutating {
		if g.approvals == nil || strings.TrimSpace(req.PayloadRef) == "" {
			return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("approval required for rsync.action")
		}
		approval, err := g.approvals.FindGrantedAction(ctx, req.TenantID, req.ProjectID, ActionRetry, req.PayloadRef, req.PayloadSHA256)
		if err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, err
		}
		if !scopeCovers(approval.ResourceScope, req.ResourceIDs) {
			return ToolResult{Status: "FAILED", ErrorCode: "scope_mismatch"}, errors.New("resource scope mismatch")
		}
		resp, err := g.rsync.WorkloadActionWithOpts(ctx, actionIn)
		if err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "rsync_action_failed"}, err
		}
		_ = g.approvals.ConsumeAction(ctx, req.TenantID, approval.ID)
		detail, _ := json.Marshal(map[string]any{"ok": true, "action": args.Action, "result": resp})
		return ToolResult{InvocationID: approval.ID, Status: "SUCCEEDED", Detail: detail}, nil
	}
	resp, err := g.rsync.WorkloadActionWithOpts(ctx, actionIn)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "rsync_action_failed"}, err
	}
	detail, _ := json.Marshal(map[string]any{"ok": true, "action": args.Action, "result": resp})
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type validationArgs struct {
	SourceVMID      string   `json:"source_vm_id"`
	TargetVSIID     string   `json:"target_vsi_id"`
	RsyncStage      string   `json:"rsync_stage"`
	RsyncStatus     string   `json:"rsync_status"`
	ForceFailChecks []string `json:"force_fail_checks"`
	ForceInconcl    []string `json:"force_inconclusive_checks"`
}

func (g *Gateway) validationEvaluate(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args validationArgs
	_ = json.Unmarshal(req.Arguments, &args)
	if args.SourceVMID == "" && len(req.ResourceIDs) > 0 {
		args.SourceVMID = req.ResourceIDs[0]
	}
	rep, err := g.validation.Evaluate(ctx, meaval.Input{
		SourceVMID: args.SourceVMID, TargetVSIID: args.TargetVSIID,
		RsyncStage: args.RsyncStage, RsyncStatus: args.RsyncStatus,
		ForceFailChecks: args.ForceFailChecks, ForceInconcl: args.ForceInconcl,
	})
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "validation_failed"}, err
	}
	detail, _ := json.Marshal(rep)
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

func (g *Gateway) starwindPrecheck(ctx context.Context, req ToolRequest) (ToolResult, error) {
	if g.starwind == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "gateway_unavailable"}, errors.New("starwind engine unavailable")
	}
	var args meastarwind.MigrateRequest
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
	}
	res, err := g.starwind.Precheck(ctx, args)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "starwind_precheck_failed"}, err
	}
	detail, _ := json.Marshal(res)
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

func (g *Gateway) starwindMigrate(ctx context.Context, req ToolRequest) (ToolResult, error) {
	if g.starwind == nil || g.approvals == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "gateway_unavailable"}, errors.New("starwind gateway unavailable")
	}
	var args meastarwind.MigrateRequest
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
	}
	approval, err := g.approvals.FindGrantedAction(ctx, req.TenantID, req.ProjectID, ActionStarWindMigrate, req.PayloadRef, req.PayloadSHA256)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("granted starwind_migrate ACTION approval is required")
	}
	if !scopeCovers(approval.ResourceScope, req.ResourceIDs) {
		return ToolResult{Status: "FAILED", ErrorCode: "scope_mismatch"}, errors.New("resource scope does not match approval")
	}
	res, err := g.starwind.Migrate(ctx, args)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "starwind_migrate_failed"}, err
	}
	if err := g.approvals.ConsumeAction(ctx, req.TenantID, approval.ID); err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "consume_failed"}, err
	}
	detail, _ := json.Marshal(res)
	return ToolResult{InvocationID: approval.ID, Status: "SUCCEEDED", Detail: detail}, nil
}

type hyperVValidationArgs struct {
	SourceVMID       string   `json:"source_vm_id"`
	TargetHyperVVMID string   `json:"target_hyperv_vm_id"`
	MigrateStatus    string   `json:"migrate_status"`
	ConvertedDisks   []string `json:"converted_disks"`
	HasAppEvidence   bool     `json:"has_app_evidence"`
	ForceFailChecks  []string `json:"force_fail_checks"`
	ForceInconcl     []string `json:"force_inconclusive_checks"`
}

func (g *Gateway) validationHyperVEvaluate(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args hyperVValidationArgs
	_ = json.Unmarshal(req.Arguments, &args)
	if args.SourceVMID == "" && len(req.ResourceIDs) > 0 {
		args.SourceVMID = req.ResourceIDs[0]
	}
	rep, err := g.validation.EvaluateHyperV(ctx, meaval.HyperVInput{
		SourceVMID: args.SourceVMID, TargetHyperVVMID: args.TargetHyperVVMID,
		MigrateStatus: args.MigrateStatus, ConvertedDisks: args.ConvertedDisks,
		HasAppEvidence: args.HasAppEvidence, ForceFailChecks: args.ForceFailChecks,
		ForceInconcl: args.ForceInconcl,
	})
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "validation_failed"}, err
	}
	detail, _ := json.Marshal(rep)
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

func scopeCovers(granted, requested []string) bool {
	if len(granted) == 0 {
		return len(requested) == 0
	}
	have := map[string]struct{}{}
	for _, id := range granted {
		have[id] = struct{}{}
	}
	for _, id := range requested {
		if _, ok := have[id]; !ok {
			return false
		}
	}
	return true
}
