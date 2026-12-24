package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestMemoryStoreContract(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()

	require.NoError(t, s.CreateTenant(ctx, Tenant{ID: "t-1"}))
	require.ErrorIs(t, s.CreateTenant(ctx, Tenant{ID: "t-1"}), ErrConflict)

	gotTenant, err := s.GetTenant(ctx, "t-1")
	require.NoError(t, err)
	require.Equal(t, TenantActive, gotTenant.Status)
	require.NoError(t, s.EnsureNotFrozen(ctx, "t-1"))

	require.NoError(t, s.CreateProject(ctx,
		Project{ID: "p-1", TenantID: "t-1", Name: "demo", ExecutionMode: "GUIDED", AccountRef: "acct-1", CreatedBy: "u-1"},
		[]ProjectVM{{ID: "vm-1", ProjectID: "p-1", SourceVMID: "111"}, {ID: "vm-2", ProjectID: "p-1", SourceVMID: "222"}},
		[]Stage{{ID: "s-1", TenantID: "t-1", ProjectID: "p-1", StageType: "DISCOVERY", State: "READY"}},
	))

	gotProj, err := s.GetProject(ctx, "t-1", "p-1")
	require.NoError(t, err)
	require.Equal(t, "demo", gotProj.Name)

	// Tenant isolation: another tenant cannot read this project.
	_, err = s.GetProject(ctx, "other-tenant", "p-1")
	require.ErrorIs(t, err, ErrNotFound)

	st, err := s.GetStage(ctx, "t-1", "p-1", "DISCOVERY")
	require.NoError(t, err)
	require.Equal(t, "DISCOVERY", st.StageType)

	// Freezing tenant blocks mutations via EnsureNotFrozen.
	require.NoError(t, s.FreezeTenant(ctx, "t-1"))
	require.ErrorIs(t, s.EnsureNotFrozen(ctx, "t-1"), ErrTenantFrozen)
}
