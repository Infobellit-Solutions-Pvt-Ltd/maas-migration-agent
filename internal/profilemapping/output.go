package profilemapping

import "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"

// BuildStageOutput assembles profile-mapping-output.v1 from Generate result.
func BuildStageOutput(input stageagent.ProfileMappingInput, result Result) stageagent.ProfileMappingOutput {
	mappings := make([]stageagent.ProfileMappingRow, 0, len(result.Mappings))
	for _, m := range result.Mappings {
		row := stageagent.ProfileMappingRow{
			Resource: toResourceDTO(m.Resource),
			Mapping: stageagent.MappingMetaDTO{
				SourceMatchStatus: m.Mapping.SourceMatchStatus,
				MappingStatus:     m.Mapping.MappingStatus,
				MappingVersion:    m.Mapping.MappingVersion,
				RequestedCategory: m.Mapping.RequestedCategory,
				ResolvedCategory:  m.Mapping.ResolvedCategory,
			},
			Selection: stageagent.SelectionDTO{
				DefaultIntent: m.Selection.DefaultIntent, SelectedIntent: m.Selection.SelectedIntent,
				SelectedProfile: m.Selection.SelectedProfile,
			},
			Guidance: stageagent.GuidanceDTO{CustomerNote: m.Guidance.CustomerNote, InternalNote: m.Guidance.InternalNote},
		}
		if m.Recommendations != nil {
			row.Recommendations = &stageagent.BMRecommendationsDTO{
				SignificantDownsize: toTierDTO(m.Recommendations.SignificantDownsize),
				Downsize:            toTierDTO(m.Recommendations.Downsize),
				Equivalent:          toTierDTO(m.Recommendations.Equivalent),
				Upgrade:             toTierDTO(m.Recommendations.Upgrade),
				SignificantUpgrade:  toTierDTO(m.Recommendations.SignificantUpgrade),
				BareMetal:           toTierDTO(m.Recommendations.BareMetal),
			}
		}
		if m.VSITarget != nil {
			row.VSITarget = &stageagent.VSITargetDTO{
				Family: m.VSITarget.Family, FlexProfile: m.VSITarget.FlexProfile,
				VCPUs: m.VSITarget.VCPUs, RAMGB: m.VSITarget.RAMGB,
				BootVolumeGB: m.VSITarget.BootVolumeGB, BootStorageType: m.VSITarget.BootStorageType,
				DataVolumeGB: m.VSITarget.DataVolumeGB, DataStorageType: m.VSITarget.DataStorageType,
				NetworkGbps: m.VSITarget.NetworkGbps, ClassicProfiles: append([]string(nil), m.VSITarget.ClassicProfiles...),
			}
		}
		if m.Recommendation != nil {
			row.Recommendation = &stageagent.ProfileRecommendationDTO{
				CustomerNote: m.Recommendation.CustomerNote, Profile: m.Recommendation.Profile,
				VCPUs: m.Recommendation.VCPUs, RAMGB: m.Recommendation.RAMGB, Family: m.Recommendation.Family,
				MappingVersion: m.Recommendation.MappingVersion, RequestedCategory: m.Recommendation.RequestedCategory,
				ResolvedCategory:           m.Recommendation.ResolvedCategory,
				EstimatedCPUMark:           m.Recommendation.EstimatedCPUMark,
				RelativePerformancePercent: m.Recommendation.RelativePerformancePercent,
				NetworkGbps:                m.Recommendation.NetworkGbps, BootVolumeGB: m.Recommendation.BootVolumeGB,
				BootStorageType: m.Recommendation.BootStorageType, DataVolumeGB: m.Recommendation.DataVolumeGB,
				DataStorageType: m.Recommendation.DataStorageType,
			}
		}
		for _, o := range m.Options {
			row.Options = append(row.Options, stageagent.ProfileOptionDTO{
				Intent: o.Intent, Profile: o.Profile, VCPUs: o.VCPUs, RAMGB: o.RAMGB, Family: o.Family,
			})
		}
		if m.View != nil {
			row.View = &stageagent.MappingViewDTO{
				SourceLabel: m.View.SourceLabel, SourceVCPUs: m.View.SourceVCPUs, SourceRAMGB: m.View.SourceRAMGB,
				SourceNetworkMbps: m.View.SourceNetworkMbps, SourceBootGB: m.View.SourceBootGB,
				SourceSecondary: m.View.SourceSecondary, TargetNetworkGbps: m.View.TargetNetworkGbps,
				TargetBoot: m.View.TargetBoot, TargetData: m.View.TargetData,
				PresetCaptured: m.View.PresetCaptured, MappingGuidance: m.View.MappingGuidance,
			}
		}
		mappings = append(mappings, row)
	}
	readiness := make([]stageagent.ReadinessRowDTO, 0, len(result.Readiness))
	for _, a := range result.Readiness {
		checks := make([]stageagent.ReadinessCheckDTO, 0, len(a.Checks))
		for _, c := range a.Checks {
			checks = append(checks, stageagent.ReadinessCheckDTO{Category: c.Category, Status: c.Status, Code: c.Code})
		}
		readiness = append(readiness, stageagent.ReadinessRowDTO{
			ResourceID: a.ResourceID, ResourceKind: a.ResourceKind, Score: a.Score, Status: a.Status, Checks: checks,
		})
	}
	skipped := make([]stageagent.SkippedResourceDTO, 0, len(result.SkippedResources))
	for _, s := range result.SkippedResources {
		skipped = append(skipped, stageagent.SkippedResourceDTO{Resource: toResourceDTO(s.Resource)})
	}
	catalogs := make([]stageagent.CatalogRefDTO, 0, len(result.Catalogs))
	for _, c := range result.Catalogs {
		catalogs = append(catalogs, stageagent.CatalogRefDTO{MappingVersion: c.MappingVersion, SourceSHA256: c.SourceSHA256})
	}
	findings := make([]stageagent.ProfileMappingFinding, 0, len(result.Findings))
	for _, f := range result.Findings {
		findings = append(findings, stageagent.ProfileMappingFinding{Code: f.Code, ResourceKey: f.ResourceKey, Message: f.Message})
	}
	facts := make([]stageagent.ProfileMappingFact, 0, len(result.Facts))
	for _, f := range result.Facts {
		facts = append(facts, stageagent.ProfileMappingFact{
			ResourceKind: f.ResourceKind, ResourceID: f.ResourceID, ClassicProfile: f.ClassicProfile,
			Processor: f.Processor, ProcessorCount: f.ProcessorCount, Category: f.Category,
			BootDiskID: f.BootDiskID, BootMode: f.BootMode,
		})
	}
	return stageagent.ProfileMappingOutput{
		SchemaVersion: stageagent.SchemaProfileMappingOutput,
		PolicyVersion: result.PolicyVersion, AccountID: result.AccountID,
		InputHash: result.InputHash, SourceDesignHash: result.SourceDesignHash,
		CatalogHash: result.CatalogHash, Catalogs: catalogs, ReadinessRulesHash: result.ReadinessRulesHash,
		SelectedVMIDs: append([]string(nil), input.SelectedVMIDs...),
		Mappings:      mappings, Readiness: readiness, SkippedResources: skipped,
		ExcludedResources: append([]string(nil), result.ExcludedResources...),
		Findings:          findings, SupplementalFacts: facts, RequiresReview: result.RequiresReview,
	}
}

func toResourceDTO(r ResourceInfo) stageagent.ResourceInfoDTO {
	out := stageagent.ResourceInfoDTO{ID: r.ID, Kind: r.Kind, Name: r.Name, Status: r.Status, Reason: r.Reason}
	if r.Source != nil {
		src := &stageagent.ResourceSourceDTO{
			Processor: r.Source.Processor, ProcessorCount: r.Source.ProcessorCount,
			Cores: r.Source.Cores, MemoryGB: r.Source.MemoryGB, VCPUs: r.Source.VCPUs, RAMGB: r.Source.RAMGB,
			BootDiskGB: r.Source.BootDiskGB,
		}
		for _, d := range r.Source.Disks {
			src.Disks = append(src.Disks, stageagent.DiskFactDTO{
				ID: d.ID, CapacityGB: d.CapacityGB, Type: d.Type, Model: d.Model,
			})
		}
		out.Source = src
	}
	return out
}

func toTierDTO(t *TierRecommendation) *stageagent.TierRecommendationDTO {
	if t == nil {
		return nil
	}
	return &stageagent.TierRecommendationDTO{
		Profile: t.Profile, VCPUs: t.VCPUs, RAMGB: t.RAMGB,
		DeltaVCPU: t.DeltaVCPU, DeltaRAMGB: t.DeltaRAMGB,
		EstimatedCPUMark: t.EstimatedCPUMark, RelativePerformancePercent: t.RelativePerformancePercent,
	}
}

// FactsFromInput converts stage input facts to domain facts.
func FactsFromInput(in []stageagent.ProfileMappingFact) []WorkloadFacts {
	out := make([]WorkloadFacts, 0, len(in))
	for _, f := range in {
		out = append(out, WorkloadFacts{
			ResourceKind: f.ResourceKind, ResourceID: f.ResourceID, ClassicProfile: f.ClassicProfile,
			Processor: f.Processor, ProcessorCount: f.ProcessorCount, Category: f.Category,
			BootDiskID: f.BootDiskID, BootMode: f.BootMode,
			GuestOS: f.GuestOS, Architecture: f.Architecture, SecureBoot: f.SecureBoot,
		})
	}
	return out
}
