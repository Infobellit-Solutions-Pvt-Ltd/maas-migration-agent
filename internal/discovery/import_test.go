package discovery

import (
	"errors"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestImportInventoryAccountScope(t *testing.T) {
	imp := stageagent.InventoryImport{
		SchemaVersion: stageagent.SchemaInventoryImport,
		AccountID:     99,
		ExportedAt:    "2026-12-01T09:00:00Z",
		Inventory:     fixture(),
	}
	_, err := ImportInventory(t.Context(), imp, 77)
	if !errors.Is(err, ErrImportInvalid) {
		t.Fatalf("want account mismatch, got %v", err)
	}
}

func TestImportInventoryOK(t *testing.T) {
	inv := fixture()
	imp := stageagent.InventoryImport{
		SchemaVersion: stageagent.SchemaInventoryImport,
		AccountID:     77,
		ExportedAt:    "2026-12-01T09:00:00Z",
		Inventory:     inv,
	}
	out, err := ImportInventory(t.Context(), imp, 77)
	if err != nil || out.CollectionSource != stageagent.CollectionIMPORT || out.WarningCode != "inventory_imported" {
		t.Fatalf("%+v %v", out, err)
	}
}
