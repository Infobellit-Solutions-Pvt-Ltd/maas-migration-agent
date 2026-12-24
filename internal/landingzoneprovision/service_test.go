package landingzoneprovision

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
)

func fixture() landingzone.Result {
	return landingzone.Result{Version: "landing-zone-capture-v1", Status: "captured", DesignSyncStatus: "not_checked", ExecutionStatus: "not_started", Request: landingzone.Request{TargetType: "Autoprovision", Region: "ca-tor", Zone: "ca-tor-1", VPCName: "tor-lz-vpc", SubnetName: "tor-lz-windows-1", SecurityGroupName: "tor-lz-windows-sg"}, Design: landingzone.DesignReference{DesignSHA256: strings.Repeat("a", 64), InputSHA256: strings.Repeat("b", 64), DiagramSHA256: strings.Repeat("c", 64), PolicyVersion: "target-design-v3", OptionID: "option1"}, Approval: landingzone.Approval{Approved: true, Actor: "os-uid:1000", ApprovedAt: time.Now().UTC()}}
}
func params() Parameters {
	return Parameters{ResourceGroup: "Default", NetworkCIDR: "10.240.0.0/16", SubnetCIDR: "10.240.1.0/24"}
}
func planJSON() []byte {
	r := fixture().Request
	p := params()
	resources := []map[string]any{}
	for kind, after := range map[string]map[string]any{
		"ibm_is_vpc":                {"name": r.VPCName, "default_security_group_name": r.SecurityGroupName, "no_sg_acl_rules": true},
		"ibm_is_subnet":             {"name": r.SubnetName, "zone": r.Zone, "ipv4_cidr_block": p.SubnetCIDR},
		"ibm_is_vpc_address_prefix": {"zone": r.Zone, "cidr": p.NetworkCIDR},
		"ibm_is_network_acl":        {"rules": []map[string]any{{"action": "deny", "source": "0.0.0.0/0", "destination": "0.0.0.0/0", "direction": "inbound"}, {"action": "deny", "source": "0.0.0.0/0", "destination": "0.0.0.0/0", "direction": "outbound"}}},
	} {
		resources = append(resources, map[string]any{"address": kind + ".test", "mode": "managed", "type": kind, "change": map[string]any{"actions": []string{"create"}, "after": after}})
	}
	data, _ := json.Marshal(map[string]any{"resource_changes": resources})
	return data
}

type fake struct {
	calls []string
	fail  string
	raw   []byte
}

func (f *fake) step(name string) error {
	f.calls = append(f.calls, name)
	if f.fail == name {
		return errors.New("SECRET")
	}
	return nil
}
func (f *fake) Login(context.Context, string, string, string) error { return f.step("login") }
func (f *fake) Account(context.Context, string) ([]byte, error) {
	return []byte(`{"account_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`), f.step("account")
}
func (f *fake) Init(_ context.Context, dir string) error {
	if err := os.WriteFile(filepath.Join(dir, ".terraform.lock.hcl"), []byte("pinned"), 0600); err != nil {
		return err
	}
	return f.step("init")
}
func (f *fake) Validate(context.Context, string) error { return f.step("validate") }
func (f *fake) Plan(_ context.Context, dir string) error {
	if err := os.WriteFile(filepath.Join(dir, "tfplan"), []byte("binary-plan"), 0600); err != nil {
		return err
	}
	return f.step("plan")
}
func (f *fake) Show(context.Context, string) ([]byte, error) {
	raw := f.raw
	if raw == nil {
		raw = planJSON()
	}
	return raw, f.step("show")
}
func (f *fake) Apply(context.Context, string) error { return f.step("apply") }
func (f *fake) Outputs(context.Context, string) ([]byte, error) {
	return []byte(`{"vpc_id":{"value":"test-vpc"}}`), f.step("output")
}
func prepare(t *testing.T, f *fake) *Plan {
	t.Helper()
	p, err := Prepare(t.Context(), f, fixture(), params(), "../../ibm-vpc-terraform", filepath.Join(t.TempDir(), "deployment"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestSequenceExactApprovalAndNoReplay(t *testing.T) {
	f := new(fake)
	p := prepare(t, f)
	if !reflect.DeepEqual(f.calls, []string{"login", "account", "init", "validate", "plan", "show"}) {
		t.Fatal(f.calls)
	}
	if err := Apply(t.Context(), f, p, "yes", "os-uid:1000"); !errors.Is(err, ErrApproval) {
		t.Fatal("unscoped approval accepted", err)
	}
	if err := Apply(t.Context(), f, p, "apply "+p.Digest, "os-uid:1000"); err != nil {
		t.Fatal(err)
	}
	if p.Status != "applied" || f.calls[len(f.calls)-1] != "output" {
		t.Fatal("not applied")
	}
	if err := Apply(t.Context(), f, p, "apply "+p.Digest, "os-uid:1000"); !errors.Is(err, ErrApproval) {
		t.Fatal("apply replayed", err)
	}
	for _, name := range []string{"execution-plan.json", "terraform.tfvars.json", "apply-approval.json", "execution-status.json", "terraform-outputs.json"} {
		info, err := os.Stat(filepath.Join(p.Directory, name))
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
			t.Fatal("private artifacts", err)
		}
	}
	vars, err := os.ReadFile(filepath.Join(p.Directory, "terraform.tfvars.json"))
	if err != nil || strings.Contains(string(vars), "api_key") {
		t.Fatal("credential variable persisted", err)
	}
}
func TestChangedPlansFailuresAndCancellation(t *testing.T) {
	for _, name := range []string{"tfplan", "main.tf", "terraform.tfvars.json", ".terraform.lock.hcl"} {
		f := new(fake)
		p := prepare(t, f)
		if err := os.WriteFile(filepath.Join(p.Directory, name), []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := Apply(t.Context(), f, p, "apply "+p.Digest, "os-uid:1000"); !errors.Is(err, ErrApproval) {
			t.Fatal("tampering accepted", err)
		}
	}
	for _, step := range []string{"login", "init", "validate", "plan", "show"} {
		f := &fake{fail: step}
		_, err := Prepare(t.Context(), f, fixture(), params(), "../../ibm-vpc-terraform", filepath.Join(t.TempDir(), "deployment"))
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatal("unsafe failure", err)
		}
		for _, call := range f.calls {
			if call == "apply" {
				t.Fatal("auto apply")
			}
		}
	}
	f := &fake{fail: "apply"}
	p := prepare(t, f)
	if err := Apply(t.Context(), f, p, "apply "+p.Digest, "os-uid:1000"); !errors.Is(err, ErrReconcile) || p.Status != "reconciliation_required" {
		t.Fatal(err)
	}
	if err := Apply(t.Context(), f, p, "apply "+p.Digest, "os-uid:1000"); !errors.Is(err, ErrApproval) {
		t.Fatal("uncertain submission replayed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Prepare(ctx, new(fake), fixture(), params(), "../../ibm-vpc-terraform", filepath.Join(t.TempDir(), "deployment")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestRejectWrongScopeAndUnsafePlan(t *testing.T) {
	for _, p := range []Parameters{{"-bad", "10.240.0.0/16", "10.240.1.0/24"}, {"Default", "10.240.0.0/16", "10.1.0.0/24"}, {"Default", "10.240.0.0/16", "10.240.1.1/24"}} {
		if ValidateParameters(fixture().Request, p) == nil {
			t.Fatal("bad network input")
		}
	}
	r := fixture().Request
	r.PublicIP = true
	if ValidateParameters(r, params()) == nil {
		t.Fatal("floating IP unsupported scope accepted")
	}
	for _, change := range []func(map[string]any){
		func(v map[string]any) { v["resource_changes"].([]any)[0].(map[string]any)["type"] = "ibm_tg_gateway" },
		func(v map[string]any) {
			v["resource_changes"].([]any)[0].(map[string]any)["change"].(map[string]any)["actions"] = []string{"delete", "create"}
		},
		func(v map[string]any) { v["resource_changes"] = []any{} },
	} {
		var value map[string]any
		_ = json.Unmarshal(planJSON(), &value)
		change(value)
		raw, _ := json.Marshal(value)
		if _, err := validatePlan(raw, fixture().Request, params()); !errors.Is(err, ErrPlan) {
			t.Fatal("unsafe plan accepted", err)
		}
	}
}

func TestPinnedTemplateMockPlan(t *testing.T) {
	raw, err := os.ReadFile("testdata/mock-plan.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validatePlan(raw, fixture().Request, params()); err != nil {
		t.Fatal("actual provider-mocked template plan rejected", err)
	}
}

func TestSubnetSizeBounds(t *testing.T) {
	for _, tt := range []struct {
		network, subnet string
		valid           bool
	}{
		{"10.240.0.0/16", "10.240.1.0/29", true},
		{"10.240.0.0/16", "10.240.1.0/30", false},
		{"10.0.0.0/8", "10.0.0.0/8", false},
		{"10.0.0.0/8", "10.0.0.0/9", true},
	} {
		p := params()
		p.NetworkCIDR, p.SubnetCIDR = tt.network, tt.subnet
		if (ValidateParameters(fixture().Request, p) == nil) != tt.valid {
			t.Fatal("incorrect subnet size validation")
		}
	}
}
