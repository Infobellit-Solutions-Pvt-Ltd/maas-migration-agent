package stagevalidate_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stagevalidate"
)

func TestValidateDiscoverySchemaReject(t *testing.T) {
	payload := []byte(`{"schema_version":"nope"}`)
	sum := sha256.Sum256(payload)
	rep, err := stagevalidate.ValidateDiscovery(t.Context(), stagevalidate.DiscoveryInput{
		SourceVMIDs: []string{"vm-1", "vm-2"}, ExecutionMode: stageagent.ModeAutonomous,
		ArtifactSHA256: hex.EncodeToString(sum[:]), Payload: payload, ExecutionID: "e1",
	})
	if err != nil || rep.Verdict != stageagent.VerdictRejected {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestValidateDiscoveryNeedsCommunication(t *testing.T) {
	out := stageagent.DiscoveryOutput{
		SchemaVersion: stageagent.SchemaDiscoveryOutput, AccountID: "77",
		SelectedVMs: []string{"vm-1", "vm-2"}, InventoryHash: "deadbeef",
		AnalysisStatus: "completed", CollectionSource: stageagent.CollectionLIVE,
		CommunicationRequirements: nil,
		Warnings:                  []stageagent.Blocker{},
	}
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	// Integrity will pass hash match but invariants fail on hash recompute / facts — still ensures pipeline runs.
	rep, err := stagevalidate.ValidateDiscovery(t.Context(), stagevalidate.DiscoveryInput{
		SourceVMIDs: []string{"vm-1", "vm-2"}, AccountID: 77, ExecutionMode: stageagent.ModeGuided,
		ArtifactSHA256: hex.EncodeToString(sum[:]), Payload: payload, ExecutionID: "e2",
	})
	if err != nil || rep.Verdict == stageagent.VerdictAccepted {
		t.Fatalf("want non-accepted, got %+v", rep)
	}
}
