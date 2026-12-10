package profilemapping

import (
	"fmt"
	"strings"

	catalog "migration-tool/profile-mapping"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// buildOptions emits balanced (catalog match) and optional compute-family alternative.
func buildOptions(mapped catalog.ProfileMapping) ([]ProfileOption, string, string) {
	if mapped.TargetProfile == "" {
		return nil, "", ""
	}
	family := ""
	if len(mapped.VSIOptions) > 0 {
		family = mapped.VSIOptions[0].Target.Family
	}
	opts := []ProfileOption{{
		Intent: IntentBalanced, Profile: mapped.TargetProfile,
		VCPUs: mapped.TargetVCPUs, RAMGB: mapped.TargetRAMGB, Family: family,
	}}
	warning := ""
	prof, fam, vcpus, ram, ok := catalog.FindComputeAlternative(mapped.TargetVCPUs, mapped.TargetRAMGB, mapped.TargetProfile)
	if ok {
		opts = append(opts, ProfileOption{
			Intent: IntentCompute, Profile: prof, VCPUs: vcpus, RAMGB: ram, Family: fam,
		})
	} else {
		warning = "compute_option_unavailable"
	}
	return opts, IntentBalanced, warning
}

func enrichRecommendation(rec *Recommendation, mapped catalog.ProfileMapping) {
	if rec == nil {
		return
	}
	if len(mapped.VSIOptions) == 0 {
		return
	}
	t := mapped.VSIOptions[0].Target
	rec.Family = t.Family
	rec.NetworkGbps = copyInt(&t.NetworkGbps)
	rec.BootVolumeGB = copyInt(&t.BootVolumeGB)
	rec.BootStorageType = t.BootStorageType
	if t.DataVolumeGB != nil {
		rec.DataVolumeGB = copyInt(t.DataVolumeGB)
	}
	if t.DataStorageType != nil {
		rec.DataStorageType = *t.DataStorageType
	}
}

func buildView(r classic.Resource, mapped catalog.ProfileMapping, rec *Recommendation) *MappingView {
	view := &MappingView{
		SourceLabel:     resourceLabel(r),
		SourceVCPUs:     copyInt(r.CPU),
		PresetCaptured:  mapped.ResolvedCategory == "direct",
		MappingGuidance: mapped.Resolution,
	}
	if mapped.CustomerNote != "" {
		view.MappingGuidance = mapped.CustomerNote
	}
	if r.MemoryMB != nil {
		gb := *r.MemoryMB / 1024
		if *r.MemoryMB%1024 != 0 {
			gb++
		}
		view.SourceRAMGB = &gb
	}
	boot, secondary := diskSummary(r.Disks)
	view.SourceBootGB = boot
	view.SourceSecondary = secondary
	if rec != nil {
		view.TargetNetworkGbps = rec.NetworkGbps
		if rec.BootVolumeGB != nil {
			view.TargetBoot = formatVolume(*rec.BootVolumeGB, rec.BootStorageType)
		}
		if rec.DataVolumeGB != nil {
			view.TargetData = formatVolume(*rec.DataVolumeGB, rec.DataStorageType)
		} else {
			view.TargetData = "None / —"
		}
	}
	return view
}

func resourceLabel(r classic.Resource) string {
	kind := "Classic VSI"
	if r.Kind == "hardware" {
		kind = "Classic Bare Metal"
	}
	dc := strings.TrimSpace(r.DataCenter)
	if dc == "" {
		return kind
	}
	return kind + " · " + dc
}

func diskSummary(disks []classic.Disk) (boot *int, secondary string) {
	if len(disks) == 0 {
		return nil, "None discovered"
	}
	totalSecondary := 0
	count := 0
	for i, d := range disks {
		if d.CapacityGB == nil {
			continue
		}
		gb := int(*d.CapacityGB)
		if i == 0 {
			boot = &gb
			continue
		}
		totalSecondary += gb
		count++
	}
	if boot == nil {
		return nil, "None discovered"
	}
	if count == 0 {
		return boot, "None discovered"
	}
	return boot, fmt.Sprintf("%d disk(s) · %d GB", count, totalSecondary)
}

func formatVolume(gb int, storageType string) string {
	if storageType == "" {
		return fmt.Sprintf("%d GB", gb)
	}
	return fmt.Sprintf("%d GB %s", gb, storageType)
}
