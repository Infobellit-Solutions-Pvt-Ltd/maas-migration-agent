package orchestrator

import (
	"encoding/json"
	"testing"
)

func TestValidateOutputAcceptsMatchingDiscovery(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"schema_version": "discovery-output.v1",
		"selected_vms":   []string{"vm-111", "vm-222"},
	})
	sum := HashPayload(payload)
	result := ResultEnvelope{
		SchemaVersion: schemaResult, Status: "COMPLETED", OutputSchema: "discovery-output.v1",
		OutputArtifactRef: "art-1", OutputSHA256: sum,
	}
	report := validateOutput(stageDiscovery, modeAutonomous, "exec-1", "art-1", 1, sum, payload, []string{"vm-111", "vm-222"}, result)
	if report.Verdict != verdictAccepted || report.Acceptance != "SYSTEM" {
		t.Fatalf("verdict=%s acceptance=%s levels=%v", report.Verdict, report.Acceptance, report.Levels)
	}
}

func TestValidateOutputRejectsHashAndScopeMismatch(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"schema_version": "discovery-output.v1",
		"selected_vms":   []string{"vm-111", "vm-333"},
	})
	sum := HashPayload(payload)
	result := ResultEnvelope{
		SchemaVersion: schemaResult, Status: "COMPLETED", OutputSchema: "discovery-output.v1",
		OutputArtifactRef: "art-1", OutputSHA256: "deadbeef",
	}
	report := validateOutput(stageDiscovery, modeGuided, "exec-1", "art-1", 1, sum, payload, []string{"vm-111", "vm-222"}, result)
	if report.Verdict != verdictRejected {
		t.Fatalf("expected REJECTED, got %s", report.Verdict)
	}
}

func TestValidateOutputMarksUnsupportedBlockers(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"schema_version": "discovery-output.v1",
		"selected_vms":   []string{"vm-111", "vm-222"},
		"blockers": []map[string]any{{
			"code": "os_unsupported", "severity": "blocker", "category": "UNSUPPORTED",
			"message": "operating system is unsupported", "resolvable_by": "ENGINEER",
		}},
	})
	sum := HashPayload(payload)
	result := ResultEnvelope{
		SchemaVersion: schemaResult, Status: "COMPLETED", OutputSchema: "discovery-output.v1",
		OutputArtifactRef: "art-1", OutputSHA256: sum, Blockers: json.RawMessage(`[{"code":"os_unsupported","category":"UNSUPPORTED"}]`),
	}
	report := validateOutput(stageDiscovery, modeGuided, "exec-1", "art-1", 1, sum, payload, []string{"vm-111", "vm-222"}, result)
	if report.Verdict != verdictUnsupported {
		t.Fatalf("expected UNSUPPORTED, got %s levels=%v", report.Verdict, report.Levels)
	}
}
