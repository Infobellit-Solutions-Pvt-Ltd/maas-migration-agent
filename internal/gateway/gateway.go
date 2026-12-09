// Package gateway is the Tool Gateway boundary for protected Terraform tools.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	meatf "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/terraform"
)

const (
	ToolTerraformPlan  = "terraform.plan"
	ToolTerraformApply = "terraform.apply"
	ActionTerraformApply = "terraform_apply"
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
	ID             string
	Action         string
	ArtifactID     string
	PayloadSHA256  string
	ResourceScope  []string
	Status         string
}

// Approvals looks up and consumes ACTION approvals.
type Approvals interface {
	FindGrantedAction(ctx context.Context, tenantID, projectID, action, artifactID, sha256 string) (ApprovalRecord, error)
	ConsumeAction(ctx context.Context, tenantID, approvalID string) error
}

// Gateway enforces approval before mutating tools.
type Gateway struct {
	engine    *meatf.Engine
	approvals Approvals
}

// New constructs a gateway.
func New(engine *meatf.Engine, approvals Approvals) *Gateway {
	return &Gateway{engine: engine, approvals: approvals}
}

// Invoke routes terraform.plan / terraform.apply.
func (g *Gateway) Invoke(ctx context.Context, req ToolRequest) (ToolResult, error) {
	if g == nil || g.engine == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "gateway_unavailable"}, errors.New("gateway unavailable")
	}
	switch req.ToolName {
	case ToolTerraformPlan:
		return g.plan(ctx, req)
	case ToolTerraformApply:
		return g.apply(ctx, req)
	default:
		return ToolResult{Status: "FAILED", ErrorCode: "unknown_tool"}, errors.New("unknown tool")
	}
}

type planArgs struct {
	Region      string   `json:"region"`
	Zone        string   `json:"zone"`
	Prefix      string   `json:"prefix"`
	SourceVMIDs []string `json:"source_vm_ids"`
}

func (g *Gateway) plan(ctx context.Context, req ToolRequest) (ToolResult, error) {
	var args planArgs
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
		}
	}
	if len(args.SourceVMIDs) == 0 {
		args.SourceVMIDs = req.ResourceIDs
	}
	result, err := g.engine.Plan(ctx, meatf.PlanInput{
		TenantID: req.TenantID, ProjectID: req.ProjectID, ExecutionID: req.ExecutionID,
		Region: args.Region, Zone: args.Zone, Prefix: args.Prefix, SourceVMIDs: args.SourceVMIDs,
	})
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "plan_failed"}, err
	}
	detail, _ := json.Marshal(map[string]any{
		"plan_sha256": result.PlanSHA256, "work_dir": result.WorkDir,
		"summary": result.Summary, "resource_list": result.ResourceList, "mode": result.Mode,
		"tfvars": result.TfvarsContent,
	})
	return ToolResult{Status: "SUCCEEDED", Detail: detail}, nil
}

type applyArgs struct {
	WorkDir     string   `json:"work_dir"`
	SourceVMIDs []string `json:"source_vm_ids"`
}

func (g *Gateway) apply(ctx context.Context, req ToolRequest) (ToolResult, error) {
	if g.approvals == nil {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("approval store required")
	}
	if strings.TrimSpace(req.PayloadRef) == "" || strings.TrimSpace(req.PayloadSHA256) == "" {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, errors.New("payload pin required")
	}
	approval, err := g.approvals.FindGrantedAction(ctx, req.TenantID, req.ProjectID, ActionTerraformApply, req.PayloadRef, req.PayloadSHA256)
	if err != nil {
		return ToolResult{Status: "FAILED", ErrorCode: "approval_required"}, err
	}
	if !scopeCovers(approval.ResourceScope, req.ResourceIDs) {
		return ToolResult{Status: "FAILED", ErrorCode: "scope_mismatch"}, errors.New("resource scope mismatch")
	}
	var args applyArgs
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return ToolResult{Status: "FAILED", ErrorCode: "invalid_arguments"}, err
		}
	}
	vms := args.SourceVMIDs
	if len(vms) == 0 {
		vms = req.ResourceIDs
	}
	applied, err := g.engine.Apply(ctx, args.WorkDir, vms)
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
