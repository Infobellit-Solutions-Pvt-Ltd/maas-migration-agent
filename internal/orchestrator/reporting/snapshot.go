// Package reporting builds immutable Phase 1 project report snapshots (JSON + PDF).
package reporting

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const SchemaVersion = "project-report-snapshot.v1"

// ArtifactRef is a non-secret artifact index entry.
type ArtifactRef struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
	Schema  string `json:"schema,omitempty"`
}

// VMSummary is per-VM migration/readiness status.
type VMSummary struct {
	SourceVMID            string `json:"source_vm_id"`
	TargetVSIID           string `json:"target_vsi_id,omitempty"`
	LifecycleState        string `json:"lifecycle_state"`
	RsyncWorkloadID       string `json:"rsync_workload_id,omitempty"`
	RsyncStage            string `json:"rsync_stage,omitempty"`
	RsyncStatus           string `json:"rsync_status,omitempty"`
	RsyncCutoverConfirmed bool   `json:"rsync_cutover_confirmed"`
	MonitoringStatus      string `json:"monitoring_status,omitempty"`
	Readiness             string `json:"readiness,omitempty"`
	LastDiagnosisRef      string `json:"last_diagnosis_ref,omitempty"`
	ReadinessReportRef    string `json:"readiness_report_ref,omitempty"`
}

// StageSummary is one workflow stage.
type StageSummary struct {
	Stage  string `json:"stage"`
	State  string `json:"state"`
	Output string `json:"accepted_output_artifact_id,omitempty"`
}

// ExecutionSummary is one agent execution.
type ExecutionSummary struct {
	Stage             string `json:"stage"`
	ExecutionID       string `json:"execution_id"`
	AttemptNo         int    `json:"attempt_no"`
	Outcome           string `json:"outcome,omitempty"`
	OutputArtifactID  string `json:"output_artifact_id,omitempty"`
	ValidationVerdict string `json:"validation_verdict,omitempty"`
}

// ValidationSummary is a stage validation verdict.
type ValidationSummary struct {
	Stage      string `json:"stage"`
	ExecutionID string `json:"execution_id"`
	Verdict    string `json:"verdict"`
	Acceptance string `json:"acceptance"`
}

// ApprovalSummary is one stage or ACTION approval.
type ApprovalSummary struct {
	ID           string `json:"id"`
	ApprovalType string `json:"approval_type"`
	Action       string `json:"action,omitempty"`
	Stage        string `json:"stage,omitempty"`
	ArtifactID   string `json:"artifact_id"`
	SHA256       string `json:"payload_sha256"`
	Status       string `json:"status"`
}

// AuditSummary is one audit event.
type AuditSummary struct {
	ID     string `json:"id"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target,omitempty"`
}

// ObservationSummary is a compact Echo observation.
type ObservationSummary struct {
	SourceVMID string `json:"source_vm_id"`
	Stage      string `json:"stage"`
	Status     string `json:"status"`
	Monitoring string `json:"monitoring_status"`
}

// MigrationSummary is one logical migration record.
type MigrationSummary struct {
	SourceVMID      string `json:"source_vm_id"`
	WorkloadID      string `json:"rsync_workload_id"`
	CurrentStage    string `json:"current_stage"`
	Status          string `json:"status"`
	CutoverConfirmed bool  `json:"rsync_cutover_confirmed"`
	Readiness       string `json:"readiness"`
}

// EscalationSummary is one engineering escalation.
type EscalationSummary struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Stage  string `json:"source_stage,omitempty"`
}

// Snapshot is the report-ready project evidence package.
type Snapshot struct {
	SchemaVersion  string               `json:"schema_version"`
	GeneratedAt    time.Time            `json:"generated_at"`
	ProjectID      string               `json:"project_id"`
	TenantID       string               `json:"tenant_id"`
	ProjectName    string               `json:"project_name,omitempty"`
	ProjectStatus  string               `json:"project_status"`
	ExecutionMode  string               `json:"execution_mode"`
	ProjectVersion int                  `json:"project_version"`
	VMs            []VMSummary          `json:"vms"`
	Stages         []StageSummary       `json:"stages"`
	Executions     []ExecutionSummary   `json:"executions"`
	Validations    []ValidationSummary  `json:"validations"`
	HandoffCount   int                  `json:"handoff_count"`
	Approvals      []ApprovalSummary    `json:"approvals"`
	Audit          []AuditSummary       `json:"audit"`
	Escalations    []EscalationSummary  `json:"escalations"`
	Migrations     []MigrationSummary   `json:"migrations"`
	Observations   []ObservationSummary `json:"observations"`
	Artifacts      []ArtifactRef        `json:"artifacts"`
	TerraformPlan  *ArtifactRef         `json:"terraform_plan,omitempty"`
	TerraformApply *ArtifactRef         `json:"terraform_apply,omitempty"`
	ReadinessRefs  []string             `json:"readiness_report_refs,omitempty"`
	CutoverRefs    []string             `json:"cutover_outcome_refs,omitempty"`
	DiagnosisRefs  []string             `json:"diagnosis_report_refs,omitempty"`
}

// RenderJSON marshals the snapshot and returns bytes + sha256.
func RenderJSON(snap Snapshot) ([]byte, string, error) {
	if snap.SchemaVersion == "" {
		snap.SchemaVersion = SchemaVersion
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, "", err
	}
	if ContainsSecret(raw) {
		return nil, "", fmt.Errorf("snapshot contains secret material")
	}
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}

// SnapshotDigest returns sha256 of canonical JSON without re-indent change.
func SnapshotDigest(snap Snapshot) (string, error) {
	_, dig, err := RenderJSON(snap)
	return dig, err
}

// ContainsSecret reports credential-like material (mirrors orchestrator checks).
func ContainsSecret(payload []byte) bool {
	lower := strings.ToLower(string(payload))
	needles := []string{
		"ibm_api_key", "ic_api_key", "api_key\":", "bearer ", "authorization\":",
		"-----begin ", "password\":", "echo_bearer", "private_key",
	}
	for _, n := range needles {
		if strings.Contains(lower, n) {
			return true
		}
	}
	return false
}

// PickArtifact finds the latest artifact of a kind.
func PickArtifact(arts []ArtifactRef, kind string) *ArtifactRef {
	var best *ArtifactRef
	for i := range arts {
		if arts[i].Kind != kind {
			continue
		}
		if best == nil || arts[i].Version > best.Version {
			best = &arts[i]
		}
	}
	if best == nil {
		return nil
	}
	cp := *best
	return &cp
}

// CollectKindIDs returns artifact ids for a kind.
func CollectKindIDs(arts []ArtifactRef, kind string) []string {
	var out []string
	for _, a := range arts {
		if a.Kind == kind {
			out = append(out, a.ID)
		}
	}
	return out
}
