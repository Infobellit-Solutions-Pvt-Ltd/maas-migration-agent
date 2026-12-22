// Package stagevalidate runs Orchestrator output validation pipelines.
package stagevalidate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/google/uuid"
)

const (
	ValidatorVersion = "stage-validator.v1"
	PolicyVersion    = "stage-validation-policy.v1"
)

// Level status.
const (
	LevelPass = "PASS"
	LevelFail = "FAIL"
)

// Report is stage-validation-report.v1.
type Report struct {
	SchemaVersion    string    `json:"schema_version"`
	ValidationID     string    `json:"validation_id"`
	ExecutionID      string    `json:"execution_id"`
	Stage            string    `json:"stage"`
	ArtifactID       string    `json:"artifact_id"`
	ArtifactVersion  int       `json:"artifact_version"`
	ArtifactSHA256   string    `json:"artifact_sha256"`
	ValidatorVersion string    `json:"validator_version"`
	PolicyVersion    string    `json:"policy_version"`
	ExecutionMode    string    `json:"execution_mode"`
	Levels           []Level   `json:"levels"`
	Verdict          string    `json:"verdict"`
	Acceptance       string    `json:"acceptance"`
	CreatedAt        time.Time `json:"created_at"`
}

// Level is one validation pipeline level.
type Level struct {
	Level  string  `json:"level"`
	Status string  `json:"status"`
	Checks []Check `json:"checks,omitempty"`
}

// Check is one invariant check.
type Check struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	BlockerCode string `json:"blocker_code,omitempty"`
}

// DiscoveryInput holds facts the validator recomputes against.
type DiscoveryInput struct {
	SourceVMIDs     []string
	AccountID       int64
	ExecutionMode   string
	ArtifactID      string
	ArtifactVersion int
	ArtifactSHA256  string
	ExecutionID     string
	Payload         []byte
}

// ValidateDiscovery runs SCHEMA → INTEGRITY → INVARIANTS → POLICY for Discovery.
func ValidateDiscovery(ctx context.Context, in DiscoveryInput) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	rep := Report{
		SchemaVersion:    stageagent.SchemaStageValidation,
		ValidationID:     uuid.NewString(),
		ExecutionID:      in.ExecutionID,
		Stage:            stageagent.StageDiscovery,
		ArtifactID:       in.ArtifactID,
		ArtifactVersion:  in.ArtifactVersion,
		ArtifactSHA256:   in.ArtifactSHA256,
		ValidatorVersion: ValidatorVersion,
		PolicyVersion:    PolicyVersion,
		ExecutionMode:    in.ExecutionMode,
		CreatedAt:        time.Now().UTC(),
		Acceptance:       stageagent.AcceptanceNone,
	}

	// SCHEMA
	var out stageagent.DiscoveryOutput
	if err := json.Unmarshal(in.Payload, &out); err != nil || out.SchemaVersion != stageagent.SchemaDiscoveryOutput {
		rep.Levels = []Level{{Level: "SCHEMA", Status: LevelFail}}
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	if len(in.Payload) > 64<<20 {
		rep.Levels = []Level{{Level: "SCHEMA", Status: LevelFail}}
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "SCHEMA", Status: LevelPass})

	// INTEGRITY
	sum := sha256.Sum256(in.Payload)
	if hex.EncodeToString(sum[:]) != in.ArtifactSHA256 {
		rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	if in.AccountID > 0 && out.AccountID != "" && out.AccountID != strconv.FormatInt(in.AccountID, 10) {
		rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelPass})

	// INVARIANTS
	var checks []Check
	var verdict string
	if out.Platform == stageagent.PlatformVMware {
		checks, verdict = vmwareDiscoveryInvariants(out, in.SourceVMIDs)
	} else {
		checks, verdict = discoveryInvariants(out, in.SourceVMIDs)
	}
	status := LevelPass
	for _, c := range checks {
		if c.Status == LevelFail {
			status = LevelFail
			break
		}
	}
	rep.Levels = append(rep.Levels, Level{Level: "INVARIANTS", Status: status, Checks: checks})
	if status == LevelFail {
		rep.Verdict = verdict
		return rep, nil
	}

	// POLICY — secret scan (lightweight)
	if looksLikeSecret(string(in.Payload)) {
		rep.Levels = append(rep.Levels, Level{Level: "POLICY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "POLICY", Status: LevelPass})
	rep.Verdict = stageagent.VerdictAccepted
	if in.ExecutionMode == stageagent.ModeAutonomous {
		rep.Acceptance = stageagent.AcceptanceSystem
	} else {
		rep.Acceptance = stageagent.AcceptancePendingApproval
	}
	return rep, nil
}

func discoveryInvariants(out stageagent.DiscoveryOutput, sourceVMIDs []string) ([]Check, string) {
	checks := []Check{}
	fail := func(id, code string) {
		checks = append(checks, Check{ID: id, Status: LevelFail, BlockerCode: code})
	}
	pass := func(id string) { checks = append(checks, Check{ID: id, Status: LevelPass}) }

	accountID, _ := strconv.ParseInt(out.AccountID, 10, 64)
	hash, err := evidence.Hash(accountID, out.Inventory)
	if err != nil || hash != out.InventoryHash {
		fail("disc.inventory_hash", "inventory_hash_mismatch")
	} else {
		pass("disc.inventory_hash")
	}

	if out.AnalysisStatus != "completed" {
		fail("disc.analysis_status", "analysis_incomplete")
	} else {
		pass("disc.analysis_status")
	}

	if hasBlockerFindings(out) {
		fail("disc.no_blockers", "blocker_findings")
	} else {
		pass("disc.no_blockers")
	}

	if !sameVMSet(out.SelectedVMs, sourceVMIDs) {
		fail("disc.selected_vms", "selected_vms_mismatch")
	} else {
		pass("disc.selected_vms")
	}

	for _, id := range sourceVMIDs {
		if !vmHasRequiredFacts(out.Inventory, id) {
			fail("disc.vm_facts", "vm_facts_incomplete")
			break
		}
	}
	if lastPass(checks, "disc.vm_facts") {
		pass("disc.vm_facts")
	}

	if !subnetsLinked(out.Inventory) {
		fail("disc.subnets", "subnet_vlan_missing")
	} else {
		pass("disc.subnets")
	}

	if !firewallOK(out) {
		fail("disc.firewalls", "firewall_missing")
	} else {
		pass("disc.firewalls")
	}

	verdict := stageagent.VerdictRejected
	if len(out.CommunicationRequirements) == 0 {
		confirmed := false
		for _, w := range out.Warnings {
			if w.Code == "no_communication_confirmed" {
				confirmed = true
				break
			}
		}
		if !confirmed {
			fail("disc.communication", "communication_missing")
			verdict = stageagent.VerdictNeedsInput
		} else {
			pass("disc.communication")
		}
	} else {
		ok := true
		for _, r := range out.CommunicationRequirements {
			if r.EvidenceRef == "" {
				ok = false
				break
			}
		}
		if !ok {
			fail("disc.communication", "communication_missing_evidence")
			verdict = stageagent.VerdictNeedsInput
		} else {
			pass("disc.communication")
		}
	}

	if out.CollectionSource == stageagent.CollectionIMPORT {
		found := false
		for _, w := range out.Warnings {
			if w.Code == "inventory_imported" {
				found = true
				break
			}
		}
		if !found {
			fail("disc.import_warning", "inventory_imported_missing")
		} else {
			pass("disc.import_warning")
		}
	}

	for _, c := range checks {
		if c.Status == LevelFail {
			if c.BlockerCode == "communication_missing" || c.BlockerCode == "communication_missing_evidence" {
				return checks, stageagent.VerdictNeedsInput
			}
			if c.BlockerCode == "blocker_findings" {
				return checks, stageagent.VerdictUnsupported
			}
			return checks, stageagent.VerdictRejected
		}
	}
	_ = verdict
	return checks, stageagent.VerdictAccepted
}

func hasBlockerFindings(out stageagent.DiscoveryOutput) bool {
	for _, b := range out.Blockers {
		if b.Severity == stageagent.SeverityBlocker && b.Code != "communication_missing" {
			return true
		}
	}
	for _, f := range out.Findings {
		if f.Severity == evidence.Blocker {
			return true
		}
	}
	return false
}

func sameVMSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, x := range a {
		m[normalizeID(x)]++
	}
	for _, x := range b {
		m[normalizeID(x)]--
		if m[normalizeID(x)] < 0 {
			return false
		}
	}
	return true
}

func normalizeID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "vm-")
	return id
}

func vmHasRequiredFacts(inv classic.Inventory, vmID string) bool {
	id := normalizeID(vmID)
	for _, r := range inv.Resources {
		if (r.Kind == "vm" || r.Kind == "virtual_guest") && normalizeID(r.ID) == id {
			hasDisk := len(r.Disks) > 0
			hasCPU := (r.CPU != nil && *r.CPU > 0) || r.ProcessorCount != nil || len(r.Processors) > 0
			hasMem := r.MemoryMB != nil && *r.MemoryMB > 0
			hasOS := r.OS != ""
			hasVLAN := len(r.VLANIDs) > 0
			hasIP := r.PrivateIP != "" || r.PublicIP != ""
			return hasDisk && hasCPU && hasMem && hasOS && hasVLAN && hasIP
		}
	}
	return false
}

func subnetsLinked(inv classic.Inventory) bool {
	hasSubnet := false
	for _, r := range inv.Resources {
		if r.Kind != "subnet" {
			continue
		}
		hasSubnet = true
		if len(r.VLANIDs) == 0 {
			return false
		}
	}
	// If collection included subnets, require at least one; if none present, fail.
	if inv.SubnetScope {
		return hasSubnet
	}
	return hasSubnet
}

func firewallOK(out stageagent.DiscoveryOutput) bool {
	for _, w := range out.Warnings {
		if w.Code == "no_firewall_observed" {
			return true
		}
	}
	for _, r := range out.Inventory.Resources {
		if r.Kind == "firewall" {
			return true
		}
	}
	// No firewall and no warning → still allow with warning expectation; mark fail.
	return false
}

func lastPass(checks []Check, id string) bool {
	for _, c := range checks {
		if c.ID == id {
			return false
		}
	}
	return true
}

func looksLikeSecret(s string) bool {
	needles := []string{"\"api_key\"", "\"password\"", "BEGIN RSA PRIVATE KEY", "ibmcloud_api_key"}
	lower := strings.ToLower(s)
	for _, n := range needles {
		if strings.Contains(lower, strings.ToLower(n)) {
			return true
		}
	}
	return false
}
