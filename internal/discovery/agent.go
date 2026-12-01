package discovery

import (
	"context"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/cloudwego/eino/compose"
)

// Default provider pagination permits at most 100 pages × 200 records × 10 categories.
const maxInventoryResources = 200000

// Agent runs a fixed inventory graph without a model, tools or credentials.
type Agent struct {
	graph compose.Runnable[Input, Analysis]
}
type analysisWork struct {
	input  Input
	result Analysis
}

// NewAgent compiles fixed Go stages and performs no network requests.
func NewAgent(ctx context.Context) (*Agent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	graph := compose.NewGraph[Input, Analysis]()
	validate := func(ctx context.Context, input Input) (*analysisWork, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if input.AccountID <= 0 || len(input.Inventory.Resources) > maxInventoryResources || (input.Mode != "" && !input.Mode.Valid()) {
			return nil, ErrInvalidInput
		}
		return &analysisWork{input: input}, nil
	}
	normalize := func(ctx context.Context, work *analysisWork) (*analysisWork, error) {
		inventory, err := evidence.Normalize(ctx, work.input.Inventory, work.input.AccountID)
		if err != nil {
			return nil, err
		}
		work.result.Inventory = inventory
		return work, nil
	}
	evaluate := func(ctx context.Context, work *analysisWork) (*analysisWork, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		findings, review, err := evidence.Evaluate(ctx, work.input.AccountID, work.result.Inventory, work.input.Mode)
		if err != nil {
			return nil, err
		}
		work.result.Findings = findings
		work.result.Review = review
		return work, nil
	}
	finish := func(ctx context.Context, work *analysisWork) (Analysis, error) {
		if err := ctx.Err(); err != nil {
			return Analysis{}, err
		}
		return work.result, nil
	}
	if err := graph.AddLambdaNode("validate_inventory", compose.InvokableLambda(validate), compose.WithNodeName("validate_inventory")); err != nil {
		return nil, ErrAnalysis
	}
	if err := graph.AddLambdaNode("normalize_facts", compose.InvokableLambda(normalize), compose.WithNodeName("normalize_facts")); err != nil {
		return nil, ErrAnalysis
	}
	if err := graph.AddLambdaNode("evaluate_evidence", compose.InvokableLambda(evaluate), compose.WithNodeName("evaluate_evidence")); err != nil {
		return nil, ErrAnalysis
	}
	if err := graph.AddLambdaNode("return_findings", compose.InvokableLambda(finish), compose.WithNodeName("return_findings")); err != nil {
		return nil, ErrAnalysis
	}
	steps := []string{compose.START, "validate_inventory", "normalize_facts", "evaluate_evidence", "return_findings", compose.END}
	for i := 1; i < len(steps); i++ {
		if err := graph.AddEdge(steps[i-1], steps[i]); err != nil {
			return nil, ErrAnalysis
		}
	}
	runnable, err := graph.Compile(ctx, compose.WithMaxRunSteps(6))
	if err != nil {
		return nil, ErrAnalysis
	}
	return &Agent{graph: runnable}, nil
}

// Analyze copies and checks facts synchronously; every invocation owns its state.
func (a *Agent) Analyze(ctx context.Context, input Input) (Analysis, error) {
	result, err := a.graph.Invoke(ctx, input)
	if err != nil {
		return Analysis{}, safeError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return Analysis{}, err
	}
	return result, nil
}
