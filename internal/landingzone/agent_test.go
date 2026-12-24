package landingzone

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/compose"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }
func config() Config {
	return Config{Timeout: time.Second, MaxInputBytes: 64 << 10, MaxOutputBytes: 64 << 10}
}
func fixture() Input {
	return Input{Request: Request{TargetType: "Autoprovision", Region: "ca-tor", Zone: "ca-tor-1", VPCName: "tor-lz-vpc", SubnetName: "tor-lz-windows-1", SecurityGroupName: "tor-lz-windows-sg"}, Design: DesignReference{DesignSHA256: strings.Repeat("a", 64), InputSHA256: strings.Repeat("b", 64), PolicyVersion: "target-design-v3", OptionID: "option1", DiagramSHA256: strings.Repeat("c", 64)}, Approval: Approval{Approved: true, Actor: "os-uid:1000", ApprovedAt: time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)}}
}
func agent(t *testing.T, cfg Config) *Agent {
	t.Helper()
	a, err := NewAgent(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func TestCapturedGraphAndImmutableInput(t *testing.T) {
	a := agent(t, config())
	input := fixture()
	before := input
	var nodes []string
	handler := callbacks.NewHandlerBuilder().OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
		if info.Component == "Lambda" {
			nodes = append(nodes, info.Name)
		}
		return ctx
	}).Build()
	result, err := a.graph.Invoke(t.Context(), input, compose.WithCallbacks(handler))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(nodes, []string{"validate_request", "build_captured_result"}) {
		t.Fatal(nodes)
	}
	if result.Status != "captured" || result.DesignSyncStatus != "not_checked" || result.ExecutionStatus != "not_started" || ValidateResult(result) != nil {
		t.Fatal("incorrect capture contract")
	}
	if input != before || result.Request != input.Request || result.Design != input.Design || result.Approval != input.Approval {
		t.Fatal("input changed")
	}
	result.ExecutionStatus = "applied"
	if ValidateResult(result) == nil {
		t.Fatal("execution claim accepted")
	}
}
func TestInvalidFieldsAndSafeErrors(t *testing.T) {
	for _, tt := range []struct {
		field  string
		change func(*Input)
	}{
		{"target_type", func(i *Input) { i.Request.TargetType = "Manual" }},
		{"region", func(i *Input) { i.Request.Region = "" }},
		{"zone", func(i *Input) { i.Request.Zone = "us-south-1" }},
		{"zone", func(i *Input) { i.Request.Zone = "ca-tor-01" }},
		{"zone", func(i *Input) { i.Request.Zone = "ca-tor-0" }},
		{"vpc_name", func(i *Input) { i.Request.VPCName = "TEST_SECRET/invalid" }},
		{"subnet_name", func(i *Input) { i.Request.SubnetName = strings.Repeat("a", 64) }},
		{"security_group_name", func(i *Input) { i.Request.SecurityGroupName = "" }},
	} {
		input := fixture()
		tt.change(&input)
		_, err := agent(t, config()).Generate(t.Context(), input)
		var field *FieldError
		if !errors.As(err, &field) || field.Field != tt.field || !errors.Is(err, ErrInvalidInput) || strings.Contains(err.Error(), "TEST_SECRET") {
			t.Fatal("invalid field diagnostics", err)
		}
	}
	for _, change := range []func(*Input){func(i *Input) { i.Approval.Approved = false }, func(i *Input) { i.Approval.Actor = "" }, func(i *Input) { i.Approval.ApprovedAt = time.Time{} }, func(i *Input) { i.Approval.Actor = "actor\x1bsecret" }} {
		input := fixture()
		change(&input)
		if _, err := agent(t, config()).Generate(t.Context(), input); !errors.Is(err, ErrApproval) {
			t.Fatal(err)
		}
	}
	for _, change := range []func(*Input){func(i *Input) { i.Design.DesignSHA256 = "invalid" }, func(i *Input) { i.Design.OptionID = "../../secret" }, func(i *Input) { i.Design.PolicyVersion = "" }} {
		input := fixture()
		change(&input)
		if _, err := agent(t, config()).Generate(t.Context(), input); !errors.Is(err, ErrInvalidInput) {
			t.Fatal(err)
		}
	}
}
func TestBudgetsCancellationAndConcurrency(t *testing.T) {
	input := fixture()
	a := agent(t, config())
	expected, err := a.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			got, err := a.Generate(t.Context(), input)
			if err != nil || got != expected {
				t.Error("concurrent capture changed", err)
			}
		})
	}
	wg.Wait()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.Generate(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, change := range []func(*Config){func(c *Config) { c.MaxInputBytes = 1 }, func(c *Config) { c.MaxOutputBytes = 1 }} {
		cfg := config()
		change(&cfg)
		if _, err := agent(t, cfg).Generate(t.Context(), input); !errors.Is(err, ErrLimit) {
			t.Fatal(err)
		}
	}
	expired, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()
	if _, err := agent(t, config()).Generate(expired, input); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	cfg := config()
	cfg.MaxInputBytes = 0
	if _, err := NewAgent(t.Context(), cfg); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
	data, err := json.Marshal(expected)
	if err != nil || strings.Contains(string(data), "api_key") {
		t.Fatal("unexpected credential field", err)
	}
}
