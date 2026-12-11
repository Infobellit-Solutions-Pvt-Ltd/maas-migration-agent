package orchestrator_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

type fakeClassic struct {
	inv classic.Inventory
}

func (f fakeClassic) ValidateAccount(context.Context, string) (int64, error) { return 77, nil }
func (f fakeClassic) CollectInventory(context.Context, int64, string) (classic.Inventory, error) {
	return f.inv, nil
}

type fakeManaged struct{}

func (fakeManaged) CollectInventory(context.Context, string) (classic.Inventory, error) {
	return classic.Inventory{}, nil
}

func intPtr(v int) *int { return &v }
func f64(v float64) *float64 { return &v }

func richInventory() classic.Inventory {
	cpu, mem := 2, 4096
	inv := classic.Inventory{
		SubnetScope: true,
		Resources: []classic.Resource{
			{Kind: "vm", ID: "111", AccountID: 77, Name: "a", DataCenter: "dal10", OS: "Linux", OSVersion: "9",
				CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.11", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d1", CapacityGB: f64(100)}}},
			{Kind: "vm", ID: "222", AccountID: 77, Name: "b", DataCenter: "dal10", OS: "Linux", OSVersion: "9",
				CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.12", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d2", CapacityGB: f64(100)}}},
			{Kind: "vlan", ID: "2", AccountID: 77, DataCenter: "dal10"},
			{Kind: "subnet", ID: "31", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"}, CIDR: "10.10.1.0/24"},
			{Kind: "firewall", ID: "6", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"},
				FirewallRules: []classic.FirewallRule{{ID: "61", Action: "permit", Protocol: "tcp", Status: "active",
					SourceIPAddress: "10.10.1.11", DestinationIPAddress: "10.10.1.12", DestinationPortStart: intPtr(8080), DestinationPortEnd: intPtr(8080)}}},
			{Kind: "gateway", ID: "5", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"}},
			{Kind: "router", ID: "4", AccountID: 77, DataCenter: "dal10"},
			{Kind: "storage", ID: "8", AccountID: 77, DataCenter: "dal10"},
			{Kind: "adc", ID: "7", AccountID: 77, DataCenter: "dal10"},
			{Kind: "load_balancer", ID: "9", AccountID: 77, DataCenter: "dal10"},
			{Kind: "hardware", ID: "3", AccountID: 77, DataCenter: "dal10", OS: "Linux", OSVersion: "9", VLANIDs: []string{"2"}},
			{Kind: "managed_service", ID: "12", AccountID: 0, ManagedService: &classic.ManagedService{
				CloudAccountID: "cloud-account", CRN: "crn:service:1", Region: "us-south", ServiceID: "catalog-id", Type: "service_instance"}},
		},
	}
	counts := map[string]int{}
	for _, r := range inv.Resources {
		counts[r.Kind]++
	}
	for _, kind := range append(classic.InventoryKinds(), "subnet") {
		inv.Categories = append(inv.Categories, classic.Category{Kind: kind, Complete: true, Count: counts[kind]})
	}
	return inv
}

func setup(t *testing.T, mode string) (*store.Memory, *orchestrator.Orchestrator, string, string, string) {
	t.Helper()
	mem := store.NewMemory()
	tenantID, userID := uuid.NewString(), uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	_ = mem.CreateUser(t.Context(), store.User{ID: userID, Subject: userID})
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleOperator})
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleApprover})

	agent, err := discovery.NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	orch, _, _ := orchestrator.WireDiscovery(mem, toolgateway.DiscoveryDeps{
		Classic:  fakeClassic{inv: richInventory()},
		Managed:  fakeManaged{},
		Analyzer: agent,
		Resolve:  func(context.Context, string) (string, error) { return "test-key", nil },
	})
	projectID := uuid.NewString()
	if err := orch.BootstrapProject(t.Context(), tenantID, projectID, "demo", mode, "acct-ref", 77, []string{"vm-111", "vm-222"}, userID, ""); err != nil {
		t.Fatal(err)
	}
	return mem, orch, tenantID, projectID, userID
}

func TestAutonomousDiscoveryHandoff(t *testing.T) {
	mem, orch, tenantID, projectID, userID := setup(t, stageagent.ModeAutonomous)

	// Supply communication via input edit first.
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	latest, _ := mem.GetArtifact(t.Context(), tenantID, st.LatestInputArtifactID)
	_, err := orch.EditDiscoveryInput(t.Context(), tenantID, projectID, st.StateVersion, latest.Version, map[string]any{
		"communication_inputs": []map[string]any{
			{"from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 8080, "purpose": "api"},
		},
	}, "flows", userID, false)
	if err != nil {
		t.Fatal(err)
	}

	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict=%s outcome=%s blockers=%s", exec.ValidationVerdict, exec.Outcome, string(exec.Blockers))
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if st.State != store.StageCompleted || st.AcceptedOutputArtifactID == "" {
		t.Fatalf("stage=%+v", st)
	}
	handoffs, _ := mem.ListHandoffs(t.Context(), tenantID, projectID)
	if len(handoffs) < 2 {
		t.Fatalf("handoffs=%+v", handoffs)
	}
	sd, _ := mem.GetStage(t.Context(), tenantID, projectID, "SOURCE_DESIGN")
	// Autonomous Discovery accept auto-starts Source Design; expect READY (if SD agent absent) or a terminal/running SD state.
	switch sd.State {
	case store.StageReady, store.StageCompleted, store.StageAwaitingApproval, store.StageAwaitingInput, store.StageValidationFailed, store.StageFailed, store.StageRunning:
	default:
		t.Fatalf("source design state %s", sd.State)
	}
}

func TestDiscoveryNeedsInputThenAnswer(t *testing.T) {
	mem := store.NewMemory()
	tenantID, userID := uuid.NewString(), uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	_ = mem.CreateUser(t.Context(), store.User{ID: userID, Subject: userID})
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleOperator})
	inv := richInventory()
	for i := range inv.Resources {
		if inv.Resources[i].Kind == "firewall" {
			inv.Resources[i].FirewallRules = nil
		}
	}
	agent, err := discovery.NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	orch, _, _ := orchestrator.WireDiscovery(mem, toolgateway.DiscoveryDeps{
		Classic: fakeClassic{inv: inv}, Managed: fakeManaged{}, Analyzer: agent,
		Resolve: func(context.Context, string) (string, error) { return "test-key", nil },
	})
	projectID := uuid.NewString()
	if err := orch.BootstrapProject(t.Context(), tenantID, projectID, "demo", stageagent.ModeAutonomous, "acct-ref", 77, []string{"vm-111", "vm-222"}, userID, ""); err != nil {
		t.Fatal(err)
	}
	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictNeedsInput && exec.Outcome != stageagent.OutcomeNeedsInput {
		// Either agent outcome or validator may surface needs input
		st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
		if st.State != store.StageAwaitingInput {
			t.Fatalf("expected awaiting input, exec=%+v stage=%+v", exec, st)
		}
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	decisions, _ := mem.ListDecisions(t.Context(), tenantID, projectID, store.DecisionOpen)
	if st.State != store.StageAwaitingInput || len(decisions) == 0 {
		t.Fatalf("state=%s decisions=%d verdict=%s", st.State, len(decisions), exec.ValidationVerdict)
	}
	err = orch.AnswerDecision(t.Context(), tenantID, projectID, decisions[0].ID, st.StateVersion, map[string]any{
		"communication_inputs": []map[string]any{
			{"from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 8080, "purpose": "api"},
		},
	}, userID, "provided flows")
	if err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if st.State != store.StageCompleted {
		t.Fatalf("after answer state=%s", st.State)
	}
}

func TestImportInventoryPath(t *testing.T) {
	mem, orch, tenantID, projectID, userID := setup(t, stageagent.ModeAutonomous)
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	imp := stageagent.InventoryImport{
		SchemaVersion: stageagent.SchemaInventoryImport,
		AccountID:     77,
		ExportedAt:    "2026-12-01T09:00:00Z",
		Inventory:     richInventory(),
	}
	_, inVer, err := orch.ImportInventory(t.Context(), tenantID, projectID, st.StateVersion, imp, "blocked", userID, false)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	_, err = orch.EditDiscoveryInput(t.Context(), tenantID, projectID, st.StateVersion, inVer, map[string]any{
		"communication_inputs": []map[string]any{
			{"from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 443, "purpose": "https"},
		},
	}, "flows", userID, false)
	if err != nil {
		t.Fatal(err)
	}
	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerEdit, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	art, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var out stageagent.DiscoveryOutput
	if err := jsonUnmarshal(art.PayloadJSON, &out); err != nil {
		t.Fatal(err)
	}
	if out.CollectionSource != stageagent.CollectionIMPORT {
		t.Fatalf("source=%s", out.CollectionSource)
	}
	found := false
	for _, w := range out.Warnings {
		if w.Code == "inventory_imported" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing inventory_imported warning")
	}
}

func TestGuidedApprove(t *testing.T) {
	mem, orch, tenantID, projectID, userID := setup(t, stageagent.ModeGuided)
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	latest, _ := mem.GetArtifact(t.Context(), tenantID, st.LatestInputArtifactID)
	_, _ = orch.EditDiscoveryInput(t.Context(), tenantID, projectID, st.StateVersion, latest.Version, map[string]any{
		"communication_inputs": []map[string]any{
			{"from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 8080, "purpose": "api"},
		},
	}, "flows", userID, false)
	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if st.State != store.StageAwaitingApproval {
		t.Fatalf("state=%s verdict=%s", st.State, exec.ValidationVerdict)
	}
	art, _ := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	_, err = orch.ApproveDiscovery(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if st.State != store.StageCompleted {
		t.Fatalf("state=%s", st.State)
	}
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
