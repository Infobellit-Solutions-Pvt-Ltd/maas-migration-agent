package sourcedesign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"sort"
	"unicode/utf8"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func canonicalInventory(ctx context.Context, input classic.Inventory, accountID int64) (classic.Inventory, error) {
	result, err := evidence.Normalize(ctx, input, accountID)
	if err != nil {
		if ctx.Err() != nil {
			return classic.Inventory{}, ctx.Err()
		}
		return classic.Inventory{}, ErrInvalidInput
	}
	return result, nil
}
func validXMLText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r != '\t' && r != '\n' && r != '\r' && (r < 0x20 || r == 0xfffe || r == 0xffff) {
			return false
		}
	}
	return true
}

// ValidateTopology checks facts and memberships before a renderer consumes them.
// Input ordering is not significant; no relationship may be synthesized.
func ValidateTopology(ctx context.Context, topology Topology) error {
	accountID := accountIDFromInventory(classic.Inventory{Resources: topology.Resources})
	inv := classic.Inventory{Resources: topology.Resources, Categories: topology.Categories, SubnetScope: hasSubnetScope(topology)}
	canonical, err := canonicalInventory(ctx, inv, accountID)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrInvalidTopology
	}
	if len(canonical.Resources) != len(topology.Resources) {
		return ErrInvalidTopology
	}
	expected, _, err := observedRelationships(ctx, canonical.Resources)
	if err != nil {
		return err
	}
	actual := append([]Relationship{}, topology.Relationships...)
	sort.Slice(actual, func(i, j int) bool {
		a, b := actual[i], actual[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		return a.Kind < b.Kind
	})
	if !reflect.DeepEqual(expected, actual) {
		return ErrInvalidTopology
	}
	known := make(map[string]bool, len(topology.Resources))
	for _, resource := range topology.Resources {
		known[ResourceKey(resource)] = true
	}
	for _, finding := range topology.Findings {
		if finding.Code == "" || finding.Message == "" || !validXMLText(finding.Code+finding.Message) || (finding.ResourceKey != "" && !known[finding.ResourceKey]) {
			return ErrInvalidTopology
		}
	}
	return nil
}

func validateBuiltTopology(ctx context.Context, inventory classic.Inventory, topology Topology) error {
	if err := ValidateTopology(ctx, topology); err != nil {
		return err
	}
	accountID := accountIDFromInventory(inventory)
	canonical, err := canonicalInventory(ctx, classic.Inventory{Resources: topology.Resources, Categories: topology.Categories, SubnetScope: inventory.SubnetScope}, accountID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(canonical.Resources, inventory.Resources) || !reflect.DeepEqual(canonical.Categories, inventory.Categories) {
		return ErrInvalidTopology
	}
	return nil
}

func inputHash(accountID int64, inventory classic.Inventory) (string, error) {
	return evidence.Hash(accountID, inventory)
}
func hashBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func hasSubnetScope(topology Topology) bool {
	for _, r := range topology.Resources {
		if r.Kind == "subnet" {
			return true
		}
	}
	for _, c := range topology.Categories {
		if c.Kind == "subnet" {
			return true
		}
	}
	return false
}
