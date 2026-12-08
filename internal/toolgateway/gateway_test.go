package toolgateway_test

import (
	"context"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

func TestGatewayRejectsUnknownAgentTool(t *testing.T) {
	mem := store.NewMemory()
	tenant := uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenant, Status: store.TenantActive})
	gw := toolgateway.New(mem)
	toolgateway.RegisterPlatformTools(gw, mem)
	resp, err := gw.Invoke(context.Background(), toolgateway.Request{
		Name: "artifact.read", TenantID: tenant, ProjectID: "p", ExecutionID: "e",
		AgentID: "not-discovery", Profile: stageagent.ProfileDiscoveryReadonly,
		Arguments: []byte(`{"artifact_id":"x"}`),
	})
	if err == nil || resp.Status != toolgateway.StatusRejected {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}
