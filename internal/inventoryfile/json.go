package inventoryfile

import (
	"encoding/json"
	"fmt"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func parseJSON(data []byte, accountIDOverride int64) (stageagent.InventoryImport, error) {
	var asImport stageagent.InventoryImport
	if err := json.Unmarshal(data, &asImport); err == nil && (asImport.SchemaVersion == stageagent.SchemaInventoryImport || len(asImport.Inventory.Resources) > 0) {
		if asImport.SchemaVersion == "" {
			asImport.SchemaVersion = stageagent.SchemaInventoryImport
		}
		if asImport.ExportedAt == "" {
			asImport.ExportedAt = defaultExportedAt()
		}
		stampAccount(&asImport, accountIDOverride)
		if asImport.AccountID <= 0 {
			return stageagent.InventoryImport{}, fmt.Errorf("%w: account_id required", ErrInvalid)
		}
		asImport.Inventory = finalizeInventory(asImport.Inventory)
		return asImport, nil
	}

	var asResult discovery.Result
	if err := json.Unmarshal(data, &asResult); err == nil && len(asResult.Inventory.Resources) > 0 {
		id := accountIDOverride
		if id <= 0 {
			id = asResult.AccountID
		}
		imp := stageagent.InventoryImport{
			SchemaVersion: stageagent.SchemaInventoryImport,
			AccountID:     id,
			ExportedAt:    defaultExportedAt(),
			Inventory:     finalizeInventory(asResult.Inventory),
		}
		stampAccount(&imp, id)
		if imp.AccountID <= 0 {
			return stageagent.InventoryImport{}, fmt.Errorf("%w: account_id required", ErrInvalid)
		}
		return imp, nil
	}

	var asInv classic.Inventory
	if err := json.Unmarshal(data, &asInv); err == nil && len(asInv.Resources) > 0 {
		if accountIDOverride <= 0 {
			return stageagent.InventoryImport{}, fmt.Errorf("%w: account_id required", ErrInvalid)
		}
		imp := stageagent.InventoryImport{
			SchemaVersion: stageagent.SchemaInventoryImport,
			AccountID:     accountIDOverride,
			ExportedAt:    defaultExportedAt(),
			Inventory:     finalizeInventory(asInv),
		}
		stampAccount(&imp, accountIDOverride)
		return imp, nil
	}

	return stageagent.InventoryImport{}, fmt.Errorf("%w: unrecognized json inventory", ErrInvalid)
}
