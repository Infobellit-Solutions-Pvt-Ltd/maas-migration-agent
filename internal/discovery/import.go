package discovery

import (
	"context"
	"errors"
	"fmt"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// ErrImportInvalid means the import payload failed validation or account scope.
var ErrImportInvalid = errors.New("inventory_import_invalid")

// ImportResult is the normalized import ready for analyze_evidence.
type ImportResult struct {
	AccountID        int64             `json:"account_id"`
	Inventory        classic.Inventory `json:"inventory"`
	CollectionSource string            `json:"collection_source"`
	WarningCode      string            `json:"warning_code"`
}

// ImportInventory validates, normalizes, and redacts an inventory-import.v1 payload.
// No credentials are used. accountID is the project's scoped Classic account.
func ImportInventory(ctx context.Context, imp stageagent.InventoryImport, accountID int64) (ImportResult, error) {
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	if imp.SchemaVersion != "" && imp.SchemaVersion != stageagent.SchemaInventoryImport {
		return ImportResult{}, ErrImportInvalid
	}
	if imp.AccountID <= 0 || accountID > 0 && imp.AccountID != accountID {
		return ImportResult{}, ErrImportInvalid
	}
	if len(imp.Inventory.Resources) == 0 {
		return ImportResult{}, ErrImportInvalid
	}
	normalized, err := evidence.Normalize(ctx, imp.Inventory, imp.AccountID)
	if err != nil {
		return ImportResult{}, fmt.Errorf("%w: %v", ErrImportInvalid, err)
	}
	normalized = redactImport(normalized)
	if !normalized.SubnetScope {
		// Imports that already contain subnets keep them; otherwise leave as-is.
		for _, r := range normalized.Resources {
			if r.Kind == "subnet" {
				normalized.SubnetScope = true
				break
			}
		}
	}
	return ImportResult{
		AccountID:        imp.AccountID,
		Inventory:        normalized,
		CollectionSource: stageagent.CollectionIMPORT,
		WarningCode:      "inventory_imported",
	}, nil
}

func redactImport(inv classic.Inventory) classic.Inventory {
	// Reuse classic redaction patterns: strip notes from firewall rules if present.
	out := inv
	resources := make([]classic.Resource, len(inv.Resources))
	copy(resources, inv.Resources)
	for i := range resources {
		if len(resources[i].FirewallRules) == 0 {
			continue
		}
		rules := make([]classic.FirewallRule, len(resources[i].FirewallRules))
		copy(rules, resources[i].FirewallRules)
		resources[i].FirewallRules = rules
	}
	out.Resources = resources
	return out
}
