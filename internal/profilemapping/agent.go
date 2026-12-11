package profilemapping

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/cloudwego/eino/compose"
)

// Agent runs fixed local validation and mapping stages, without model/tool calls.
type Agent struct {
	graph   compose.Runnable[Input, Result]
	timeout time.Duration
}

// NewAgent compiles validate_source_design → map_profiles → validate_mappings.
// Pure mapping functions use the existing catalog directly, without wrapper interfaces.
func NewAgent(ctx context.Context, cfg AgentConfig) (*Agent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 || cfg.MaxResources <= 0 || cfg.MaxInputBytes <= 0 || cfg.MaxOutputBytes <= 0 {
		return nil, ErrInvalidInput
	}
	if err := EnsureAgentCatalogs(); err != nil {
		return nil, ErrCatalog
	}
	graph := compose.NewGraph[Input, Result]()
	validate := func(ctx context.Context, input Input) (*mappingWork, error) { return prepareInput(ctx, input, cfg) }
	score := func(ctx context.Context, work *mappingWork) (*mappingWork, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		selected := make([]string, 0, len(work.selected))
		for k := range work.selected {
			selected = append(selected, k)
		}
		assessments, rulesHash, err := ScoreReadiness(work.inventory.Resources, work.result.Facts, selected)
		if err != nil {
			return nil, err
		}
		work.result.Readiness = assessments
		work.result.ReadinessRulesHash = rulesHash
		return work, nil
	}
	finish := func(ctx context.Context, work *mappingWork) (Result, error) {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if len(work.result.Mappings)+len(work.result.SkippedResources) != len(work.inventory.Resources) {
			return Result{}, ErrGeneration
		}
		data, err := json.MarshalIndent(work.result, "", "  ")
		if err != nil {
			return Result{}, ErrGeneration
		}
		if len(data) >= cfg.MaxOutputBytes {
			return Result{}, ErrLimit
		} // Reserve trailing newline for CLI.
		return work.result, nil
	}
	if err := graph.AddLambdaNode("validate_source_design", compose.InvokableLambda(validate), compose.WithNodeName("validate_source_design")); err != nil {
		return nil, ErrGeneration
	}
	if err := graph.AddLambdaNode("map_profiles", compose.InvokableLambda(mapProfiles), compose.WithNodeName("map_profiles")); err != nil {
		return nil, ErrGeneration
	}
	if err := graph.AddLambdaNode("score_readiness", compose.InvokableLambda(score), compose.WithNodeName("score_readiness")); err != nil {
		return nil, ErrGeneration
	}
	if err := graph.AddLambdaNode("validate_mappings", compose.InvokableLambda(finish), compose.WithNodeName("validate_mappings")); err != nil {
		return nil, ErrGeneration
	}
	steps := []string{compose.START, "validate_source_design", "map_profiles", "score_readiness", "validate_mappings", compose.END}
	for i := 1; i < len(steps); i++ {
		if err := graph.AddEdge(steps[i-1], steps[i]); err != nil {
			return nil, ErrGeneration
		}
	}
	runnable, err := graph.Compile(ctx, compose.WithMaxRunSteps(6))
	if err != nil {
		return nil, safeError(ctx, err)
	}
	return &Agent{graph: runnable, timeout: cfg.Timeout}, nil
}

// Generate returns a review-required proposal, including unresolved workloads.
// Invalid inputs, cancellation and limit failures return no successful result.
func (a *Agent) Generate(ctx context.Context, input Input) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result, err := a.graph.Invoke(ctx, input)
	if err != nil || ctx.Err() != nil {
		return Result{}, safeError(ctx, err)
	}
	return result, nil
}

func safeError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, category := range []error{context.Canceled, context.DeadlineExceeded, ErrInvalidInput, ErrLimit, ErrCatalog} {
		if errors.Is(err, category) {
			return category
		}
	}
	return ErrGeneration
}
