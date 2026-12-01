package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/compose"
)

func fixture() classic.Inventory {
	inv := classic.Inventory{Resources: []classic.Resource{
		{Kind: "vm", ID: "1", AccountID: 77, Name: "secret-key", DataCenter: "dal10", OS: "Linux", OSVersion: "9", VLANIDs: []string{"2"}},
		{Kind: "vlan", ID: "2", AccountID: 77, DataCenter: "dal10"},
	}}
	for _, kind := range append(classic.InventoryKinds(), "subnet") {
		count := 0
		for _, r := range inv.Resources {
			if r.Kind == kind {
				count++
			}
		}
		inv.Categories = append(inv.Categories, classic.Category{Kind: kind, Complete: true, Count: count})
	}
	return inv
}
func TestFixedGraphAndConcurrentIsolation(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	handler := callbacks.NewHandlerBuilder().OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
		if info.Name != "" {
			order = append(order, info.Name)
		}
		return ctx
	}).Build()
	input := Input{AccountID: 77, Inventory: fixture(), Mode: evidence.Autonomous}
	result, err := agent.graph.Invoke(t.Context(), input, compose.WithCallbacks(handler))
	if err != nil {
		t.Fatal(err)
	}
	if result.Review.Status != evidence.Accepted {
		t.Fatal(result.Review)
	}
	want := []string{"validate_inventory", "normalize_facts", "evaluate_evidence", "return_findings"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("graph order %v", order)
	}
	before, _ := json.Marshal(input)
	var wg sync.WaitGroup
	for n := range 12 {
		wg.Go(func() {
			inv := fixture()
			inv.Resources[0].Name = strings.Repeat("x", n+1)
			r, err := agent.Analyze(t.Context(), Input{AccountID: 77, Inventory: inv, Mode: evidence.Assisted})
			if err != nil || r.Inventory.Resources[1].Name != inv.Resources[0].Name {
				t.Error("snapshot isolation failed", err)
			}
		})
	}
	wg.Wait()
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("input mutated")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := agent.Analyze(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := agent.Analyze(t.Context(), Input{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
}

type fakeClassic struct {
	inventory                    classic.Inventory
	validationErr, collectionErr error
	calls                        []string
}

func (f *fakeClassic) ValidateAccount(ctx context.Context, key string) (int64, error) {
	f.calls = append(f.calls, "validate")
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	return 77, f.validationErr
}
func (f *fakeClassic) CollectInventory(ctx context.Context, id int64, key string) (classic.Inventory, error) {
	f.calls = append(f.calls, "collect")
	inventory := f.inventory
	inventory.Categories = append([]classic.Category{}, inventory.Categories...)
	for i, c := range inventory.Categories {
		if c.Kind == "managed_service" {
			inventory.Categories = append(inventory.Categories[:i], inventory.Categories[i+1:]...)
			break
		}
	}
	return inventory, f.collectionErr
}
func TestServiceModesPartialAndRedaction(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []evidence.Mode{evidence.Autonomous, evidence.Assisted} {
		client := &fakeClassic{inventory: fixture()}
		service, err := NewService(Dependencies{Classic: client, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute, Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		result, err := service.Discover(t.Context(), "secret-key")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(client.calls, []string{"validate", "collect"}) {
			t.Fatal(client.calls)
		}
		data, _ := json.Marshal(result)
		if strings.Contains(string(data), "secret-key") {
			t.Fatal("credential leak")
		}
		if mode == evidence.Autonomous && result.RequiresReview {
			t.Fatal("complete facts not accepted")
		}
		if mode == evidence.Assisted && (!result.RequiresReview || result.Review.Status != evidence.Pending) {
			t.Fatal("assisted approved")
		}
		client.inventory.Categories[0].Complete = false
		result, err = service.Discover(t.Context(), "secret-key")
		if err != nil || result.AnalysisStatus != AnalysisCompleted {
			t.Fatal("partial rules failed", err)
		}
		if mode == evidence.Autonomous && result.Review.Status != evidence.Blocked {
			t.Fatal("partial accepted")
		}
		client.collectionErr = context.DeadlineExceeded
		result, err = service.Discover(t.Context(), "secret-key")
		if !errors.Is(err, context.DeadlineExceeded) || result.AccountID != 77 || len(result.Inventory.Resources) != 2 {
			t.Fatal("partial lost", err)
		}
		expected := evidence.Pending
		if mode == evidence.Autonomous {
			expected = evidence.Blocked
		}
		if result.Review.Status != expected {
			t.Fatal("failure review mode changed")
		}

	}
	client := &fakeClassic{validationErr: errors.Join(integrations.ErrCredentials, integrations.ErrAPIKeyInvalid)}
	service, _ := NewService(Dependencies{Classic: client, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute})
	result, err := service.Discover(t.Context(), "secret-key")
	if !errors.Is(err, integrations.ErrAPIKeyInvalid) || result.AccountID != 0 || len(client.calls) != 1 {
		t.Fatal("invalid key collected")
	}
}

func TestServiceConfigurationAndCancellation(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []ServiceConfig{{}, {Timeout: time.Minute, Mode: "unsupported"}} {
		if _, err := NewService(Dependencies{Classic: &fakeClassic{}, ManagedServices: fakeManaged{}, Analyzer: agent}, cfg); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("invalid configuration accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	client := &fakeClassic{inventory: fixture()}
	service, _ := NewService(Dependencies{Classic: client, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute, Mode: evidence.Autonomous})
	if _, err := service.Discover(ctx, "secret-key"); !errors.Is(err, context.Canceled) || len(client.calls) != 0 {
		t.Fatal("cancellation not propagated")
	}
	if _, err := service.Discover(t.Context(), ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("empty key accepted")
	}
	if _, err := NewAgent(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled compilation continued")
	}
}

func TestPlacementAndRoutingMetadataRedaction(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	inv := fixture()
	inv.Resources = append(inv.Resources, classic.Resource{Kind: "storage", ID: "9", AccountID: 77, DataCenter: "dc-secret-key", StorageType: "secret-key", SubnetType: "secret-key", RoutingType: "secret-key", EndpointIP: "secret-key", PlacementEvidence: []classic.PlacementEvidence{{Source: "billing_location", DataCenter: "dc-secret-key"}}})
	for i := range inv.Categories {
		if inv.Categories[i].Kind == "storage" {
			inv.Categories[i].Count = 1
		}
	}
	service, err := NewService(Dependencies{Classic: &fakeClassic{inventory: inv}, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute, Mode: evidence.Assisted})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Discover(t.Context(), "secret-key")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "secret-key") {
		t.Fatal("new metadata fields leaked credentials")
	}
}

func TestClassicScopeExcludesLegacySubnets(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	inventory := fixture()
	inventory.Resources[1].SubnetIDs = []string{"old"}
	inventory.Resources = append(inventory.Resources, classic.Resource{Kind: "subnet", ID: "old", CIDR: "invalid"})
	for i := range inventory.Categories {
		if inventory.Categories[i].Kind == "subnet" {
			inventory.Categories[i].Complete = false
		}
	}
	before, _ := json.Marshal(inventory)
	result, err := agent.Analyze(t.Context(), Input{AccountID: 77, Inventory: inventory, Mode: evidence.Autonomous})
	if err != nil || result.Review.Status != evidence.Accepted || len(result.Inventory.Categories) != len(classic.InventoryKinds()) || len(result.Inventory.Resources) != 2 {
		t.Fatalf("unexpected scope result: %s, %v", result.Review.Status, err)
	}
	for _, r := range result.Inventory.Resources {
		if len(r.SubnetIDs) != 0 {
			t.Fatal("legacy subnet reference retained")
		}
	}
	after, _ := json.Marshal(inventory)
	if string(before) != string(after) {
		t.Fatal("input changed")
	}
	inventory.Resources[0].VLANIDs = nil
	result, err = agent.Analyze(t.Context(), Input{AccountID: 77, Inventory: inventory, Mode: evidence.Autonomous})
	if err != nil || result.Review.Status != evidence.Blocked {
		t.Fatal("compute VLAN evidence no longer required")
	}
}

type fakeManaged struct{}

func (fakeManaged) CollectInventory(context.Context, string) (classic.Inventory, error) {
	return classic.Inventory{Categories: []classic.Category{{Kind: "managed_service", Complete: true}}}, nil
}

type failingManaged struct{ err error }

func (f failingManaged) CollectInventory(ctx context.Context, _ string) (classic.Inventory, error) {
	if ctx.Err() != nil {
		return classic.Inventory{}, ctx.Err()
	}
	return classic.Inventory{Categories: []classic.Category{{Kind: "managed_service", ErrorCode: "permission_denied", ErrorDescription: "IBM Cloud denied resource access"}}}, f.err
}
func TestManagedServiceFailurePreservesClassicInventory(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(Dependencies{Classic: &fakeClassic{inventory: fixture()}, ManagedServices: failingManaged{err: integrations.ErrPermission}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute, Mode: evidence.Autonomous})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Discover(t.Context(), "secret-key")
	if !errors.Is(err, integrations.ErrPermission) || len(result.Inventory.Resources) != 2 || result.Review.Status != evidence.Blocked {
		t.Fatalf("partial inventory lost: %v", err)
	}
	found := false
	for _, c := range result.Inventory.Categories {
		if c.Kind == "managed_service" && !c.Complete && c.ErrorCode == "permission_denied" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing failed managed-service category")
	}
}
