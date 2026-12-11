package discovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestDeriveCommunicationNeedsInput(t *testing.T) {
	r := DeriveCommunication(nil, false, classic.Inventory{}, []string{"vm-1", "vm-2"})
	if len(r.Blockers) == 0 || r.Blockers[0].Code != "communication_missing" {
		t.Fatalf("%+v", r)
	}
}

func TestDeriveCommunicationConfirmedAbsent(t *testing.T) {
	r := DeriveCommunication(nil, true, classic.Inventory{}, []string{"vm-1", "vm-2"})
	if len(r.Requirements) != 0 || !r.ConfirmedAbsent {
		t.Fatalf("%+v", r)
	}
}

func TestDeriveCommunicationFromOperatorInputs(t *testing.T) {
	r := DeriveCommunication([]stageagent.CommunicationInput{{
		From: "vm-1", To: "vm-2", Protocol: "tcp", Port: 8080, Purpose: "api",
	}}, false, classic.Inventory{}, []string{"vm-1", "vm-2"})
	if len(r.Requirements) != 1 || r.Requirements[0].EvidenceRef == "" || len(r.Blockers) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestDeriveCommunicationFromImportFixtureWithComms(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "discovery_import_with_comms.json"))
	if err != nil {
		t.Skip(err)
	}
	var imp stageagent.InventoryImport
	if json.Unmarshal(data, &imp) != nil {
		t.Fatal("bad fixture json")
	}
	r := DeriveCommunication(nil, false, imp.Inventory, []string{"vm-111", "vm-222"})
	if len(r.Blockers) != 0 || len(r.Requirements) < 2 {
		t.Fatalf("%+v", r)
	}
}
