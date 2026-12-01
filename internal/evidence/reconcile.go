package evidence

import (
	"context"
	"sort"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// reconcile resolves network and storage placement from explicit references only.
func reconcile(ctx context.Context, inventory *classic.Inventory) error {
	indexes := make(map[string]int, len(inventory.Resources))
	for i, r := range inventory.Resources {
		if err := ctx.Err(); err != nil {
			return err
		}
		indexes[r.Kind+":"+r.ID] = i
	}
	reconcileNetworkPlacement(inventory, indexes)
	if err := reconcileStorage(ctx, inventory, indexes); err != nil {
		return err
	}
	return ctx.Err()
}

// A container inherits placement only when every explicitly referenced LUN is
// collected and has concrete non-container placement. No recursive inference.
func reconcileStorage(ctx context.Context, inventory *classic.Inventory, indexes map[string]int) error {
	for i := range inventory.Resources {
		if err := ctx.Err(); err != nil {
			return err
		}
		container := &inventory.Resources[i]
		if container.Kind != "storage" || len(container.StorageVolumeIDs) == 0 {
			continue
		}
		observations := []classic.PlacementEvidence{}
		complete := true
		for _, id := range container.StorageVolumeIDs {
			j, exists := indexes["storage:"+id]
			if !exists || j == i {
				complete = false
				break
			}
			lun := inventory.Resources[j]
			if !concreteLUN(*container, lun) {
				complete = false
				break
			}
			observations = append(observations, classic.PlacementEvidence{Source: "iscsi_lun", ResourceID: id, DataCenter: lun.DataCenter})
		}
		if !complete {
			continue
		}
		container.PlacementEvidence = append(container.PlacementEvidence, observations...)
		sort.Slice(container.PlacementEvidence, func(i, j int) bool {
			a, b := container.PlacementEvidence[i], container.PlacementEvidence[j]
			return a.Source+"\x00"+a.ResourceID+"\x00"+a.DataCenter < b.Source+"\x00"+b.ResourceID+"\x00"+b.DataCenter
		})
		if storagePlacementConflict(*container) {
			container.DataCenter = ""
			container.PlacementSource = ""
			continue
		}
		if container.DataCenter == "" {
			container.DataCenter = observations[0].DataCenter
			container.PlacementSource = "iscsi_lun"
		}
	}
	return ctx.Err()
}

func concreteLUN(container, lun classic.Resource) bool {
	return lun.Kind == "storage" && lun.ID != container.ID && container.AccountID > 0 && lun.AccountID == container.AccountID &&
		strings.TrimSpace(lun.DataCenter) != "" && len(lun.StorageVolumeIDs) == 0 &&
		!strings.EqualFold(lun.StorageType, "BLOCK_STORAGE_CONTAINER") && !strings.EqualFold(lun.Network, "NAS_CONTAINER")
}
