package sourcedesign

import (
	"context"
	"sort"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// ResourceView identifies a presentation of a canonical resource, not a new resource.
type ResourceView struct {
	ResourceKey string
	Key         string
	VLANID      string
}

// ResourceViews returns stable views for every resource. Only compute resources
// repeat, and only under VLANs explicitly present in the collected inventory.
func ResourceViews(ctx context.Context, topology Topology) ([]ResourceView, error) {
	const maxViews = 20000
	known := map[string]bool{}
	for _, r := range topology.Resources {
		if r.Kind == "vlan" {
			known[r.ID] = true
		}
	}
	resources := append([]classic.Resource{}, topology.Resources...)
	sort.Slice(resources, func(i, j int) bool { return ResourceKey(resources[i]) < ResourceKey(resources[j]) })
	views := []ResourceView{}
	for _, r := range resources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ids := []string{}
		if r.Kind == "vm" || r.Kind == "hardware" {
			for _, id := range r.VLANIDs {
				if known[id] {
					ids = append(ids, id)
				}
			}
			sort.Strings(ids)
		}
		if len(ids) == 0 {
			views = append(views, ResourceView{ResourceKey: ResourceKey(r), Key: "primary"})
		}
		previous := ""
		for _, id := range ids {
			if id == previous {
				continue
			}
			previous = id
			views = append(views, ResourceView{ResourceKey: ResourceKey(r), Key: "vlan:" + id, VLANID: id})
		}
		if len(views) > maxViews {
			return nil, ErrLimit
		}
	}
	return views, nil
}
