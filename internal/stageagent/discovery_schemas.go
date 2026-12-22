package stageagent

import (
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
)

// Schema names for Discovery artifacts.
const (
	SchemaDiscoveryInput   = "discovery-input.v1"
	SchemaDiscoveryOutput  = "discovery-output.v1"
	SchemaInventoryImport  = "inventory-import.v1"
	SchemaStageOutput      = "stage-output.v1"
	SchemaStageValidation  = "stage-validation-report.v1"
	SchemaFailureDiagnosis = "failure-diagnosis.v1"
	SchemaEngineerHandoff  = "engineer-handoff.v1"
	SchemaAgentResult      = "agent-result.v1"

	KindDiscoveryInput   = "discovery-input"
	KindDiscoveryOutput  = "discovery-output"
	KindInventoryImport  = "inventory-import"
	KindFailureDiagnosis = "failure-diagnosis"
	KindEngineerHandoff  = "engineer-handoff"

	KindRVToolsWorkbook     = "rvtools-workbook"
	KindRVToolsImportReport = "rvtools-import-report"
	KindCanonicalInventory  = "canonical-inventory"
	KindVMwareRawInventory  = "vmware-raw-inventory"

	SchemaRVToolsWorkbook     = "rvtools-workbook.v1"
	SchemaRVToolsImportReport = "rvtools-import-report.v1"
	SchemaCanonicalInventory  = inventory.SchemaVersion
	SchemaVMwareRawInventory  = "vmware-raw-inventory.v1"

	PlatformClassic = "classic"
	PlatformVMware  = "vmware"

	CollectionLIVE   = "LIVE"
	CollectionIMPORT = "IMPORT"
)

// CollectionOptions are editable discovery collection settings.
type CollectionOptions struct {
	IncludeSubnets         bool `json:"include_subnets"`
	TimeoutSeconds         int  `json:"timeout_seconds"`
	ProviderTimeoutSeconds int  `json:"provider_timeout_seconds"`
}

// CommunicationInput is an operator-supplied flow.
type CommunicationInput struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	Purpose  string `json:"purpose"`
}

// CommunicationRequirement is evidence-backed traffic for SG policy.
type CommunicationRequirement struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Protocol    string `json:"protocol"`
	Port        int    `json:"port"`
	Purpose     string `json:"purpose"`
	EvidenceRef string `json:"evidence_ref"`
}

// DiscoveryInput is discovery-input.v1.
type DiscoveryInput struct {
	SchemaVersion            string               `json:"schema_version"`
	ProjectID                string               `json:"project_id"`
	AccountRef               string               `json:"account_ref"`
	SourceVMIDs              []string             `json:"source_vm_ids"`
	CollectionMode           string               `json:"collection_mode"`
	InventoryImportRef       *ArtifactRef         `json:"inventory_import_ref"`
	Collection               CollectionOptions    `json:"collection"`
	CommunicationInputs      []CommunicationInput `json:"communication_inputs"`
	NoCommunicationConfirmed bool                 `json:"no_communication_confirmed"`
	ReviewMode               string               `json:"review_mode"`
	// Platform selects the source environment: classic (default) or vmware.
	Platform string `json:"platform,omitempty"`
	// RVToolsWorkbookRef points at the immutable uploaded RVTools workbook.
	RVToolsWorkbookRef *ArtifactRef `json:"rvtools_workbook_ref,omitempty"`
}

// InventoryImport is inventory-import.v1.
type InventoryImport struct {
	SchemaVersion string            `json:"schema_version"`
	AccountID     int64             `json:"account_id"`
	ExportedAt    string            `json:"exported_at"`
	Inventory     classic.Inventory `json:"inventory"`
}

// DiscoveryOutput is discovery-output.v1.
type DiscoveryOutput struct {
	SchemaVersion             string                     `json:"schema_version"`
	AccountID                 string                     `json:"account_id"`
	SelectedVMs               []string                   `json:"selected_vms"`
	InventoryHash             string                     `json:"inventory_hash"`
	CommunicationRequirements []CommunicationRequirement `json:"communication_requirements"`
	Warnings                  []Blocker                  `json:"warnings"`
	Blockers                  []Blocker                  `json:"blockers"`
	Inventory                 classic.Inventory          `json:"inventory"`
	Findings                  []FindingDTO               `json:"findings"`
	AnalysisStatus            string                     `json:"analysis_status"`
	RulesEngine               string                     `json:"rules_engine,omitempty"`
	Attempts                  []AttemptDTO               `json:"attempts,omitempty"`
	Review                    ReviewDTO                  `json:"review"`
	CollectionSource          string                     `json:"collection_source"`

	Platform               string                        `json:"platform,omitempty"`
	SourceKind             string                        `json:"source_kind,omitempty"`
	Completeness           string                        `json:"completeness,omitempty"`
	CanonicalInventory     *inventory.CanonicalInventory `json:"canonical_inventory,omitempty"`
	CanonicalInventoryHash string                        `json:"canonical_inventory_hash,omitempty"`
	CanonicalInventoryRef  *ArtifactRef                  `json:"canonical_inventory_ref,omitempty"`
	RawEvidenceRef         *ArtifactRef                  `json:"raw_evidence_ref,omitempty"`
	RVToolsWorkbookRef     *ArtifactRef                  `json:"rvtools_workbook_ref,omitempty"`
	RVToolsReportRef       *ArtifactRef                  `json:"rvtools_report_ref,omitempty"`
}

// FindingDTO mirrors evidence findings in artifact JSON.
type FindingDTO struct {
	Code         string `json:"code"`
	ResourceKey  string `json:"resource_key,omitempty"`
	ResourceKind string `json:"resource_kind,omitempty"`
	ResourceID   string `json:"resource_id,omitempty"`
	Message      string `json:"message"`
	Severity     string `json:"severity,omitempty"`
}

// AttemptDTO is a safe collection attempt record.
type AttemptDTO struct {
	Number   int    `json:"number"`
	Outcome  string `json:"outcome"`
	Category string `json:"category,omitempty"`
}

// ReviewDTO is evidence review metadata (not acceptance).
type ReviewDTO struct {
	Mode          string `json:"mode"`
	Status        string `json:"status"`
	PolicyVersion string `json:"policy_version"`
	InputHash     string `json:"input_hash"`
	ArtifactHash  string `json:"artifact_hash,omitempty"`
}

// DefaultDiscoveryCollection returns Phase-1 defaults (subnets on, 10m / 30s).
func DefaultDiscoveryCollection() CollectionOptions {
	return CollectionOptions{IncludeSubnets: true, TimeoutSeconds: 600, ProviderTimeoutSeconds: 30}
}

// NewDiscoveryInput builds a system-owned input for a project.
func NewDiscoveryInput(projectID, accountRef string, sourceVMIDs []string, reviewMode string) DiscoveryInput {
	if reviewMode == "" {
		reviewMode = ModeGuided
	}
	return DiscoveryInput{
		SchemaVersion:       SchemaDiscoveryInput,
		ProjectID:           projectID,
		AccountRef:          accountRef,
		SourceVMIDs:         append([]string(nil), sourceVMIDs...),
		CollectionMode:      CollectionLIVE,
		Collection:          DefaultDiscoveryCollection(),
		CommunicationInputs: []CommunicationInput{},
		ReviewMode:          reviewMode,
	}
}
