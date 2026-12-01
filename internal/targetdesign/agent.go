package targetdesign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/compose"
)

// Agent owns immutable local references and a fixed, offline Eino graph.
type Agent struct {
	graph   compose.Runnable[Input, Result]
	timeout time.Duration
}

// NewAgent validates bounds, loads local references, then compiles fixed stages.
// Configuration errors never trigger network requests or mutate source artifacts.
func NewAgent(ctx context.Context, cfg AgentConfig) (*Agent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 || cfg.MaxResources <= 0 || cfg.MaxInputBytes <= 0 || cfg.MaxOutputBytes <= 0 {
		return nil, ErrInvalidInput
	}
	if cfg.AppDir == "" {
		cfg.AppDir = "."
	}
	refs, err := loadReferences(cfg)
	if err != nil {
		return nil, err
	}
	graph := compose.NewGraph[Input, Result]()
	if err := graph.AddLambdaNode("LoadSelection", compose.InvokableLambda(func(ctx context.Context, input Input) (*designWork, error) {
		return prepareInput(ctx, input, cfg, refs)
	}), compose.WithNodeName("LoadSelection")); err != nil {
		return nil, ErrGeneration
	}
	nodes := []struct {
		name string
		call func(context.Context, *designWork) (*designWork, error)
	}{
		{"ValidateRequirements", validateRequirements},
		{"BuildBothOptions", func(ctx context.Context, work *designWork) (*designWork, error) {
			return buildBothOptions(ctx, work)
		}},
		{"ValidateOptions", validateOptions}, {"Recommend", recommend},
		{"RenderDiagrams", func(ctx context.Context, work *designWork) (*designWork, error) {
			total := 0
			for i := range work.result.Options {
				svg, err := renderSVG(ctx, work.result.Options[i], refs.icons, cfg.MaxOutputBytes-total)
				if err != nil {
					return nil, err
				}
				work.result.Options[i].Diagram = svg
				work.result.Options[i].DiagramHash = digest([]byte(svg))
				total += len(svg)
			}
			return work, nil
		}},
	}
	for _, node := range nodes {
		if err := graph.AddLambdaNode(node.name, compose.InvokableLambda(node.call), compose.WithNodeName(node.name)); err != nil {
			return nil, ErrGeneration
		}
	}
	if err := graph.AddLambdaNode("Report", compose.InvokableLambda(func(ctx context.Context, work *designWork) (Result, error) { return finish(ctx, work, cfg) }), compose.WithNodeName("Report")); err != nil {
		return nil, ErrGeneration
	}
	edges := [][2]string{{compose.START, "LoadSelection"}, {"LoadSelection", "ValidateRequirements"}, {"BuildBothOptions", "ValidateOptions"}, {"ValidateOptions", "Recommend"}, {"Recommend", "RenderDiagrams"}, {"RenderDiagrams", "Report"}, {"Report", compose.END}}
	for _, edge := range edges {
		if err := graph.AddEdge(edge[0], edge[1]); err != nil {
			return nil, ErrGeneration
		}
	}
	branch := compose.NewGraphBranch(func(ctx context.Context, work *designWork) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if work.result.Status == "BLOCK" || work.result.Status == "NEEDS_INPUT" {
			return "Report", nil
		}
		return "BuildBothOptions", nil
	}, map[string]bool{"Report": true, "BuildBothOptions": true})
	if err := graph.AddBranch("ValidateRequirements", branch); err != nil {
		return nil, ErrGeneration
	}
	runnable, err := graph.Compile(ctx, compose.WithMaxRunSteps(10))
	if err != nil {
		return nil, ErrGeneration
	}
	return &Agent{graph: runnable, timeout: cfg.Timeout}, nil
}

// Generate returns diagnostics or a review-required pair of designs, never approval.
func (a *Agent) Generate(ctx context.Context, input Input) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result, err := a.graph.Invoke(ctx, input)
	if err != nil || ctx.Err() != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		for _, safe := range []error{context.Canceled, context.DeadlineExceeded, ErrInvalidInput, ErrLimit, ErrReferences} {
			if errors.Is(err, safe) {
				return Result{}, safe
			}
		}
		return Result{}, ErrGeneration
	}
	return result, nil
}

func finish(ctx context.Context, work *designWork, cfg AgentConfig) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result := work.result
	if result.Status != "PASS" {
		for i := range result.Rules {
			if result.Rules[i].ID == "D4" {
				result.Rules[i].Status = "NOT_RUN"
				result.Rules[i].Message = "Design checks were skipped because prerequisites are incomplete."
			}
		}
	}
	var report strings.Builder
	fmt.Fprintf(&report, "# Target Design\n\nStatus: %s. Review required.\n\n", result.Status)
	report.WriteString("Design only: no resources created, no deployment or migration authorized.\n\nSecurity policies are deferred: SG and ACL locations are shown, but no firewall rules or configured default actions are generated.\n\n")
	for _, rule := range result.Rules {
		fmt.Fprintf(&report, "- %s %s: %s\n", rule.ID, rule.Status, rule.Message)
	}
	if len(result.Options) > 0 {
		fmt.Fprintf(&report, "\nRecommended: %s (based only on requested access).\n", result.RecommendedOption)
		report.WriteString("\n| Option | Workloads | Floating IPs | Gateway | Security policy |\n|---|---:|---:|---|---|\n")
		for _, option := range result.Options {
			exposed := 0
			for _, vm := range option.Workloads {
				if vm.FloatingIP {
					exposed++
				}
			}
			fmt.Fprintf(&report, "| %s | %d | %d | %t | %s |\n", option.ID, len(option.Workloads), exposed, option.PublicGateway, option.SecurityPolicyStatus)
		}
		report.WriteString("\nOption 1: a public gateway provides outbound internet access without workload floating IPs.\nOption 2: a floating IP is proposed for each explicitly public workload; private workloads use a public gateway for outbound access.\n\nA floating IP is a public address associated with a VM network interface. It is not allocated by this stage. Public gateways use source-address translation (SNAT); floating IPs use destination-address translation (DNAT). These describe proposed connectivity, not permitted traffic. Firewall policies must be designed and reviewed later.\n\nAll IDs are planned symbols. No public IP addresses are invented. Target zone mapping is operator-supplied. Live profile availability, images, storage, routing, quotas and network ranges need deployment validation.\n")
	}
	for _, warning := range result.Warnings {
		fmt.Fprintf(&report, "\nWarning: %s\n", warning)
	}
	fmt.Fprintf(&report, "\nInput SHA256: %s\nPolicy: %s\n", result.InputHash, result.PolicyVersion)
	result.Report = report.String()
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return Result{}, ErrGeneration
	}
	total := len(data) + 1 + len(result.Report)
	for _, option := range result.Options {
		total += len(option.Diagram)
	}
	if total > cfg.MaxOutputBytes {
		return Result{}, ErrLimit
	}
	return result, nil
}
