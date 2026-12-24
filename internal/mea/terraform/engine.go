// Package terraform prepares and applies the ibm-vpc-terraform module for MEA.
package terraform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tfclient "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/terraform"
)

const (
	ModeMock = "mock"
	ModeLive = "live"
)

var allowlistedTypes = map[string]struct{}{
	"ibm_is_vpc":                 {},
	"ibm_is_subnet":              {},
	"ibm_is_security_group":      {},
	"ibm_is_security_group_rule": {},
	"ibm_is_instance":            {},
	"ibm_is_ssh_key":             {},
	"ibm_is_public_gateway":      {},
	"ibm_is_floating_ip":         {},
}

// Config controls module location and live credentials.
type Config struct {
	ModuleDir string
	WorkRoot  string
	APIKey    string
	Mode      string // mock | live | empty=auto
	SSHCIDRs  []string
	SSHPubKey string
	Timeout   time.Duration
}

// PlanInput is derived from Target Design + project context.
type PlanInput struct {
	TenantID    string
	ProjectID   string
	ExecutionID string
	Region      string
	Zone        string
	Prefix      string
	Scope       string // "" (Phase 1), "landing_zone", or "wave_vsis"
	SourceVMIDs []string
}

// PlanResult is the operator-facing plan summary (no secrets / state).
type PlanResult struct {
	WorkDir       string
	PlanSHA256    string
	Summary       map[string]any
	ResourceList  []map[string]string
	SourceVMIDs   []string
	Mode          string
	TfvarsContent string
}

// ApplyResult holds provisioned resource IDs.
type ApplyResult struct {
	VPCID           string
	SubnetID        string
	SecurityGroupID string
	Instances       []InstanceID
	Mode            string
	Outputs         map[string]any
}

// InstanceID maps one source VM to a target VSI id.
type InstanceID struct {
	SourceVMID string
	Name       string
	ID         string
}

// Engine prepares plans and applies them under mock or live mode.
type Engine struct {
	cfg Config
}

// NewEngine resolves mode (mock when no API key unless forced live).
func NewEngine(cfg Config) *Engine {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Minute
	}
	if cfg.WorkRoot == "" {
		cfg.WorkRoot = filepath.Join(os.TempDir(), "maas-mea-terraform")
	}
	if len(cfg.SSHCIDRs) == 0 {
		cfg.SSHCIDRs = []string{"203.0.113.10/32"}
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = os.Getenv("MAAS_TERRAFORM_MODE")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("IBM_API_KEY"))
	}
	if key == "" {
		key = strings.TrimSpace(os.Getenv("IC_API_KEY"))
	}
	cfg.APIKey = key
	if mode != ModeLive && mode != ModeMock {
		if key == "" {
			mode = ModeMock
		} else {
			mode = ModeLive
		}
	}
	if mode == ModeLive && key == "" {
		mode = ModeMock
	}
	cfg.Mode = mode
	if cfg.ModuleDir == "" {
		cfg.ModuleDir = resolveModuleDir()
	}
	return &Engine{cfg: cfg}
}

// Mode returns mock or live.
func (e *Engine) Mode() string { return e.cfg.Mode }

// Plan copies the module, writes tfvars, and builds a plan summary.
func (e *Engine) Plan(ctx context.Context, in PlanInput) (PlanResult, error) {
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	switch scope {
	case "landing_zone":
		// Project-level VPC/subnet/SG once; no VMs required.
	case "wave_vsis":
		if len(in.SourceVMIDs) == 0 {
			return PlanResult{}, errors.New("at least one source VM is required for wave_vsis")
		}
	default:
		if len(in.SourceVMIDs) < 1 {
			return PlanResult{}, errors.New("at least one source VM is required")
		}
	}
	if e.cfg.ModuleDir == "" {
		return PlanResult{}, errors.New("ibm-vpc-terraform module directory is not configured")
	}
	prefix := in.Prefix
	if prefix == "" {
		prefix = "maas"
	}
	prefix = sanitizePrefix(prefix)
	workDir := filepath.Join(e.cfg.WorkRoot, in.ProjectID, in.ExecutionID)
	if err := os.RemoveAll(workDir); err != nil {
		return PlanResult{}, err
	}
	if err := copyModule(e.cfg.ModuleDir, workDir); err != nil {
		return PlanResult{}, err
	}
	tfvars := renderTfvars(in.Region, in.Zone, prefix, e.cfg.SSHCIDRs, e.cfg.SSHPubKey)
	if err := os.WriteFile(filepath.Join(workDir, "terraform.tfvars"), []byte(tfvars), 0o600); err != nil {
		return PlanResult{}, err
	}

	var resources []map[string]string
	if scope != "wave_vsis" {
		resources = append(resources,
			map[string]string{"type": "ibm_is_vpc", "name": prefix + "-vpc", "action": "create"},
			map[string]string{"type": "ibm_is_subnet", "name": prefix + "-subnet", "action": "create"},
			map[string]string{"type": "ibm_is_security_group", "name": prefix + "-sg", "action": "create"},
			map[string]string{"type": "ibm_is_security_group_rule", "name": "ssh_in", "action": "create"},
			map[string]string{"type": "ibm_is_security_group_rule", "name": "intra_sg_in", "action": "create"},
			map[string]string{"type": "ibm_is_security_group_rule", "name": "all_out", "action": "create"},
		)
	}
	vsiCount := 0
	if scope != "landing_zone" {
		for i, vmID := range in.SourceVMIDs {
			resources = append(resources, map[string]string{
				"type":         "ibm_is_instance",
				"name":         fmt.Sprintf("%s-vsi-%02d", prefix, i+1),
				"action":       "create",
				"source_vm_id": vmID,
			})
			vsiCount++
		}
	}
	for _, r := range resources {
		if _, ok := allowlistedTypes[r["type"]]; !ok {
			return PlanResult{}, fmt.Errorf("resource type %s is not allowlisted", r["type"])
		}
	}

	planShape := map[string]int{"vpc": 1, "subnet": 1, "security_group": 1, "vsi": vsiCount}
	if scope == "wave_vsis" {
		planShape = map[string]int{"vsi": vsiCount}
	}
	summary := map[string]any{
		"schema_version": "terraform-plan-summary.v1",
		"mode":           e.cfg.Mode,
		"scope":          scope,
		"region":         in.Region,
		"zone":           in.Zone,
		"prefix":         prefix,
		"plan_shape":     planShape,
		"resource_list":  resources,
		"source_vm_ids":  in.SourceVMIDs,
		"module":         "ibm-vpc-terraform",
		"sg_rules":       "module_defaults",
	}

	if e.cfg.Mode == ModeLive {
		client, err := tfclient.NewClient(tfclient.Config{
			APIKey: e.cfg.APIKey, Timeout: e.cfg.Timeout, MaxResponseBytes: 8 << 20,
		})
		if err != nil {
			return PlanResult{}, err
		}
		defer client.Close()
		group := ""
		if err := client.Login(ctx, workDir, in.Region, group); err != nil {
			return PlanResult{}, err
		}
		if err := client.Init(ctx, workDir); err != nil {
			return PlanResult{}, err
		}
		if err := client.Validate(ctx, workDir); err != nil {
			return PlanResult{}, err
		}
		if err := client.Plan(ctx, workDir); err != nil {
			return PlanResult{}, err
		}
		raw, err := client.Show(ctx, workDir)
		if err != nil {
			return PlanResult{}, err
		}
		if err := enforceAllowlistFromPlanJSON(raw); err != nil {
			return PlanResult{}, err
		}
		summary["live_plan_bytes"] = len(raw)
	} else {
		// Persist a mock plan marker for apply.
		marker, _ := json.Marshal(map[string]any{"mock": true, "resources": resources})
		if err := os.WriteFile(filepath.Join(workDir, "tfplan.mock.json"), marker, 0o600); err != nil {
			return PlanResult{}, err
		}
	}

	canon, err := json.Marshal(summary)
	if err != nil {
		return PlanResult{}, err
	}
	sum := sha256.Sum256(append(canon, []byte(tfvars)...))
	digest := hex.EncodeToString(sum[:])
	summary["plan_sha256"] = digest
	meta, _ := json.Marshal(summary)
	if err := os.WriteFile(filepath.Join(workDir, "plan-summary.json"), meta, 0o600); err != nil {
		return PlanResult{}, err
	}
	return PlanResult{
		WorkDir: workDir, PlanSHA256: digest, Summary: summary, ResourceList: resources,
		SourceVMIDs: in.SourceVMIDs, Mode: e.cfg.Mode, TfvarsContent: tfvars,
	}, nil
}

// Apply runs terraform apply (live) or synthesizes IDs (mock). Requires prior Plan in workDir.
func (e *Engine) Apply(ctx context.Context, workDir string, sourceVMIDs []string) (ApplyResult, error) {
	return e.ApplyScoped(ctx, workDir, "", sourceVMIDs)
}

// ApplyScoped runs terraform apply for Phase 1 (""), "landing_zone", or "wave_vsis" (variable 1..N VMs).
func (e *Engine) ApplyScoped(ctx context.Context, workDir, scope string, sourceVMIDs []string) (ApplyResult, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope != "landing_zone" && len(sourceVMIDs) == 0 {
		return ApplyResult{}, errors.New("at least one source VM is required")
	}
	if e.cfg.Mode == ModeLive {
		client, err := tfclient.NewClient(tfclient.Config{
			APIKey: e.cfg.APIKey, Timeout: e.cfg.Timeout, MaxResponseBytes: 8 << 20,
		})
		if err != nil {
			return ApplyResult{}, err
		}
		defer client.Close()
		if err := client.Apply(ctx, workDir); err != nil {
			return ApplyResult{}, err
		}
		raw, err := client.Outputs(ctx, workDir)
		if err != nil {
			return ApplyResult{}, err
		}
		return parseOutputs(raw, sourceVMIDs, ModeLive)
	}
	// Mock apply.
	var instances []InstanceID
	if scope != "landing_zone" {
		instances = make([]InstanceID, 0, len(sourceVMIDs))
		for i, id := range sourceVMIDs {
			instances = append(instances, InstanceID{
				SourceVMID: id,
				Name:       fmt.Sprintf("vsi-%02d", i+1),
				ID:         "vsi-mock-" + id,
			})
		}
	}
	out := ApplyResult{
		VPCID: "vpc-mock-001", SubnetID: "subnet-mock-001", SecurityGroupID: "sg-mock-001",
		Mode:      ModeMock,
		Instances: instances,
		Outputs: map[string]any{
			"vpc_id": "vpc-mock-001", "subnet_id": "subnet-mock-001", "security_group_id": "sg-mock-001",
			"scope": scope,
		},
	}
	raw, _ := json.Marshal(out)
	_ = os.WriteFile(filepath.Join(workDir, "apply-result.mock.json"), raw, 0o600)
	return out, nil
}

func parseOutputs(raw []byte, sourceVMIDs []string, mode string) (ApplyResult, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ApplyResult{}, err
	}
	get := func(key string) string {
		row, _ := obj[key].(map[string]any)
		if row == nil {
			return ""
		}
		v, _ := row["value"].(string)
		return v
	}
	result := ApplyResult{
		VPCID: get("vpc_id"), SubnetID: get("subnet_id"), SecurityGroupID: get("security_group_id"),
		Mode: mode, Outputs: map[string]any{},
	}
	for k, v := range obj {
		if row, ok := v.(map[string]any); ok {
			result.Outputs[k] = row["value"]
		}
	}
	// Map instances in stable order to source VMs.
	if inst, ok := obj["instances"].(map[string]any); ok {
		if val, ok := inst["value"].(map[string]any); ok {
			names := make([]string, 0, len(val))
			for name := range val {
				names = append(names, name)
			}
			// sort-like: prefer vsi-01 before vsi-02 by name
			for i := 0; i < len(names); i++ {
				for j := i + 1; j < len(names); j++ {
					if names[j] < names[i] {
						names[i], names[j] = names[j], names[i]
					}
				}
			}
			for i, name := range names {
				if i >= len(sourceVMIDs) {
					break
				}
				row, _ := val[name].(map[string]any)
				id, _ := row["id"].(string)
				result.Instances = append(result.Instances, InstanceID{
					SourceVMID: sourceVMIDs[i], Name: name, ID: id,
				})
			}
		}
	}
	if result.VPCID == "" || len(result.Instances) != 2 {
		return ApplyResult{}, errors.New("terraform outputs are incomplete")
	}
	return result, nil
}

func enforceAllowlistFromPlanJSON(raw []byte) error {
	var plan map[string]any
	if err := json.Unmarshal(raw, &plan); err != nil {
		return err
	}
	rc, _ := plan["resource_changes"].([]any)
	for _, item := range rc {
		row, _ := item.(map[string]any)
		typ, _ := row["type"].(string)
		if typ == "" {
			continue
		}
		if _, ok := allowlistedTypes[typ]; !ok {
			return fmt.Errorf("plan contains non-allowlisted type %s", typ)
		}
	}
	return nil
}

func renderTfvars(region, zone, prefix string, cidrs []string, sshKey string) string {
	if zone == "" && region != "" {
		zone = region + "-1"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "region = %q\n", region)
	fmt.Fprintf(&b, "zone = %q\n", zone)
	fmt.Fprintf(&b, "prefix = %q\n", prefix)
	fmt.Fprintf(&b, "instance_count = 2\n")
	fmt.Fprintf(&b, "create_public_gateway = false\n")
	fmt.Fprintf(&b, "create_floating_ips = false\n")
	b.WriteString("allowed_ssh_cidrs = [")
	for i, c := range cidrs {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%q", c)
	}
	b.WriteString("]\n")
	if strings.TrimSpace(sshKey) != "" {
		fmt.Fprintf(&b, "ssh_public_key = %q\n", sshKey)
	} else {
		// Mock-safe placeholder; live runs should set MAAS_SSH_PUBLIC_KEY.
		b.WriteString("ssh_public_key = \"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKeyForMaasTerraformPlanOnly mock@maas\"\n")
	}
	return b.String()
}

func sanitizePrefix(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "maas"
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func resolveModuleDir() string {
	if d := strings.TrimSpace(os.Getenv("MAAS_TERRAFORM_MODULE_DIR")); d != "" {
		return d
	}
	candidates := []string{
		"ibm-vpc-terraform",
		filepath.Join("maas-migration-agent", "ibm-vpc-terraform"),
	}
	wd, _ := os.Getwd()
	for dir := wd; dir != "" && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		for _, rel := range candidates {
			p := filepath.Join(dir, rel)
			if st, err := os.Stat(filepath.Join(p, "main.tf")); err == nil && !st.IsDir() {
				return p
			}
		}
		// also check if cwd is already the module parent
		p := filepath.Join(dir, "ibm-vpc-terraform")
		if st, err := os.Stat(filepath.Join(p, "main.tf")); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func copyModule(src, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasSuffix(name, ".tfstate") || name == ".terraform" {
			continue
		}
		if name == "terraform.tfvars" || strings.HasSuffix(name, ".tfvars") && name != "terraform.tfvars.example" {
			continue
		}
		in, err := os.Open(filepath.Join(src, name))
		if err != nil {
			return err
		}
		outPath := filepath.Join(dst, name)
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		_ = in.Close()
		_ = out.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "main.tf")); err != nil {
		return errors.New("module copy missing main.tf")
	}
	return nil
}
