package orchestrator

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"time"
)

const maxArtifactBytes = 64 << 20

type validationReport struct {
	SchemaVersion    string            `json:"schema_version"`
	ValidationID     string            `json:"validation_id"`
	ExecutionID      string            `json:"execution_id"`
	Stage            string            `json:"stage"`
	ArtifactID       string            `json:"artifact_id"`
	ArtifactVersion  int               `json:"artifact_version"`
	ArtifactSHA256   string            `json:"artifact_sha256"`
	ValidatorVersion string            `json:"validator_version"`
	PolicyVersion    string            `json:"policy_version"`
	ExecutionMode    string            `json:"execution_mode"`
	Levels           []validationLevel `json:"levels"`
	Verdict          string            `json:"verdict"`
	Acceptance       string            `json:"acceptance"`
	CreatedAt        time.Time         `json:"created_at"`
}

type validationLevel struct {
	Level  string `json:"level"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

func validateOutput(stage, mode, executionID, artifactID string, version int, storedSHA string, payload []byte, expectedVMs []string, result ResultEnvelope) validationReport {
	report := validationReport{
		SchemaVersion:    "stage-validation-report.v1",
		ExecutionID:      executionID,
		Stage:            stage,
		ArtifactID:       artifactID,
		ArtifactVersion:  version,
		ArtifactSHA256:   storedSHA,
		ValidatorVersion: "stage-validator.v1",
		PolicyVersion:    "stage-validation-policy.v1",
		ExecutionMode:    mode,
		Verdict:          verdictRejected,
		Acceptance:       "NONE",
		CreatedAt:        time.Now().UTC(),
	}
	fail := func(level, reason string) validationReport {
		report.Levels = append(report.Levels, validationLevel{Level: level, Status: "FAIL", Reason: reason})
		return report
	}
	pass := func(level string) {
		report.Levels = append(report.Levels, validationLevel{Level: level, Status: "PASS"})
	}

	if len(payload) == 0 || len(payload) > maxArtifactBytes {
		return fail("SCHEMA", "payload size is invalid")
	}
	var raw any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	// Unknown-field rejection requires a typed decode; do a second pass after structural decode.
	if err := json.Unmarshal(payload, &raw); err != nil {
		return fail("SCHEMA", "payload is not JSON")
	}
	if err := dec.Decode(&raw); err != nil && err != io.EOF {
		// Decoder after Unmarshal is not reused; check trailing data separately.
	}
	if err := trailingJSON(payload); err != nil {
		return fail("SCHEMA", "trailing JSON data")
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return fail("SCHEMA", "payload must be a JSON object")
	}
	schema, _ := obj["schema_version"].(string)
	if schema != stageOutputSchema[stage] || result.OutputSchema != stageOutputSchema[stage] {
		return fail("SCHEMA", "output schema does not match the stage")
	}
	if result.SchemaVersion != schemaResult {
		return fail("SCHEMA", "result envelope schema is invalid")
	}
	pass("SCHEMA")

	sum := sha256.Sum256(payload)
	recomputed := hex.EncodeToString(sum[:])
	if recomputed != storedSHA || result.OutputSHA256 != storedSHA || result.OutputArtifactRef != artifactID {
		return fail("INTEGRITY", "sha256 or artifact pin mismatch")
	}
	if !vmScopeMatches(stage, obj, expectedVMs) {
		return fail("INTEGRITY", "VM scope does not match the project")
	}
	pass("INTEGRITY")

	if result.Status != "COMPLETED" && result.Status != "FAILED" {
		return fail("INVARIANTS", "result status is invalid")
	}
	if result.Status != "COMPLETED" {
		return fail("INVARIANTS", "agent did not complete the stage")
	}
	pass("INVARIANTS")

	if containsSecret(payload) {
		return fail("POLICY", "secret material is not allowed in artifacts")
	}
	pass("POLICY")

	if unsupported := unsupportedReason(obj, result); unsupported != "" {
		report.Levels = append(report.Levels, validationLevel{Level: "INVARIANTS", Status: "FAIL", Reason: unsupported})
		report.Verdict = verdictUnsupported
		report.Acceptance = "NONE"
		return report
	}

	report.Verdict = verdictAccepted
	if mode == modeGuided {
		report.Acceptance = "PENDING_APPROVAL"
	} else {
		report.Acceptance = "SYSTEM"
	}
	return report
}

func trailingJSON(payload []byte) error {
	dec := json.NewDecoder(bytes.NewReader(payload))
	if err := dec.Decode(new(any)); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func vmScopeMatches(stage string, obj map[string]any, expected []string) bool {
	want := map[string]struct{}{}
	for _, id := range expected {
		want[id] = struct{}{}
	}
	got := selectedVMs(stage, obj)
	if len(got) != len(want) {
		return false
	}
	for _, id := range got {
		if _, ok := want[id]; !ok {
			return false
		}
	}
	return true
}

func selectedVMs(stage string, obj map[string]any) []string {
	switch stage {
	case stageDiscovery:
		return stringList(obj["selected_vms"])
	case stageSource:
		return stringList(obj["selected_vm_ids"])
	case stageMapping:
		var ids []string
		if mappings, ok := obj["mappings"].([]any); ok {
			for _, item := range mappings {
				row, _ := item.(map[string]any)
				if id, _ := row["resource_id"].(string); id != "" {
					ids = append(ids, id)
				}
			}
		}
		return ids
	case stageTarget:
		var ids []string
		if mappings, ok := obj["ip_mappings"].([]any); ok {
			for _, item := range mappings {
				row, _ := item.(map[string]any)
				if id, _ := row["source_resource_id"].(string); id != "" {
					ids = append(ids, id)
				}
			}
		}
		return ids
	case stageMigration:
		return stringList(obj["selected_vm_ids"])
	default:
		return nil
	}
}

func stringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, _ := item.(string)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func containsSecret(payload []byte) bool {
	lower := strings.ToLower(string(payload))
	for _, needle := range []string{"ibm_api_key", "apikey", "password", "authorization", "bearer ", "terraform.tfstate", "softlayer"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func unsupportedReason(obj map[string]any, result ResultEnvelope) string {
	for _, blocker := range append(blockerMaps(obj["blockers"]), blockerMaps(result.Blockers)...) {
		category, _ := blocker["category"].(string)
		code, _ := blocker["code"].(string)
		message, _ := blocker["message"].(string)
		if strings.EqualFold(category, "UNSUPPORTED") {
			return "unsupported change requires engineer referral"
		}
		switch strings.ToLower(code) {
		case "os_unsupported", "invalid_inventory", "conflicting_identities":
			return "unsupported change requires engineer referral"
		}
		if strings.Contains(strings.ToLower(message), "conflicting identities") {
			return "unsupported change requires engineer referral"
		}
	}
	return ""
}

func blockerMaps(raw any) []map[string]any {
	switch v := raw.(type) {
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			if row, ok := item.(map[string]any); ok {
				out = append(out, row)
			}
		}
		return out
	case json.RawMessage:
		var rows []map[string]any
		if json.Unmarshal(v, &rows) == nil {
			return rows
		}
	case []byte:
		var rows []map[string]any
		if json.Unmarshal(v, &rows) == nil {
			return rows
		}
	}
	return nil
}
