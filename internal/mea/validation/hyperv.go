package validation

import (
	"context"
	"errors"
	"strings"
)

const (
	CheckDisk = "DISK"
)

// HyperVInput is one Hyper-V pilot VM readiness evaluation.
type HyperVInput struct {
	SourceVMID       string
	TargetHyperVVMID string
	MigrateStatus    string
	ConvertedDisks   []string
	HasAppEvidence   bool
	ForceFailChecks  []string
	ForceInconcl     []string
}

// EvaluateHyperV runs mandatory BOOT, DISK, CONNECTIVITY, APPLICATION checks.
// Missing application evidence yields APPLICATION=INCONCLUSIVE (never fake READY).
func (r *Runner) EvaluateHyperV(_ context.Context, in HyperVInput) (Report, error) {
	if strings.TrimSpace(in.SourceVMID) == "" {
		return Report{}, errors.New("source_vm_id required")
	}
	migratedOK := strings.EqualFold(in.MigrateStatus, "SUCCEEDED")
	checks := []CheckResult{
		r.hypervOne(CheckBoot, in, migratedOK),
		r.hypervOne(CheckDisk, in, migratedOK),
		r.hypervOne(CheckConnectivity, in, migratedOK),
		r.hypervOne(CheckApplication, in, migratedOK),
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

func (r *Runner) hypervOne(cat string, in HyperVInput, migratedOK bool) CheckResult {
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
	if strings.TrimSpace(in.TargetHyperVVMID) == "" {
		return CheckResult{Category: cat, Status: Inconclusive, Evidence: "missing_target_hyperv_vm"}
	}
	if !migratedOK {
		return CheckResult{Category: cat, Status: Fail, Evidence: "starwind_migrate_not_succeeded"}
	}
	if cat == CheckDisk && len(in.ConvertedDisks) == 0 {
		return CheckResult{Category: cat, Status: Fail, Evidence: "no_converted_vhdx_disks"}
	}
	if cat == CheckApplication && !in.HasAppEvidence {
		return CheckResult{Category: cat, Status: Inconclusive, Evidence: "missing_application_health_evidence"}
	}
	return CheckResult{Category: cat, Status: Pass, Evidence: "hyperv_check_pass"}
}
