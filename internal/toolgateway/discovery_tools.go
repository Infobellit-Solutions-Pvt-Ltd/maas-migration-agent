package toolgateway

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// CredentialResolver maps account_ref to an API key. Credentials never enter agent graphs.
type CredentialResolver func(ctx context.Context, accountRef string) (apiKey string, err error)

// ClassicAPI is the credentialed Classic boundary used by tools.
type ClassicAPI interface {
	ValidateAccount(context.Context, string) (int64, error)
	CollectInventory(context.Context, int64, string) (classic.Inventory, error)
}

// ManagedAPI collects managed services.
type ManagedAPI interface {
	CollectInventory(context.Context, string) (classic.Inventory, error)
}

// Analyzer is discovery.Agent.Analyze.
type Analyzer interface {
	Analyze(context.Context, discovery.Input) (discovery.Analysis, error)
}

// DiscoveryDeps wires credentialed collectors and analysis into Gateway tools.
type DiscoveryDeps struct {
	Classic   ClassicAPI
	Managed   ManagedAPI
	Analyzer  Analyzer
	Resolve   CredentialResolver
	AccountID int64 // optional project-scoped account for import checks
	// ResolveVCenter maps account_ref to vCenter connection settings.
	// Nil uses VCENTER_* environment variables.
	ResolveVCenter VCenterResolver
}

// RegisterDiscoveryTools registers Discovery profile tools.
func RegisterDiscoveryTools(g *Gateway, deps DiscoveryDeps) {
	agents := []string{stageagent.AgentDiscovery}
	ro := []string{stageagent.ProfileDiscoveryReadonly}

	g.Register(ToolSpec{
		Name: "classic.validate_account", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				AccountRef string `json:"account_ref"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil || args.AccountRef == "" || deps.Resolve == nil || deps.Classic == nil {
				return nil, ErrInvalidArgs
			}
			key, err := deps.Resolve(ctx, args.AccountRef)
			if err != nil {
				return nil, err
			}
			id, err := deps.Classic.ValidateAccount(ctx, key)
			if err != nil {
				return nil, err
			}
			return map[string]any{"account_id": id}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "classic.collect_inventory", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 10 * time.Minute, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				AccountRef     string `json:"account_ref"`
				AccountID      int64  `json:"account_id"`
				IncludeSubnets bool   `json:"include_subnets"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil || args.AccountRef == "" || deps.Resolve == nil || deps.Classic == nil {
				return nil, ErrInvalidArgs
			}
			key, err := deps.Resolve(ctx, args.AccountRef)
			if err != nil {
				return nil, err
			}
			inv, err := deps.Classic.CollectInventory(ctx, args.AccountID, key)
			if err != nil {
				return nil, err
			}
			if !args.IncludeSubnets {
				inv = inv.WithoutSubnets()
			} else {
				inv.SubnetScope = true
			}
			ref, sha, err := g.ScratchFor(req.ExecutionID).Put("inventory", inv)
			if err != nil {
				return nil, err
			}
			return map[string]any{"inventory_ref": ref, "inventory_sha256": sha, "inventory": inv}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "ibmcloud.collect_managed_services", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 2 * time.Minute, MaxOutputBytes: 16 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				AccountRef string `json:"account_ref"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil || args.AccountRef == "" || deps.Resolve == nil || deps.Managed == nil {
				return nil, ErrInvalidArgs
			}
			key, err := deps.Resolve(ctx, args.AccountRef)
			if err != nil {
				return nil, err
			}
			inv, err := deps.Managed.CollectInventory(ctx, key)
			if err != nil {
				return nil, err
			}
			ref, sha, err := g.ScratchFor(req.ExecutionID).Put("managed", inv)
			if err != nil {
				return nil, err
			}
			return map[string]any{"inventory_ref": ref, "inventory_sha256": sha, "inventory": inv}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "discovery.analyze_evidence", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 2 * time.Minute, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				AccountID int64             `json:"account_id"`
				Inventory classic.Inventory `json:"inventory"`
				Mode      string            `json:"mode"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil || deps.Analyzer == nil {
				return nil, ErrInvalidArgs
			}
			mode := evidence.Assisted
			if args.Mode == stageagent.ModeAutonomous || args.Mode == string(evidence.Autonomous) {
				mode = evidence.Autonomous
			}
			analysis, err := deps.Analyzer.Analyze(ctx, discovery.Input{AccountID: args.AccountID, Inventory: args.Inventory, Mode: mode})
			if err != nil {
				return nil, err
			}
			return analysis, nil
		},
	})

	g.Register(ToolSpec{
		Name: "discovery.import_inventory", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: time.Minute, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Import    stageagent.InventoryImport `json:"import"`
				AccountID int64                      `json:"account_id"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			out, err := discovery.ImportInventory(ctx, args.Import, args.AccountID)
			if err != nil {
				return nil, err
			}
			return out, nil
		},
	})

	g.Register(ToolSpec{
		Name: "discovery.derive_communication", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second, MaxOutputBytes: 1 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Inputs                   []stageagent.CommunicationInput `json:"communication_inputs"`
				NoCommunicationConfirmed bool                            `json:"no_communication_confirmed"`
				Inventory                classic.Inventory               `json:"inventory"`
				SelectedVMs              []string                        `json:"selected_vms"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			return discovery.DeriveCommunication(args.Inputs, args.NoCommunicationConfirmed, args.Inventory, args.SelectedVMs), nil
		},
	})

	registerVMwareTools(g, deps)
}

// FormatAccountID stringifies account id for discovery-output.
func FormatAccountID(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}
