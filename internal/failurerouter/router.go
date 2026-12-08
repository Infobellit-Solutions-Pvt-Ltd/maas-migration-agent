// Package failurerouter classifies stage failures for controlled retry / pause / escalate.
package failurerouter

import (
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/google/uuid"
)

// Failure classes (§17.3).
const (
	ClassTransient    = "TRANSIENT"
	ClassAccess       = "ACCESS"
	ClassDeadline     = "DEADLINE"
	ClassLimit        = "LIMIT"
	ClassInvalidData  = "INVALID_DATA"
	ClassAnalysis     = "ANALYSIS"
	ClassInvalidOutput = "INVALID_OUTPUT"
)

// Recommended actions.
const (
	ActionAutoRetry = "AUTO_RETRY"
	ActionPause     = "EXCEPTION_PAUSE"
	ActionEscalate  = "ESCALATE"
	ActionRetryApproval = "RETRY_APPROVAL"
)

// Diagnosis is failure-diagnosis.v1.
type Diagnosis struct {
	SchemaVersion      string         `json:"schema_version"`
	ExecutionID        string         `json:"execution_id"`
	Stage              string         `json:"stage"`
	FailureClass       string         `json:"failure_class"`
	Codes              []string       `json:"codes"`
	RecommendedAction  string         `json:"recommended_action"`
	History            []HistoryEntry `json:"history"`
	EvidenceRefs       []string       `json:"evidence_refs"`
	CreatedAt          time.Time      `json:"created_at"`
}

// HistoryEntry is prior attempt context.
type HistoryEntry struct {
	AttemptNo       int    `json:"attempt_no"`
	Trigger         string `json:"trigger"`
	FailureCategory string `json:"failure_category"`
}

// Classify maps codes / verdict to a diagnosis for Discovery.
func Classify(executionID, stage, failureCategory, validationVerdict string, attemptNo int, trigger string, autoRetryCount int) Diagnosis {
	d := Diagnosis{
		SchemaVersion: stageagent.SchemaFailureDiagnosis,
		ExecutionID:   executionID,
		Stage:         stage,
		Codes:         []string{},
		EvidenceRefs:  []string{},
		CreatedAt:     time.Now().UTC(),
		History:       []HistoryEntry{{AttemptNo: attemptNo, Trigger: trigger, FailureCategory: failureCategory}},
	}
	if validationVerdict == stageagent.VerdictRejected {
		d.FailureClass = ClassInvalidOutput
		d.Codes = []string{"validation_rejected"}
		d.RecommendedAction = ActionRetryApproval
		return d
	}
	switch failureCategory {
	case "provider_unavailable", "provider_timeout", "provider_transport_error":
		d.FailureClass = ClassTransient
		d.Codes = []string{failureCategory}
		if autoRetryCount < 2 {
			d.RecommendedAction = ActionAutoRetry
		} else {
			d.RecommendedAction = ActionPause
		}
	case "invalid_api_key", "credentials_rejected", "identity_link_required", "permission_denied":
		d.FailureClass = ClassAccess
		d.Codes = []string{failureCategory}
		d.RecommendedAction = ActionPause
	case "deadline_exceeded", "collection_cancelled", "dependency_unavailable":
		d.FailureClass = ClassDeadline
		d.Codes = []string{failureCategory}
		d.RecommendedAction = ActionPause
	case "collection_limit":
		d.FailureClass = ClassLimit
		d.Codes = []string{failureCategory}
		d.RecommendedAction = ActionEscalate
	case "invalid_input", "evidence_invalid", "invalid_inventory":
		d.FailureClass = ClassInvalidData
		d.Codes = []string{failureCategory}
		d.RecommendedAction = ActionEscalate
	default:
		d.FailureClass = ClassAnalysis
		if failureCategory != "" {
			d.Codes = []string{failureCategory}
		} else {
			d.Codes = []string{"analysis_failed"}
		}
		d.RecommendedAction = ActionEscalate
	}
	_ = uuid.NewString() // keep uuid import used for future artifact ids
	return d
}
