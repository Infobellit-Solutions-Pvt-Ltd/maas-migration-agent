package agents

import "context"

// TerraformPlanRequest is what MEA sends to build a plan during the stage run.
type TerraformPlanRequest struct {
	TenantID    string
	ProjectID   string
	ExecutionID string
	Region      string
	Zone        string
	Prefix      string
	SourceVMIDs []string
}

// TerraformPlanResult is returned to MEA without credentials.
type TerraformPlanResult struct {
	PlanSHA256   string
	WorkDir      string
	Summary      map[string]any
	ResourceList []map[string]string
	Mode         string
	Tfvars       string
}

// TerraformPlanner builds an allowlisted Terraform plan for MEA.
type TerraformPlanner interface {
	PlanTerraform(ctx context.Context, req TerraformPlanRequest) (TerraformPlanResult, error)
}
