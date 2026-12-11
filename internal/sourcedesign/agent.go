package sourcedesign

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/cloudwego/eino/compose"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// Builder is the source-design stage's inventory-to-topology contract.
type Builder interface {
	Build(context.Context, classic.Inventory) (Topology, error)
}

// Renderer produces an identified artifact from observed topology only.
type Renderer interface {
	Render(context.Context, Topology) (Artifact, error)
}

// AgentDependencies supplies trusted implementations without promoting their methods.
type AgentDependencies struct {
	Builder  Builder
	Renderer Renderer
}

// AgentConfig requires explicit positive execution and output limits.
type AgentConfig struct {
	Mode          evidence.Mode
	Timeout       time.Duration
	MaxResources  int
	MaxXMLBytes   int
	SelectedVMIDs []string // when set, Classic diagram renders only this neighborhood
}

// Agent orchestrates a fixed, synchronous graph with no model or external tools.
type Agent struct {
	graph   compose.Runnable[discovery.Result, Result]
	timeout time.Duration
}

type stageWork struct {
	inventory classic.Inventory
	accountID int64
	result    Result
	artifact  Artifact
}

// NewAgent compiles fixed Go stages; construction performs no external requests.
func NewAgent(ctx context.Context, deps AgentDependencies, cfg AgentConfig) (*Agent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if deps.Builder == nil || deps.Renderer == nil || cfg.Timeout <= 0 || cfg.MaxResources < 1 || cfg.MaxXMLBytes < 1 || (cfg.Mode != "" && !cfg.Mode.Valid()) {
		return nil, ErrInvalidInput
	}
	g := compose.NewGraph[discovery.Result, Result]()
	validate := func(ctx context.Context, input discovery.Result) (*stageWork, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if input.AccountID <= 0 {
			return nil, ErrInvalidInput
		}
		if len(input.Inventory.Resources) > cfg.MaxResources {
			return nil, ErrLimit
		}
		inventory, err := canonicalInventory(ctx, input.Inventory, input.AccountID)
		if err != nil {
			return nil, err
		}
		hash, err := inputHash(input.AccountID, inventory)
		if err != nil {
			return nil, err
		}
		return &stageWork{accountID: input.AccountID, inventory: inventory, result: Result{InputHash: hash, RequiresReview: true}}, nil
	}
	build := func(ctx context.Context, work *stageWork) (*stageWork, error) {
		input, err := canonicalInventory(ctx, work.inventory, 0)
		if err != nil {
			return nil, err
		}
		topology, err := deps.Builder.Build(ctx, input)
		if err != nil {
			return nil, err
		}
		if err := validateBuiltTopology(ctx, work.inventory, topology); err != nil {
			return nil, err
		}
		work.result.Topology, err = copyTopology(topology)
		if err != nil {
			return nil, err
		}
		// Recompute from facts: saved review/findings and builder review are not authority.
		findings, review, err := evidence.Evaluate(ctx, work.accountID, work.inventory, cfg.Mode)
		if err != nil {
			return nil, ErrInvalidInput
		}
		review.InputHash = work.result.InputHash
		work.result.Findings = findings
		work.result.Review = review
		work.result.RequiresReview = review.Status != evidence.Accepted
		work.result.Topology.Findings = append([]Finding{}, findings...)
		work.result.Topology.Review = review
		if len(cfg.SelectedVMIDs) > 0 {
			selected := append([]string(nil), cfg.SelectedVMIDs...)
			work.result.SelectedVMIDs = selected
			work.result.Topology.SelectedVMIDs = append([]string(nil), selected...)
			work.result.Topology.Highlighted = HighlightKeys(work.inventory, selected)
		}
		return work, nil
	}
	render := func(ctx context.Context, work *stageWork) (*stageWork, error) {
		full, err := copyTopology(work.result.Topology)
		if err != nil {
			return nil, err
		}
		diagramTopo, err := TopologyForDiagram(ctx, full)
		if err != nil {
			return nil, err
		}
		work.artifact, err = deps.Renderer.Render(ctx, diagramTopo)
		if err != nil {
			return nil, err
		}
		if len(work.artifact.XML) > cfg.MaxXMLBytes {
			return nil, ErrLimit
		}
		return work, nil
	}
	finish := func(ctx context.Context, work *stageWork) (Result, error) {
		diagramTopo, err := TopologyForDiagram(ctx, work.result.Topology)
		if err != nil {
			return Result{}, err
		}
		if err := validateArtifact(ctx, work.artifact, diagramTopo); err != nil {
			return Result{}, err
		}
		work.result.Artifact = work.artifact
		work.result.Review.ArtifactHash = work.artifact.SHA256
		return work.result, nil
	}
	if err := g.AddLambdaNode("validate_discovery", compose.InvokableLambda(validate)); err != nil {
		return nil, ErrGeneration
	}
	if err := g.AddLambdaNode("build_topology", compose.InvokableLambda(build)); err != nil {
		return nil, ErrGeneration
	}
	if err := g.AddLambdaNode("render_source_design", compose.InvokableLambda(render)); err != nil {
		return nil, ErrGeneration
	}
	if err := g.AddLambdaNode("validate_artifact", compose.InvokableLambda(finish)); err != nil {
		return nil, ErrGeneration
	}
	steps := []string{compose.START, "validate_discovery", "build_topology", "render_source_design", "validate_artifact", compose.END}
	for i := 1; i < len(steps); i++ {
		if err := g.AddEdge(steps[i-1], steps[i]); err != nil {
			return nil, ErrGeneration
		}
	}
	graph, err := g.Compile(ctx, compose.WithMaxRunSteps(6))
	if err != nil {
		return nil, stageError(ctx, err)
	}
	return &Agent{graph: graph, timeout: cfg.Timeout}, nil
}

// Generate returns a draft from collected facts, including valid partial inventory.
// Saved findings, execution status and acceptance metadata never grant acceptance.
func (a *Agent) Generate(ctx context.Context, input discovery.Result) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Result{RequiresReview: true}, err
	}
	result, err := a.graph.Invoke(ctx, input)
	if err != nil || ctx.Err() != nil {
		return Result{RequiresReview: true}, stageError(ctx, err)
	}
	return result, nil
}

func copyTopology(topology Topology) (Topology, error) {
	data, err := json.Marshal(topology)
	if err != nil {
		return Topology{}, ErrInvalidTopology
	}
	var cloned Topology
	if json.Unmarshal(data, &cloned) != nil {
		return Topology{}, ErrInvalidTopology
	}
	return cloned, nil
}

func stageError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, category := range []error{context.Canceled, context.DeadlineExceeded, ErrInvalidInput, ErrInvalidTopology, ErrInvalidArtifact, ErrLimit} {
		if errors.Is(err, category) {
			return category
		}
	}
	return ErrGeneration
}
