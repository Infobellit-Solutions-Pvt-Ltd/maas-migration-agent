package terraform

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestEngineMockPlanAndApplyScopes(t *testing.T) {
	scopes := []struct {
		name  string
		scope string
		vms   []string
	}{
		{"phase1 default", "", []string{"111", "222"}},
		{"landing zone only", "landing_zone", []string{"111"}},
		{"wave vsis", "wave_vsis", []string{"111", "222", "333"}},
	}

	for _, tc := range scopes {
		t.Run(tc.name, func(t *testing.T) {
			eng := NewEngine(Config{
				WorkRoot: t.TempDir(),
				Mode:     ModeMock,
			})
			in := PlanInput{
				TenantID:    "tenant-1",
				ProjectID:   "proj-1",
				ExecutionID: "exec-1",
				Region:      "us-south",
				Zone:        "us-south-1",
				Prefix:      "maas-test",
				Scope:       tc.scope,
				SourceVMIDs: tc.vms,
			}
			plan, err := eng.Plan(context.Background(), in)
			require.NoError(t, err)
			require.Equal(t, ModeMock, plan.Mode)
			require.NotEmpty(t, plan.PlanSHA256)
			require.NotEmpty(t, plan.WorkDir)

			applied, err := eng.Apply(context.Background(), plan.WorkDir, tc.vms)
			require.NoError(t, err)
			require.Equal(t, ModeMock, applied.Mode)
			require.NotEmpty(t, applied.VPCID)
		})
	}
}
