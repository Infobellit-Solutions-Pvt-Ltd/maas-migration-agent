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
func NewAgent(ctx context.Context, cfg AgentConfig) (*Agent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 || cfg.MaxResources <= 0 || cfg.MaxInputBytes <= 0 || cfg.MaxOutputBytes <= 0 {
		return nil, ErrInvalidInput
	}
	// Empty AppDir uses embedded package rules (Profile Mapping pattern).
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
		{"AuthorSecurity", authorSecurity},
		{"BuildBothOptions", buildBothOptions},
		{"ValidateOptions", validateOptions},
		{"Recommend", recommend},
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
				drawio, err := renderDrawio(ctx, work.result.Options[i], refs.icons, cfg.MaxOutputBytes-total)
				if err != nil {
					return nil, err
				}
				work.result.Options[i].Drawio = drawio
				work.result.Options[i].DrawioHash = digest([]byte(drawio))
				total += len(drawio)
			}
			return work, nil
		}},
	}
	for _, node := range nodes {
		if err := graph.AddLambdaNode(node.name, compose.InvokableLambda(node.call), compose.WithNodeName(node.name)); err != nil {
			return nil, ErrGeneration
		}
	}
	if err := graph.AddLambdaNode("Report", compose.InvokableLambda(func(ctx context.Context, work *designWork) (Result, error) {
		return finish(ctx, work, cfg)
	}), compose.WithNodeName("Report")); err != nil {
		return nil, ErrGeneration
	}
	edges := [][2]string{
		{compose.START, "LoadSelection"},
		{"LoadSelection", "ValidateRequirements"},
		{"BuildBothOptions", "ValidateOptions"},
		{"ValidateOptions", "Recommend"},
		{"Recommend", "RenderDiagrams"},
		{"RenderDiagrams", "Report"},
		{"Report", compose.END},
	}
	for _, edge := range edges {
		if err := graph.AddEdge(edge[0], edge[1]); err != nil {
			return nil, ErrGeneration
		}
	}
	reqBranch := compose.NewGraphBranch(func(ctx context.Context, work *designWork) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if work.result.Status == "BLOCK" || work.result.Status == "NEEDS_INPUT" {
			return "Report", nil
		}
		return "AuthorSecurity", nil
	}, map[string]bool{"Report": true, "AuthorSecurity": true})
	if err := graph.AddBranch("ValidateRequirements", reqBranch); err != nil {
		return nil, ErrGeneration
	}
	secBranch := compose.NewGraphBranch(func(ctx context.Context, work *designWork) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if work.result.Status == "BLOCK" || work.result.Status == "NEEDS_INPUT" {
			return "Report", nil
		}
		return "BuildBothOptions", nil
	}, map[string]bool{"Report": true, "BuildBothOptions": true})
	if err := graph.AddBranch("AuthorSecurity", secBranch); err != nil {
		return nil, ErrGeneration
	}
	runnable, err := graph.Compile(ctx, compose.WithMaxRunSteps(12))
	if err != nil {
		return nil, ErrGeneration
	}
	return &Agent{graph: runnable, timeout: cfg.Timeout}, nil
}

// Generate returns diagnostics or a review-required design set, never approval.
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
	report.WriteString("Design only: no resources created, no deployment or migration authorized.\n\n")
	if result.SecurityGroupPolicy != nil {
		fmt.Fprintf(&report, "Security group default action: %s (%d rules, %d untranslated).\n\n",
			result.SecurityGroupPolicy.DefaultAction, len(result.SecurityGroupPolicy.Rules), len(result.SecurityGroupPolicy.Untranslated))
	}
	for _, rule := range result.Rules {
		fmt.Fprintf(&report, "- %s %s: %s\n", rule.ID, rule.Status, rule.Message)
	}
	if len(result.Options) > 0 {
		fmt.Fprintf(&report, "\nRecommended: %s (from requirements.access × controls).\n", result.RecommendedOption)
		report.WriteString("\n| Option | Access | Controls | FIPs | Gateway | SG | ACL |\n|---|---|---|---:|---|---:|---:|\n")
		for _, c := range result.OptionComparison {
			fmt.Fprintf(&report, "| %s | %s | %s | %d | %t | %d | %d |\n",
				c.OptionID, c.Access, c.Controls, c.FloatingIPCount, c.PublicGateway, c.SGRuleCount, c.ACLRuleCount)
		}
		subnets, groups := 1, 1
		if len(result.Options) > 0 {
			if n := len(result.Options[0].Subnets); n > 0 {
				subnets = n
			}
			if n := len(result.Options[0].SecurityGroupSet); n > 0 {
				groups = n
			} else {
				seen := map[string]bool{}
				for _, w := range result.Options[0].Workloads {
					seen[w.SecurityGroup] = true
				}
				if len(seen) > 0 {
					groups = len(seen)
				}
			}
		}
		fmt.Fprintf(&report, "\nPlan shape: 1 VPC, %d subnet(s), %d security group(s), VSIs for each selected workload.\n", subnets, groups)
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
