package orchestrator

import "testing"

func TestClassifyResponsibleStageMatrix(t *testing.T) {
	cases := []struct {
		check   string
		summary string
		want    string
	}{
		{"missing_inventory_facts", "dependency edge absent", stageDiscovery},
		{"source_topology_check", "diagram mismatch", stageSource},
		{"mapping_not_ready", "hyperv_shape unresolved", stageMapping},
		{"landing_zone_sg", "security_group rule conflict", stageTarget},
		{"rsync_initial_sync", "Echo Rsync stage failed", stageMigration},
		{"os_unsupported", "unsupported change detected", ResponsibleEscalation},
	}
	for _, tc := range cases {
		got, _ := ClassifyResponsibleStage(tc.check, tc.summary)
		if got != tc.want {
			t.Errorf("ClassifyResponsibleStage(%q, %q) = %q, want %q", tc.check, tc.summary, got, tc.want)
		}
	}
}
