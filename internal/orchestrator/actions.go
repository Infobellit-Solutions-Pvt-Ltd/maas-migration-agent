package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/gateway"
	meatf "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/terraform"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/agents"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// ActionApproveRequest is POST .../actions/{action}/approve.
type ActionApproveRequest struct {
	PayloadRef     string   `json:"payload_ref"`
	PayloadSHA256  string   `json:"payload_sha256"`
	ResourceScope  []string `json:"resource_scope"`
	Comment        string   `json:"comment,omitempty"`
	PayloadVersion int      `json:"payload_version"`
}

// ActionApprovalView is returned after ACTION approve.
type ActionApprovalView struct {
	ApprovalID string `json:"approval_id"`
	Action     string `json:"action"`
	Status     string `json:"status"`
	ArtifactID string `json:"artifact_id"`
}

// TerraformExecuteResult is returned after provision.
type TerraformExecuteResult struct {
	Status          string         `json:"status"`
	ApprovalID      string         `json:"approval_id,omitempty"`
	VPCID           string         `json:"vpc_id,omitempty"`
	SubnetID        string         `json:"subnet_id,omitempty"`
	SecurityGroupID string         `json:"security_group_id,omitempty"`
	Instances       []meatf.InstanceID `json:"instances,omitempty"`
	Mode            string         `json:"mode,omitempty"`
}

type approvalBridge struct{ store *store.Store }

func (b approvalBridge) FindGrantedAction(ctx context.Context, tenantID, projectID, action, artifactID, sha256 string) (gateway.ApprovalRecord, error) {
	a, err := b.store.FindGrantedActionApproval(ctx, tenantID, projectID, action, artifactID, sha256)
	if err != nil {
		return gateway.ApprovalRecord{}, err
	}
	scope := decodeScope(a.ResourceScope)
	return gateway.ApprovalRecord{
		ID: a.ID, Action: a.Action, ArtifactID: a.ArtifactID, PayloadSHA256: a.PayloadSHA256,
		ResourceScope: scope, Status: a.Status,
	}, nil
}

func (b approvalBridge) ConsumeAction(ctx context.Context, tenantID, approvalID string) error {
	return b.store.UpdateApprovalStatus(ctx, tenantID, approvalID, "CONSUMED")
}

func decodeScope(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var out []string
	_ = json.Unmarshal(raw, &out)
	return out
}

type plannerBridge struct {
	gw *gateway.Gateway
}

func (p plannerBridge) PlanTerraform(ctx context.Context, req agents.TerraformPlanRequest) (agents.TerraformPlanResult, error) {
	args, _ := json.Marshal(map[string]any{
		"region": req.Region, "zone": req.Zone, "prefix": req.Prefix, "source_vm_ids": req.SourceVMIDs,
	})
	res, err := p.gw.Invoke(ctx, gateway.ToolRequest{
		TenantID: req.TenantID, ProjectID: req.ProjectID, ExecutionID: req.ExecutionID,
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolTerraformPlan,
		ResourceIDs: req.SourceVMIDs, Arguments: args,
	})
	if err != nil {
		return agents.TerraformPlanResult{}, err
	}
	var detail struct {
		PlanSHA256   string              `json:"plan_sha256"`
		WorkDir      string              `json:"work_dir"`
		Summary      map[string]any      `json:"summary"`
		ResourceList []map[string]string `json:"resource_list"`
		Mode         string              `json:"mode"`
		Tfvars       string              `json:"tfvars"`
	}
	if err := json.Unmarshal(res.Detail, &detail); err != nil {
		return agents.TerraformPlanResult{}, err
	}
	return agents.TerraformPlanResult{
		PlanSHA256: detail.PlanSHA256, WorkDir: detail.WorkDir, Summary: detail.Summary,
		ResourceList: detail.ResourceList, Mode: detail.Mode, Tfvars: detail.Tfvars,
	}, nil
}

// ApproveAction records an ACTION approval bound to an exact payload artifact.
func (o *Orchestrator) ApproveAction(ctx context.Context, actor Actor, projectID, action string, req ActionApproveRequest) (ActionApprovalView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ActionApprovalView{}, err
	}
	if err := requireApprove(actor); err != nil {
		return ActionApprovalView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return ActionApprovalView{}, err
	}
	action = strings.ToLower(strings.TrimSpace(action))
	wantKind, scopeN, ok := actionArtifactRules(action)
	if !ok {
		return ActionApprovalView{}, errValidation("unsupported action", ErrorDetail{Field: "action", Issue: "unsupported"})
	}
	if strings.TrimSpace(req.PayloadRef) == "" || strings.TrimSpace(req.PayloadSHA256) == "" {
		return ActionApprovalView{}, errValidation("payload_ref and payload_sha256 are required")
	}
	if scopeN > 0 && len(req.ResourceScope) != scopeN {
		return ActionApprovalView{}, errValidation("resource_scope length invalid", ErrorDetail{Field: "resource_scope", Issue: "invalid"})
	}
	if scopeN == -1 && len(req.ResourceScope) == 0 {
		return ActionApprovalView{}, errValidation("resource_scope must contain at least one VM", ErrorDetail{Field: "resource_scope", Issue: "required"})
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return ActionApprovalView{}, err
	}
	for _, id := range req.ResourceScope {
		found := false
		for _, want := range project.SourceVMIDs {
			if id == want {
				found = true
				break
			}
		}
		if !found {
			return ActionApprovalView{}, errConflict("resource_scope is outside project VM selection", ErrorDetail{Field: "resource_scope", Issue: "out_of_authorized_scope"})
		}
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return ActionApprovalView{}, wrapStore(err)
	}
	if artifact.Kind != wantKind {
		return ActionApprovalView{}, errConflict("payload kind mismatch for action", ErrorDetail{Field: "payload_ref", Issue: "wrong_kind"})
	}
	if !strings.EqualFold(artifact.SHA256, req.PayloadSHA256) {
		return ActionApprovalView{}, errConflict("approval must pin the exact plan sha256", ErrorDetail{Field: "payload_sha256", Issue: "pin_mismatch"})
	}
	if req.PayloadVersion != 0 && req.PayloadVersion != artifact.Version {
		return ActionApprovalView{}, errConflict("approval must pin the exact plan version", ErrorDetail{Field: "payload_version", Issue: "pin_mismatch"})
	}
	scope, _ := json.Marshal(req.ResourceScope)
	if containsSecret([]byte(req.Comment)) {
		return ActionApprovalView{}, errValidation("comment contains secret material")
	}
	id := uuid.NewString()
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.InsertApproval(ctx, store.Approval{
			ID: id, TenantID: actor.TenantID, ProjectID: project.ID, ApprovalType: "ACTION",
			Action: action, ResourceScope: scope, PayloadVersion: artifact.Version,
			PayloadSHA256: artifact.SHA256, ArtifactID: artifact.ID, ApproverUserID: actor.UserID, Status: "GRANTED",
		}); err != nil {
			return err
		}
		return o.audit(ctx, tx, actor, project.ID, "ACTION_APPROVED", id, action, checksum(artifact))
	}); err != nil {
		return ActionApprovalView{}, err
	}
	return ActionApprovalView{ApprovalID: id, Action: action, Status: "GRANTED", ArtifactID: artifact.ID}, nil
}

func actionArtifactRules(action string) (kind string, scopeLen int, ok bool) {
	switch action {
	case gateway.ActionTerraformApply:
		return "terraform-plan", 2, true
	case gateway.ActionTerraformApplyLandingZone:
		return "terraform-plan", 0, true
	case gateway.ActionTerraformApplyWaveVSIs:
		return "terraform-plan", -1, true
	case gateway.ActionStarWindMigrate:
		return "starwind-migrate-request", 1, true
	case gateway.ActionRsyncInitialSync, gateway.ActionRsyncDeltaSync, gateway.ActionRsyncFinalDelta:
		return "rsync-stage-request", 1, true
	case gateway.ActionRsyncReleaseLock:
		return "rsync-release-lock-request", 1, true
	case gateway.ActionRetry:
		return "diagnosis-report", 1, true
	default:
		return "", 0, false
	}
}

// PrepareTerraformPlanRequest prepares a pinned terraform-plan artifact for landing_zone or wave_vsis.
type PrepareTerraformPlanRequest struct {
	Scope       string   `json:"scope"` // "landing_zone" | "wave_vsis"
	WaveID      string   `json:"wave_id,omitempty"`
	SourceVMIDs []string `json:"source_vm_ids,omitempty"`
}

// PrepareTerraformPlanView is returned by POST /v1/projects/{id}/terraform/plan.
type PrepareTerraformPlanView struct {
	ArtifactID  string   `json:"artifact_id"`
	SHA256      string   `json:"sha256"`
	Version     int      `json:"version"`
	Scope       string   `json:"scope"`
	SourceVMIDs []string `json:"source_vm_ids,omitempty"`
	Mode        string   `json:"mode"`
}

// PrepareTerraformPlan creates a pinned terraform-plan artifact for Classic landing_zone or wave_vsis.
func (o *Orchestrator) PrepareTerraformPlan(ctx context.Context, actor Actor, projectID string, req PrepareTerraformPlanRequest) (PrepareTerraformPlanView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return PrepareTerraformPlanView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return PrepareTerraformPlanView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return PrepareTerraformPlanView{}, err
	}
	if o.gateway == nil {
		return PrepareTerraformPlanView{}, errConflict("tool gateway is unavailable")
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope != "landing_zone" && scope != "wave_vsis" {
		return PrepareTerraformPlanView{}, errValidation("scope must be landing_zone or wave_vsis")
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return PrepareTerraformPlanView{}, err
	}
	vms := req.SourceVMIDs
	if scope == "wave_vsis" && len(vms) == 0 && req.WaveID != "" {
		if members, err := o.store.ListWaveVMs(ctx, actor.TenantID, project.ID, req.WaveID); err == nil {
			for _, m := range members {
				if m.MembershipStatus != "LOCKED_COMPLETED" {
					vms = append(vms, m.SourceVMID)
				}
			}
		}
	}
	if scope == "wave_vsis" && len(vms) == 0 {
		return PrepareTerraformPlanView{}, errValidation("at least one source_vm_id is required for wave_vsis")
	}
	args, _ := json.Marshal(map[string]any{
		"region": project.TargetRegion, "zone": project.TargetZone,
		"prefix": "maas", "scope": scope, "source_vm_ids": vms,
	})
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolTerraformPlan,
		ResourceIDs: vms, Arguments: args,
	})
	if err != nil {
		return PrepareTerraformPlanView{}, errConflict(err.Error(), ErrorDetail{Field: "terraform", Issue: "plan_failed"})
	}
	var detail map[string]any
	_ = json.Unmarshal(res.Detail, &detail)
	detail["schema_version"] = "terraform-plan.v1"
	detail["scope"] = scope
	detail["wave_id"] = req.WaveID
	detail["source_vm_ids"] = vms
	payload, _ := json.Marshal(detail)
	art, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "terraform-plan",
		SchemaName: "terraform-plan.v1", Payload: payload, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		return PrepareTerraformPlanView{}, wrapStore(err)
	}
	mode, _ := detail["mode"].(string)
	return PrepareTerraformPlanView{
		ArtifactID: art.ID, SHA256: art.SHA256, Version: art.Version,
		Scope: scope, SourceVMIDs: vms, Mode: mode,
	}, nil
}

// ExecuteTerraformLandingZone applies the Classic project VPC/subnet/SG landing zone once.
func (o *Orchestrator) ExecuteTerraformLandingZone(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (TerraformExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return TerraformExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return TerraformExecuteResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return TerraformExecuteResult{}, err
	}
	if o.gateway == nil {
		return TerraformExecuteResult{}, errConflict("tool gateway is unavailable")
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return TerraformExecuteResult{}, err
	}
	if applied, _, err := o.store.IsLandingZoneApplied(ctx, actor.TenantID, project.ID); err == nil && applied {
		return TerraformExecuteResult{}, errConflict("landing zone has already been applied for this project", ErrorDetail{Field: "landing_zone", Issue: "already_applied"})
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return TerraformExecuteResult{}, wrapStore(err)
	}
	if !strings.EqualFold(artifact.SHA256, req.PayloadSHA256) {
		return TerraformExecuteResult{}, errConflict("execute must pin the exact plan sha256", ErrorDetail{Field: "payload_sha256", Issue: "pin_mismatch"})
	}
	var planObj map[string]any
	if err := json.Unmarshal(artifact.PayloadBytes, &planObj); err != nil {
		return TerraformExecuteResult{}, errConflict("terraform-plan artifact is invalid")
	}
	workDir, _ := planObj["work_dir"].(string)
	args, _ := json.Marshal(map[string]any{"work_dir": workDir, "action": gateway.ActionTerraformApplyLandingZone, "scope": "landing_zone"})
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolTerraformApply,
		PayloadRef: artifact.ID, PayloadSHA256: artifact.SHA256, Arguments: args,
	})
	if err != nil {
		code := res.ErrorCode
		if code == "" {
			code = "apply_failed"
		}
		return TerraformExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "terraform", Issue: code})
	}
	var applied meatf.ApplyResult
	if err := json.Unmarshal(res.Detail, &applied); err != nil {
		return TerraformExecuteResult{}, err
	}
	applyPayload, _ := json.Marshal(map[string]any{
		"schema_version": "terraform-apply-result.v1",
		"scope":          "landing_zone",
		"vpc_id":         applied.VPCID,
		"subnet_id":      applied.SubnetID,
		"security_group": applied.SecurityGroupID,
		"mode":           applied.Mode,
		"plan_ref":       map[string]any{"artifact_id": artifact.ID, "sha256": artifact.SHA256},
	})
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if _, err := tx.InsertArtifact(ctx, store.WriteArtifact{
			TenantID: actor.TenantID, ProjectID: project.ID, Kind: "terraform-apply-result",
			SchemaName: "terraform-apply-result.v1", Payload: applyPayload, Origin: "ORCHESTRATOR",
		}); err != nil {
			return err
		}
		if err := tx.MarkLandingZoneApplied(ctx, actor.TenantID, project.ID, applied.VPCID); err != nil {
			return err
		}
		return o.audit(ctx, tx, actor, project.ID, "TERRAFORM_LANDING_ZONE_APPLIED", artifact.ID, applied.Mode, checksum(artifact))
	}); err != nil {
		return TerraformExecuteResult{}, err
	}
	return TerraformExecuteResult{
		Status: "PROVISIONED", ApprovalID: res.InvocationID, VPCID: applied.VPCID,
		SubnetID: applied.SubnetID, SecurityGroupID: applied.SecurityGroupID, Mode: applied.Mode,
	}, nil
}

// ExecuteTerraformWaveVSIs provisions only one wave's VSIs (variable 1..N) after landing zone is applied.
func (o *Orchestrator) ExecuteTerraformWaveVSIs(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (TerraformExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return TerraformExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return TerraformExecuteResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return TerraformExecuteResult{}, err
	}
	if o.gateway == nil {
		return TerraformExecuteResult{}, errConflict("tool gateway is unavailable")
	}
	project, allVMs, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return TerraformExecuteResult{}, err
	}
	if applied, _, err := o.store.IsLandingZoneApplied(ctx, actor.TenantID, project.ID); err != nil || !applied {
		return TerraformExecuteResult{}, errConflict("landing zone must be applied before wave VSIs", ErrorDetail{Field: "landing_zone", Issue: "landing_zone_required"})
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return TerraformExecuteResult{}, wrapStore(err)
	}
	if !strings.EqualFold(artifact.SHA256, req.PayloadSHA256) {
		return TerraformExecuteResult{}, errConflict("execute must pin the exact plan sha256", ErrorDetail{Field: "payload_sha256", Issue: "pin_mismatch"})
	}
	var planObj map[string]any
	if err := json.Unmarshal(artifact.PayloadBytes, &planObj); err != nil {
		return TerraformExecuteResult{}, errConflict("terraform-plan artifact is invalid")
	}
	workDir, _ := planObj["work_dir"].(string)
	vms := req.ResourceScope
	if len(vms) == 0 {
		vms = stringListAny(planObj["source_vm_ids"])
	}
	if len(vms) == 0 {
		return TerraformExecuteResult{}, errValidation("resource_scope must list wave VMs")
	}
	// Never touch already-READY / LOCKED_COMPLETED VMs.
	for _, id := range vms {
		if vm, ferr := findVM(allVMs, id); ferr == nil && strings.EqualFold(vm.Readiness, "READY") {
			return TerraformExecuteResult{}, errConflict("cannot re-provision READY / LOCKED_COMPLETED VM", ErrorDetail{Field: "resource_scope", Issue: "vm_locked_completed"})
		}
	}
	args, _ := json.Marshal(map[string]any{
		"work_dir": workDir, "action": gateway.ActionTerraformApplyWaveVSIs,
		"scope": "wave_vsis", "source_vm_ids": vms,
	})
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolTerraformApply,
		ResourceIDs: vms, PayloadRef: artifact.ID, PayloadSHA256: artifact.SHA256, Arguments: args,
	})
	if err != nil {
		code := res.ErrorCode
		if code == "" {
			code = "apply_failed"
		}
		return TerraformExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "terraform", Issue: code})
	}
	var applied meatf.ApplyResult
	if err := json.Unmarshal(res.Detail, &applied); err != nil {
		return TerraformExecuteResult{}, err
	}
	applyPayload, _ := json.Marshal(map[string]any{
		"schema_version": "terraform-apply-result.v1",
		"scope":          "wave_vsis",
		"instances":      applied.Instances,
		"mode":           applied.Mode,
		"plan_ref":       map[string]any{"artifact_id": artifact.ID, "sha256": artifact.SHA256},
	})
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if _, err := tx.InsertArtifact(ctx, store.WriteArtifact{
			TenantID: actor.TenantID, ProjectID: project.ID, Kind: "terraform-apply-result",
			SchemaName: "terraform-apply-result.v1", Payload: applyPayload, Origin: "ORCHESTRATOR",
		}); err != nil {
			return err
		}
		for _, inst := range applied.Instances {
			if err := tx.UpdateVMTarget(ctx, actor.TenantID, project.ID, inst.SourceVMID, inst.ID, "PROVISIONED"); err != nil {
				return err
			}
		}
		return o.audit(ctx, tx, actor, project.ID, "TERRAFORM_WAVE_VSIS_APPLIED", artifact.ID, applied.Mode, checksum(artifact))
	}); err != nil {
		return TerraformExecuteResult{}, err
	}
	return TerraformExecuteResult{
		Status: "PROVISIONED", ApprovalID: res.InvocationID, Instances: applied.Instances, Mode: applied.Mode,
	}, nil
}

// ExecuteTerraformApply provisions through the Tool Gateway after ACTION approval.
func (o *Orchestrator) ExecuteTerraformApply(ctx context.Context, actor Actor, projectID string, req ActionApproveRequest) (TerraformExecuteResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return TerraformExecuteResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return TerraformExecuteResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return TerraformExecuteResult{}, err
	}
	if o.gateway == nil {
		return TerraformExecuteResult{}, errConflict("tool gateway is unavailable")
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return TerraformExecuteResult{}, err
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, req.PayloadRef)
	if err != nil {
		return TerraformExecuteResult{}, wrapStore(err)
	}
	if !strings.EqualFold(artifact.SHA256, req.PayloadSHA256) {
		return TerraformExecuteResult{}, errConflict("execute must pin the exact plan sha256", ErrorDetail{Field: "payload_sha256", Issue: "pin_mismatch"})
	}
	var planObj map[string]any
	if err := json.Unmarshal(artifact.PayloadBytes, &planObj); err != nil {
		return TerraformExecuteResult{}, errConflict("terraform-plan artifact is invalid")
	}
	workDir, _ := planObj["work_dir"].(string)
	vms := req.ResourceScope
	if len(vms) == 0 {
		vms = stringListAny(planObj["source_vm_ids"])
	}
	if len(vms) != 2 {
		return TerraformExecuteResult{}, errValidation("resource_scope must list both project VMs")
	}
	args, _ := json.Marshal(map[string]any{"work_dir": workDir, "source_vm_ids": vms})
	res, err := o.gateway.Invoke(ctx, gateway.ToolRequest{
		TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
		AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolTerraformApply,
		ResourceIDs: vms, PayloadRef: artifact.ID, PayloadSHA256: artifact.SHA256, Arguments: args,
	})
	if err != nil {
		code := "apply_failed"
		if res.ErrorCode != "" {
			code = res.ErrorCode
		}
		if code == "approval_required" || code == "scope_mismatch" {
			return TerraformExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "approval", Issue: code})
		}
		return TerraformExecuteResult{}, errConflict(err.Error(), ErrorDetail{Field: "terraform", Issue: code})
	}
	var applied meatf.ApplyResult
	if err := json.Unmarshal(res.Detail, &applied); err != nil {
		return TerraformExecuteResult{}, err
	}
	applyPayload, err := json.Marshal(map[string]any{
		"schema_version": "terraform-apply-result.v1",
		"vpc_id":         applied.VPCID,
		"subnet_id":      applied.SubnetID,
		"security_group": applied.SecurityGroupID,
		"instances":      applied.Instances,
		"mode":           applied.Mode,
		"plan_ref":       map[string]any{"artifact_id": artifact.ID, "sha256": artifact.SHA256},
	})
	if err != nil {
		return TerraformExecuteResult{}, err
	}
	if containsSecret(applyPayload) {
		return TerraformExecuteResult{}, errOutOfScope("apply result contains secret material")
	}
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if _, err := tx.InsertArtifact(ctx, store.WriteArtifact{
			TenantID: actor.TenantID, ProjectID: project.ID, Kind: "terraform-apply-result",
			SchemaName: "terraform-apply-result.v1", Payload: applyPayload, Origin: "ORCHESTRATOR",
		}); err != nil {
			return err
		}
		for _, inst := range applied.Instances {
			if err := tx.UpdateVMTarget(ctx, actor.TenantID, project.ID, inst.SourceVMID, inst.ID, "PROVISIONED"); err != nil {
				return err
			}
		}
		return o.audit(ctx, tx, actor, project.ID, "TERRAFORM_APPLY_SUCCEEDED", artifact.ID, applied.Mode, checksum(artifact))
	}); err != nil {
		return TerraformExecuteResult{}, err
	}
	return TerraformExecuteResult{
		Status: "PROVISIONED", ApprovalID: res.InvocationID, VPCID: applied.VPCID,
		SubnetID: applied.SubnetID, SecurityGroupID: applied.SecurityGroupID,
		Instances: applied.Instances, Mode: applied.Mode,
	}, nil
}

func stringListAny(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, _ := item.(string)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
