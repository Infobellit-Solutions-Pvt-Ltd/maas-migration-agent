package profilemapping

import "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"

// ViewSummary is the top strip for Profile Mapping + readiness UI.
type ViewSummary struct {
	TotalServers   int     `json:"total_servers"`
	Ready          int     `json:"ready"`
	NeedsAttention int     `json:"needs_attention"`
	Blocked        int     `json:"blocked"`
	AvgScore       float64 `json:"avg_mri_score"`
	OpenGaps       int     `json:"open_gaps,omitempty"`
	BlockerGaps    int     `json:"blocker_gaps,omitempty"`
	WarningGaps    int     `json:"warning_gaps,omitempty"`
}

// ServerView is one expandable row / card set for the UI.
type ServerView struct {
	ServerName    string                        `json:"server_name"`
	ResourceID    string                        `json:"resource_id"`
	ResourceKind  string                        `json:"resource_kind"`
	OS            string                        `json:"os,omitempty"`
	Compute       *stageagent.MappingViewDTO    `json:"compute,omitempty"`
	Network       map[string]any                `json:"network,omitempty"`
	Storage       map[string]any                `json:"storage,omitempty"`
	Mapping       *stageagent.ProfileMappingRow `json:"mapping,omitempty"`
	Readiness     *stageagent.ReadinessRowDTO   `json:"readiness,omitempty"`
	Issues        []string                      `json:"issues,omitempty"`
	HyperVTarget  *stageagent.HyperVTargetDTO   `json:"hyperv_target,omitempty"`
	HyperVOptions []stageagent.HyperVOptionDTO  `json:"hyperv_options,omitempty"`
	Gaps          []stageagent.HyperVGapDTO     `json:"gaps,omitempty"`
}

// StageView is the parsed frontend-facing DTO.
type StageView struct {
	SchemaVersion     string                          `json:"schema_version"`
	Summary           ViewSummary                     `json:"summary"`
	Servers           []ServerView                    `json:"servers"`
	Platform          string                          `json:"platform,omitempty"`
	TargetEnvironment string                          `json:"target_environment,omitempty"`
	MigrationPath     string                          `json:"migration_path,omitempty"`
	Gaps              []stageagent.HyperVGapDTO       `json:"gaps,omitempty"`
	GapSummary        *stageagent.HyperVGapSummary    `json:"gap_summary,omitempty"`
	SkippedResources  []stageagent.SkippedResourceDTO `json:"skipped_resources,omitempty"`
}

const SchemaProfileMappingView = "profile-mapping-view.v1"

// BuildView parses profile-mapping-output into a stable UI DTO.
func BuildView(out stageagent.ProfileMappingOutput, names map[string]string, osByID map[string]string) StageView {
	ready, attention, blocked, sum, n := 0, 0, 0, 0, 0
	byID := map[string]stageagent.ReadinessRowDTO{}
	for _, r := range out.Readiness {
		byID[r.ResourceID] = r
		n++
		sum += r.Score
		switch r.Status {
		case ReadinessReady:
			ready++
		case ReadinessNotReady:
			blocked++
		default:
			attention++
		}
	}
	avg := 0.0
	if n > 0 {
		avg = float64(sum) / float64(n)
	}
	servers := make([]ServerView, 0, len(out.Mappings))
	for i := range out.Mappings {
		m := out.Mappings[i]
		rid, rkind := m.Resource.ID, m.Resource.Kind
		sv := ServerView{
			ServerName: names[rid], ResourceID: rid, ResourceKind: rkind,
			OS: osByID[rid], Mapping: &out.Mappings[i],
		}
		if sv.ServerName == "" {
			sv.ServerName = rid
		}
		if m.View != nil {
			sv.Compute = m.View
			sv.Network = map[string]any{
				"source_mbps": m.View.SourceNetworkMbps,
				"target_gbps": m.View.TargetNetworkGbps,
				"profile":     "",
				"guidance":    "Source Mbps is discovered interface speed; target Gbps is the maximum network capacity of the recommended VPC compute profile.",
			}
			if m.Recommendation != nil {
				sv.Network["profile"] = m.Recommendation.Profile
			}
			sv.Storage = map[string]any{
				"source_boot_gb":   m.View.SourceBootGB,
				"source_secondary": m.View.SourceSecondary,
				"target_boot":      m.View.TargetBoot,
				"target_data":      m.View.TargetData,
				"profile":          "",
				"guidance":         "The VPC compute profile is selected from CPU and RAM. Boot and data volumes are mapped separately for each server.",
			}
			if m.Recommendation != nil {
				sv.Storage["profile"] = m.Recommendation.Profile
			}
		}
		if m.HyperVTarget != nil {
			sv.HyperVTarget = m.HyperVTarget
			sv.HyperVOptions = m.HyperVOptions
			sv.Gaps = m.Gaps
			if sv.OS == "" {
				sv.OS = m.HyperVTarget.GuestOS
			}
			for _, g := range m.Gaps {
				sv.Issues = append(sv.Issues, g.Code)
			}
		}
		if r, ok := byID[rid]; ok {
			rr := r
			sv.Readiness = &rr
			for _, c := range r.Checks {
				if c.Status == CheckFAIL {
					sv.Issues = append(sv.Issues, c.Code)
				}
			}
		}
		servers = append(servers, sv)
	}
	view := StageView{
		SchemaVersion: SchemaProfileMappingView,
		Summary: ViewSummary{
			TotalServers: len(out.Mappings), Ready: ready, NeedsAttention: attention,
			Blocked: blocked, AvgScore: avg,
		},
		Servers: servers,
	}
	if out.Platform == stageagent.PlatformVMware || out.TargetEnvironment == stageagent.TargetEnvironmentHyperV {
		view.Platform = stageagent.PlatformVMware
		view.TargetEnvironment = stageagent.TargetEnvironmentHyperV
		view.MigrationPath = stageagent.MigrationPathVMwareToHyperV
		view.Gaps = out.Gaps
		view.GapSummary = out.GapSummary
		view.SkippedResources = out.SkippedResources
		view.Summary.OpenGaps = len(out.Gaps)
		for _, g := range out.Gaps {
			if g.Severity == "blocker" {
				view.Summary.BlockerGaps++
			} else {
				view.Summary.WarningGaps++
			}
		}
	}
	return view
}
