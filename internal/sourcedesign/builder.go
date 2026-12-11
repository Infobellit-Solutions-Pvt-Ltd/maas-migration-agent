package sourcedesign

import (
	"context"
	"sort"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// TopologyBuilder applies Go rules only; it has no provider, model or filesystem access.
type TopologyBuilder struct{}

// NewBuilder constructs the deterministic inventory-to-topology builder.
func NewBuilder() *TopologyBuilder { return &TopologyBuilder{} }

// Build copies facts and derives relationships only from explicit resource references.
func (*TopologyBuilder) Build(ctx context.Context, inventory classic.Inventory) (Topology, error) {
	accountID := accountIDFromInventory(inventory)
	canonical, err := canonicalInventory(ctx, inventory, accountID)
	if err != nil {
		return Topology{}, err
	}
	relationships, _, err := observedRelationships(ctx, canonical.Resources)
	if err != nil {
		return Topology{}, err
	}
	if accountID == 0 {
		for _, r := range canonical.Resources {
			if r.AccountID > 0 {
				accountID = r.AccountID
				break
			}
		}
	}
	findings, review, err := evidence.Evaluate(ctx, accountID, canonical, evidence.Assisted)
	if err != nil {
		return Topology{}, ErrInvalidInput
	}
	sortFindings(findings)
	return Topology{Review: review, Resources: canonical.Resources, Categories: canonical.Categories, Relationships: relationships, Findings: findings}, nil
}

func observedRelationships(ctx context.Context, resources []classic.Resource) ([]Relationship, []Finding, error) {
	known := make(map[string]classic.Resource, len(resources))
	for _, resource := range resources {
		known[ResourceKey(resource)] = resource
	}
	relationships := []Relationship{}
	findings := []Finding{}
	for _, resource := range resources {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		refs := []struct {
			ids  []string
			kind string
		}{
			{resource.VLANIDs, "vlan"},
			{resource.StorageVolumeIDs, "storage"},
		}
		for _, attachment := range resource.Attachments {
			if _, exists := known[attachment.Kind+":"+attachment.ID]; exists {
				rel := Relationship{From: ResourceKey(resource), To: attachment.Kind + ":" + attachment.ID, Kind: attachment.Relation}
				if resource.Origin == OriginUSER {
					rel.Origin = OriginUSER
				}
				relationships = append(relationships, rel)
			}
		}
		for _, ref := range refs {
			for _, id := range ref.ids {
				targetKey := ref.kind + ":" + id
				target, exists := known[targetKey]
				if !exists {
					findings = append(findings, Finding{Code: "missing_reference", ResourceKey: ResourceKey(resource), Message: "Referenced " + targetKey + " was not discovered; no relationship drawn"})
					continue
				}
				if targetKey == ResourceKey(resource) {
					return nil, nil, ErrInvalidInput
				}
				relationshipKind := ref.kind + "_membership"
				if ref.kind == "storage" {
					relationshipKind = "storage_volume_membership"
				}
				rel := Relationship{From: ResourceKey(resource), To: targetKey, Kind: relationshipKind}
				if resource.Origin == OriginUSER {
					rel.Origin = OriginUSER
				}
				relationships = append(relationships, rel)
				if resource.DataCenter != "" && target.DataCenter != "" && resource.DataCenter != target.DataCenter {
					findings = append(findings, Finding{Code: "location_conflict", ResourceKey: ResourceKey(resource), Message: "Observed membership references a different datacenter; placement requires review"})
				}
			}
		}
	}
	sort.Slice(relationships, func(i, j int) bool {
		a, b := relationships[i], relationships[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		return a.Kind < b.Kind
	})
	return relationships, findings, nil
}

func sortFindings(findings []Finding) {
	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		if a.ResourceKey != b.ResourceKey {
			return a.ResourceKey < b.ResourceKey
		}
		return a.Message < b.Message
	})
}
