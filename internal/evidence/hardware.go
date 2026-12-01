package evidence

import (
	"sort"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func normalizeHardwareMetadata(r *classic.Resource) {
	h := r.Hardware
	if h == nil {
		return
	}
	sort.Slice(h.MemoryModules, func(i, j int) bool { return h.MemoryModules[i].ID < h.MemoryModules[j].ID })
	sort.Slice(h.RAIDControllers, func(i, j int) bool { return h.RAIDControllers[i].ID < h.RAIDControllers[j].ID })
	sort.Slice(h.NetworkInterfaces, func(i, j int) bool { return h.NetworkInterfaces[i].ID < h.NetworkInterfaces[j].ID })
	h.AllowedNetworkStorageIDs = sortedReferences(h.AllowedNetworkStorageIDs)
}
