package landingzone

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino/compose"
)

var namePattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Agent owns a fixed validation → captured-result graph; it makes no external calls.
type Agent struct {
	graph   compose.Runnable[Input, Result]
	timeout time.Duration
}

// NewAgent compiles the capture graph. It neither loads secrets nor invokes Terraform.
func NewAgent(ctx context.Context, cfg Config) (*Agent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 || cfg.MaxInputBytes <= 0 || cfg.MaxOutputBytes <= 0 {
		return nil, ErrInvalidInput
	}
	graph := compose.NewGraph[Input, Result]()
	validate := func(ctx context.Context, input Input) (Input, error) {
		if err := ctx.Err(); err != nil {
			return Input{}, err
		}
		data, err := json.Marshal(input)
		if err != nil {
			return Input{}, ErrInvalidInput
		}
		if len(data) > cfg.MaxInputBytes {
			return Input{}, ErrLimit
		}
		if err := validateInput(input); err != nil {
			return Input{}, err
		}
		input.Approval.ApprovedAt = input.Approval.ApprovedAt.UTC()
		return input, nil
	}
	build := func(ctx context.Context, input Input) (Result, error) {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		result := Result{Version: "landing-zone-capture-v1", Status: "captured", DesignSyncStatus: "not_checked", ExecutionStatus: "not_started", Request: input.Request, Design: input.Design, Approval: input.Approval}
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return Result{}, ErrGeneration
		}
		if len(data) >= cfg.MaxOutputBytes {
			return Result{}, ErrLimit
		}
		return result, nil
	}
	if err := graph.AddLambdaNode("validate_request", compose.InvokableLambda(validate), compose.WithNodeName("validate_request")); err != nil {
		return nil, ErrGeneration
	}
	if err := graph.AddLambdaNode("build_captured_result", compose.InvokableLambda(build), compose.WithNodeName("build_captured_result")); err != nil {
		return nil, ErrGeneration
	}
	for _, edge := range [][2]string{{compose.START, "validate_request"}, {"validate_request", "build_captured_result"}, {"build_captured_result", compose.END}} {
		if err := graph.AddEdge(edge[0], edge[1]); err != nil {
			return nil, ErrGeneration
		}
	}
	runnable, err := graph.Compile(ctx, compose.WithMaxRunSteps(4))
	if err != nil {
		return nil, ErrGeneration
	}
	return &Agent{graph: runnable, timeout: cfg.Timeout}, nil
}

// Generate validates an explicitly confirmed local design reference and request.
// Independent region/zone/names are accepted, without checking design synchronization.
func (a *Agent) Generate(ctx context.Context, input Input) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result, err := a.graph.Invoke(ctx, input)
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil {
		var field *FieldError
		if errors.As(err, &field) {
			return Result{}, field
		}
		for _, safe := range []error{ErrInvalidInput, ErrApproval, ErrLimit, context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, safe) {
				return Result{}, safe
			}
		}
		return Result{}, ErrGeneration
	}
	return result, nil
}

func validateInput(input Input) error {
	if !input.Approval.Approved || input.Approval.ApprovedAt.IsZero() || strings.TrimSpace(input.Approval.Actor) == "" || len(input.Approval.Actor) > 128 || strings.ContainsAny(input.Approval.Actor, "\r\n\x00\x1b") {
		return ErrApproval
	}
	ref := input.Design
	if !validHash(ref.DesignSHA256) || !validHash(ref.InputSHA256) || !validHash(ref.DiagramSHA256) || !namePattern.MatchString(ref.PolicyVersion) || (ref.OptionID != "option1" && ref.OptionID != "option2") {
		return ErrInvalidInput
	}
	return ValidateRequest(input.Request)
}

// ValidateRequest checks syntax only; it does not query account or resource availability.
func ValidateRequest(r Request) error {
	if r.TargetType != "Autoprovision" {
		return &FieldError{Field: "target_type"}
	}
	if !namePattern.MatchString(r.Region) {
		return &FieldError{Field: "region"}
	}
	if !namePattern.MatchString(r.Zone) || !strings.HasPrefix(r.Zone, r.Region+"-") {
		return &FieldError{Field: "zone"}
	}
	suffix := strings.TrimPrefix(r.Zone, r.Region+"-")
	number, err := strconv.Atoi(suffix)
	if err != nil || number <= 0 || strconv.Itoa(number) != suffix {
		return &FieldError{Field: "zone"}
	}
	for _, field := range []struct{ name, value string }{{"vpc_name", r.VPCName}, {"subnet_name", r.SubnetName}, {"security_group_name", r.SecurityGroupName}} {
		if !namePattern.MatchString(field.value) {
			return &FieldError{Field: field.name}
		}
	}
	return nil
}
func validHash(value string) bool {
	data, err := hex.DecodeString(value)
	return err == nil && len(value) == 64 && len(data) == 32
}

// ValidateResult checks the local capture contract; it grants no execution authority.
func ValidateResult(result Result) error {
	if result.Version != "landing-zone-capture-v1" || result.Status != "captured" || result.DesignSyncStatus != "not_checked" || result.ExecutionStatus != "not_started" {
		return ErrInvalidInput
	}
	return validateInput(Input{Request: result.Request, Design: result.Design, Approval: result.Approval})
}
