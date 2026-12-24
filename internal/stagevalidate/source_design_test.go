package stagevalidate_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stagevalidate"
)

func TestValidateSourceDesignAccepts(t *testing.T) {
	cpu, mem := 2, 4096
	cap := 100.0
	invHash := "abc123"
	ov := stageagent.Overlay{}
	ovHash, _ := sourcedesign.HashOverlay(ov)
	inputHash := sourcedesign.ComposeInputHash(invHash, ovHash)
	out := stageagent.SourceDesignOutput{
		SchemaVersion:  stageagent.SchemaSourceDesignOutput,
		InputHash:      inputHash,
		OverlayHash:    ovHash,
		SelectedVMIDs:  []string{"vm-111", "vm-222"},
		Review:         stageagent.ReviewDTO{ArtifactHash: "diagsha"},
		DiagramSHA256:  "diagsha",
		OverlayApplied: []stageagent.OverlayApplied{},
		Findings: []stageagent.FindingDTO{{
			Code: "storage_attachment_unverified", ResourceKey: "vm:111", Message: "unverified", Severity: "warning",
		}, {
			Code: "storage_attachment_unverified", ResourceKey: "vm:222", Message: "unverified", Severity: "warning",
		}},
		Topology: stageagent.SourceDesignTopology{
			Resources: []classic.Resource{
				{Kind: "vm", ID: "111", PrivateIP: "10.0.0.1", VLANIDs: []string{"2"}, Disks: []classic.Disk{{ID: "d1", CapacityGB: &cap}}, CPU: &cpu, MemoryMB: &mem},
				{Kind: "vm", ID: "222", PrivateIP: "10.0.0.2", VLANIDs: []string{"2"}, Disks: []classic.Disk{{ID: "d2", CapacityGB: &cap}}, CPU: &cpu, MemoryMB: &mem},
				{Kind: "vlan", ID: "2"},
				{Kind: "subnet", ID: "31", VLANIDs: []string{"2"}},
			},
			Relationships: []stageagent.RelationshipDTO{
				{From: "vm:111", To: "vlan:2", Kind: "vlan_membership"},
				{From: "vm:222", To: "vlan:2", Kind: "vlan_membership"},
			},
		},
		ArtifactHashes: map[string]string{"diagram": "diagsha"},
	}
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := stagevalidate.ValidateSourceDesign(t.Context(), stagevalidate.SourceDesignInput{
		SourceVMIDs: []string{"vm-111", "vm-222"}, ExecutionMode: stageagent.ModeGuided,
		ArtifactID: "a1", ArtifactVersion: 1, ArtifactSHA256: hex.EncodeToString(sum[:]),
		ExecutionID: "e1", Payload: payload, DiscoveryInventoryHash: invHash, Overlay: ov, DiagramSHA256: "diagsha",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict=%s levels=%+v", rep.Verdict, rep.Levels)
	}
}
