package classic

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

const maxDatacenters = 10000

type providerLocation struct {
	ID   int64
	Name string
}

func needsDatacenterCatalogue(rows []providerResource) bool {
	for _, row := range rows {
		if row.BillingItem.Location.ID > 0 {
			return true
		}
	}
	return false
}

// datacenterCatalogue runs at most once per storage collection. The endpoint
// returns all datacenters; it does not advertise result-limit pagination.
func (c *Client) datacenterCatalogue(ctx context.Context, apiKey string) (map[int64]string, error) {
	data, _, err := c.getPath(ctx, "/SoftLayer_Location/getDatacenters.json", apiKey, url.Values{"objectMask": {"mask[id,name]"}})
	if err != nil {
		return nil, err
	}
	var locations []providerLocation
	if json.Unmarshal(data, &locations) != nil || locations == nil {
		return nil, integrations.Diagnostic("provider_response_decode_failed")
	}
	if len(locations) > maxDatacenters {
		return nil, integrations.ErrLimit
	}
	catalogue := make(map[int64]string, len(locations))
	names := make(map[string]bool, len(locations))
	for _, location := range locations {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if location.ID <= 0 || strings.TrimSpace(location.Name) == "" || len(location.Name) > 512 {
			return nil, integrations.Diagnostic("provider_identity_conflict")
		}
		if _, exists := catalogue[location.ID]; exists || names[location.Name] {
			return nil, integrations.Diagnostic("provider_identity_conflict")
		}
		catalogue[location.ID] = location.Name
		names[location.Name] = true
	}
	return catalogue, nil
}

func applyBillingPlacement(resource *Resource, row providerResource, catalogue map[int64]string) {
	datacenter, verified := catalogue[row.BillingItem.Location.ID]
	if !verified {
		return
	}
	resource.PlacementEvidence = append(resource.PlacementEvidence, PlacementEvidence{Source: "billing_location", DataCenter: datacenter})
	if resource.DataCenter == "" {
		resource.DataCenter = datacenter
		resource.PlacementSource = "billing_location"
	} else if resource.DataCenter != datacenter {
		// Retain both observations for the policy instead of selecting a winner.
		resource.DataCenter = ""
		resource.PlacementSource = ""
	}
}
