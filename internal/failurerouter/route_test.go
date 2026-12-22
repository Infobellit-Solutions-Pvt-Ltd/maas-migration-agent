package failurerouter

import "testing"

func TestRouteResponsibleStage(t *testing.T) {
	cases := []struct {
		code string
		want string
	}{
		{"missing_inventory", StageDiscoveryOr("DISCOVERY")},
		{"relationship_invalid", "SOURCE_DESIGN"},
		{"profile_readiness", "PROFILE_MAPPING"},
		{"subnet_overlap", "TARGET_DESIGN"},
		{"nacl_missing", "TARGET_DESIGN"},
		{"unsupported_change", "ENGINEERING"},
	}
	for _, tc := range cases {
		got := Route(RouteInput{Codes: []string{tc.code}, AffectedEntityIDs: []string{"vm-1"}})
		if got.ResponsibleStage != tc.want {
			t.Errorf("%s routed to %s, want %s", tc.code, got.ResponsibleStage, tc.want)
		}
		if got.RequiredCorrection == "" {
			t.Errorf("%s missing required correction", tc.code)
		}
	}
}

func StageDiscoveryOr(s string) string { return s }
