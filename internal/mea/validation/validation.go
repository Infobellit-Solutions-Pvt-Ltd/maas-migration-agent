// Package validation runs deterministic post-sync readiness checks for MEA.
package validation

import (
	"context"
	"errors"
	"strings"
)

const (
	CheckBoot         = "BOOT"
	CheckConnectivity = "CONNECTIVITY"
	CheckService      = "SERVICE"
	CheckApplication  = "APPLICATION"

	Pass         = "PASS"
	Fail         = "FAIL"
	Inconclusive = "INCONCLUSIVE"

	Ready       = "READY"
	NotReady    = "NOT_READY"
	InconclusiveResult = "INCONCLUSIVE"
)

// Input is one VM readiness evaluation.
type Input struct {
	SourceVMID      string
	TargetVSIID     string
	RsyncStage      string
	RsyncStatus     string
	ForceFailChecks []string // check codes to force FAIL (tests)
	ForceInconcl    []string
}

// CheckResult is one category cell.
type CheckResult struct {
	Category string `json:"category"`
	Status   string `json:"status"`
	Evidence string `json:"evidence_ref,omitempty"`
}

// Report is readiness-report.v1 payload (without schema_version wrapper).
type Report struct {
	ProjectVMSource string        `json:"project_vm_id"`
	Result          string        `json:"result"`
	Checks          []CheckResult `json:"checks"`
}

// Runner executes boot/connectivity/service/application checks.
type Runner struct{}

// New returns a deterministic validation runner.
func New() *Runner { return &Runner{} }

// Evaluate runs all mandatory checks.
func (r *Runner) Evaluate(_ context.Context, in Input) (Report, error) {
	if strings.TrimSpace(in.SourceVMID) == "" {
		return Report{}, errors.New("source_vm_id required")
	}
	postOK := stageAtLeastPostcheck(in.RsyncStage) && isRsyncSuccessStatus(in.RsyncStatus)
	checks := []CheckResult{
		r.one(CheckBoot, in, postOK),
		r.one(CheckConnectivity, in, postOK),
		r.one(CheckService, in, postOK),
		r.one(CheckApplication, in, postOK),
	}
	result := Ready
	for _, c := range checks {
		if c.Status == Fail {
			result = NotReady
			break
		}
		if c.Status == Inconclusive && result == Ready {
			result = InconclusiveResult
		}
	}
	return Report{ProjectVMSource: in.SourceVMID, Result: result, Checks: checks}, nil
}

func (r *Runner) one(cat string, in Input, postOK bool) CheckResult {
	for _, f := range in.ForceFailChecks {
		if strings.EqualFold(f, cat) {
			return CheckResult{Category: cat, Status: Fail, Evidence: "forced_fail"}
		}
	}
	for _, f := range in.ForceInconcl {
		if strings.EqualFold(f, cat) {
			return CheckResult{Category: cat, Status: Inconclusive, Evidence: "forced_inconclusive"}
		}
	}
	if strings.TrimSpace(in.TargetVSIID) == "" {
		return CheckResult{Category: cat, Status: Inconclusive, Evidence: "missing_target_vsi"}
	}
	if !postOK {
		return CheckResult{Category: cat, Status: Fail, Evidence: "rsync_not_ready"}
	}
	return CheckResult{Category: cat, Status: Pass, Evidence: "mock_pass"}
}

func stageAtLeastPostcheck(stage string) bool {
	switch strings.TrimSpace(stage) {
	case "postcheck", "report":
		return true
	default:
		return false
	}
}

func isRsyncSuccessStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "SUCCEEDED", "PASSED", "COMPLETED":
		return true
	default:
		return false
	}
}
