package agentsorch

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// ErrUnacknowledgedGaps is returned when a Hyper-V approval omits a blocker gap.
var ErrUnacknowledgedGaps = errors.New("unacknowledged hyper-v blocker gaps")

func isHyperVOutput(out stageagent.ProfileMappingOutput) bool {
	return out.Platform == stageagent.PlatformVMware || out.TargetEnvironment == stageagent.TargetEnvironmentHyperV || out.MigrationPath == stageagent.MigrationPathVMwareToHyperV
}

func (o *Orchestrator) profileMappingIsHyperV(ctx context.Context, tenantID, artifactID string) bool {
	if artifactID == "" {
		return false
	}
	art, err := o.Store.GetArtifact(ctx, tenantID, artifactID)
	if err != nil {
		return false
	}
	var out stageagent.ProfileMappingOutput
	if json.Unmarshal(art.PayloadJSON, &out) != nil {
		return false
	}
	return isHyperVOutput(out)
}

func hypervBlockerGaps(out stageagent.ProfileMappingOutput) []string {
	seen := map[string]bool{}
	ids := []string{}
	add := func(g stageagent.HyperVGapDTO) {
		if g.Severity != "blocker" || g.GapID == "" || seen[g.GapID] {
			return
		}
		seen[g.GapID] = true
		ids = append(ids, g.GapID)
	}
	for _, g := range out.Gaps {
		add(g)
	}
	for _, m := range out.Mappings {
		for _, g := range m.Gaps {
			add(g)
		}
	}
	sort.Strings(ids)
	return ids
}

func acknowledgeHyperVGaps(out stageagent.ProfileMappingOutput, acknowledged []string) ([]string, []string) {
	have := map[string]bool{}
	for _, id := range acknowledged {
		id = strings.TrimSpace(id)
		if id != "" {
			have[id] = true
		}
	}
	acked := []string{}
	missing := []string{}
	for _, id := range hypervBlockerGaps(out) {
		if have[id] {
			acked = append(acked, id)
		} else {
			missing = append(missing, id)
		}
	}
	return acked, missing
}

func joinGapIDs(ids []string) string {
	return strings.Join(ids, ", ")
}
