// Package discovery collects IBM inventory and evaluates deterministic evidence.
package discovery

import (
	"errors"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// Safe stage errors never contain provider payloads or credential values.
var (
	ErrInvalidInput = errors.New("invalid discovery input")
	ErrAnalysis     = errors.New("discovery rules failed")
)

// Finding is the shared deterministic stage-evidence finding.
type Finding = evidence.Finding

// AnalysisStatus describes rule execution, independently of test acceptance.
type AnalysisStatus string

// Rule execution status values also accept previously saved discovery files.
const (
	AnalysisNotRun    AnalysisStatus = "not_run"
	AnalysisCompleted AnalysisStatus = "completed"
	AnalysisFailed    AnalysisStatus = "failed"
)

// Input contains facts only; credentials never enter the Compose graph.
type Input struct {
	AccountID int64
	Inventory classic.Inventory
	Mode      evidence.Mode
}

// Analysis contains normalized facts and locally evaluated evidence only.
type Analysis struct {
	Inventory classic.Inventory
	Findings  []Finding
	Review    evidence.Review
}

// Result preserves collected facts when checks fail; Review is never authorization.
type Result struct {
	AccountID      int64             `json:"account_id"`
	Inventory      classic.Inventory `json:"inventory"`
	Findings       []Finding         `json:"findings"`
	AnalysisStatus AnalysisStatus    `json:"analysis_status"`
	RulesEngine    string            `json:"rules_engine,omitempty"`
	Review         evidence.Review   `json:"review"`
	RequiresReview bool              `json:"requires_review"`
	// Attempts lists collection tries with safe categories only; omitted for single-attempt runs.
	Attempts []Attempt `json:"attempts,omitempty"`
}
