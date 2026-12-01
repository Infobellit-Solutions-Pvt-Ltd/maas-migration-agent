package evidence

import (
	"sort"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func normalizePlacement(resource *classic.Resource) error {
	if len(resource.PlacementEvidence) == 0 {
		return nil
	}
	if resource.Kind != "storage" {
		return ErrInvalid
	}
	observations := []classic.PlacementEvidence{}
	// Derived LUN observations are recomputed from referenced inventory, never
	// accepted merely because a saved snapshot labels them as verified.
	if resource.PlacementSource == "iscsi_lun" {
		resource.DataCenter = ""
		resource.PlacementSource = ""
	}
	for _, observation := range resource.PlacementEvidence {
		if observation.Source != "iscsi_lun" {
			observations = append(observations, observation)
		}
	}
	resource.PlacementEvidence = observations
	if len(observations) == 0 {
		resource.PlacementEvidence = nil
		return nil
	}
	sort.Slice(observations, func(i, j int) bool {
		a, b := observations[i], observations[j]
		return a.Source+"\x00"+a.DataCenter < b.Source+"\x00"+b.DataCenter
	})
	unique := observations[:0]
	for _, observation := range observations {
		if observation.ResourceID != "" {
			return ErrInvalid
		}
		if (observation.Source != "service_resource" && observation.Source != "billing_location") || observation.DataCenter == "" || !validXMLText(observation.DataCenter) {
			return ErrInvalid
		}
		if len(unique) == 0 || unique[len(unique)-1] != observation {
			unique = append(unique, observation)
		}
	}
	resource.PlacementEvidence = unique
	if storagePlacementConflict(*resource) {
		resource.DataCenter = ""
		resource.PlacementSource = ""
		return nil
	}
	datacenter := unique[0].DataCenter
	if resource.DataCenter != "" && resource.DataCenter != datacenter {
		return ErrInvalid
	}
	resource.DataCenter = datacenter
	resource.PlacementSource = "billing_location"
	for _, observation := range unique {
		if observation.Source == "service_resource" {
			resource.PlacementSource = "service_resource"
		}
	}
	return nil
}

func storagePlacementConflict(resource classic.Resource) bool {
	if resource.Kind != "storage" || len(resource.PlacementEvidence) < 2 {
		return false
	}
	first := resource.PlacementEvidence[0].DataCenter
	for _, observation := range resource.PlacementEvidence[1:] {
		if observation.DataCenter != first {
			return true
		}
	}
	return false
}
