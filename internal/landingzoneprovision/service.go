// Package landingzoneprovision prepares and applies explicitly approved saved plans.
package landingzoneprovision

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
)

// Safe errors never include subprocess output or credentials.
var (
	ErrInput     = errors.New("invalid landing-zone execution input")
	ErrOperation = errors.New("landing-zone Terraform operation failed")
	ErrPlan      = errors.New("terraform plan differs from the allowed closed network skeleton")
	ErrApproval  = errors.New("exact saved-plan approval required")
	ErrReconcile = errors.New("apply outcome requires manual reconciliation; do not replay creation")
)

// Executor is consumed here; credential handling remains in the process adapter.
type Executor interface {
	Login(context.Context, string, string, string) error
	Account(context.Context, string) ([]byte, error)
	Init(context.Context, string) error
	Validate(context.Context, string) error
	Plan(context.Context, string) error
	Show(context.Context, string) ([]byte, error)
	Apply(context.Context, string) error
	Outputs(context.Context, string) ([]byte, error)
}

// Parameters are independent customer execution inputs, not copied from Target Design.
type Parameters struct {
	ResourceGroup string `json:"resource_group"`
	NetworkCIDR   string `json:"network_cidr"`
	SubnetCIDR    string `json:"subnet_cidr"`
}

// Change is an allowlisted creation displayed before applying.
type Change struct {
	Address string `json:"address"`
	Type    string `json:"type"`
}

// Plan binds the customer request, account, pinned configuration and saved binary plan.
type Plan struct {
	Directory  string              `json:"-"`
	Status     string              `json:"status"`
	AccountID  string              `json:"account_id"`
	Request    landingzone.Request `json:"request"`
	Parameters Parameters          `json:"parameters"`
	Changes    []Change            `json:"changes"`
	Digest     string              `json:"plan_sha256"`
	Snapshot   map[string]string   `json:"artifact_sha256"`
}

//go:embed template-manifest.json
var templateManifest embed.FS

const maxArtifactBytes = 32 << 20

var groupPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,127}$`)
var accountPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func hash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

// ValidateParameters validates the network-only scope before authentication or file writes.
func ValidateParameters(request landingzone.Request, p Parameters) error {
	if landingzone.ValidateRequest(request) != nil || request.PublicIP || !groupPattern.MatchString(p.ResourceGroup) {
		return ErrInput
	}
	suffix := request.Zone[len(request.Region)+1:]
	n, err := strconv.Atoi(suffix)
	if err != nil || n < 1 || n > 3 {
		return ErrInput
	}
	network, e1 := netip.ParsePrefix(p.NetworkCIDR)
	subnet, e2 := netip.ParsePrefix(p.SubnetCIDR)
	if e1 != nil || e2 != nil || !network.Addr().Is4() || !subnet.Addr().Is4() || network != network.Masked() || subnet != subnet.Masked() || network.Bits() > subnet.Bits() || !network.Contains(subnet.Addr()) || subnet.Bits() < 9 || subnet.Bits() > 29 {
		return ErrInput
	}
	return nil
}

// Prepare runs login → init → validate → plan. It never applies or retries.
// A fresh private directory is mandatory; existing state must be reconciled manually.
func Prepare(ctx context.Context, executor Executor, record landingzone.Result, p Parameters, moduleDir, dir string) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if executor == nil || landingzone.ValidateResult(record) != nil || ValidateParameters(record.Request, p) != nil {
		return nil, ErrInput
	}
	files, err := loadTemplate(moduleDir)
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, ErrOperation
	}
	plan := &Plan{Directory: dir, Status: "preparing", Request: record.Request, Parameters: p}
	if writeStatus(dir, "preparing") != nil {
		return nil, ErrOperation
	}
	vars := map[string]any{"region": record.Request.Region, "zone": record.Request.Zone, "vpc_name": record.Request.VPCName, "subnet_name": record.Request.SubnetName, "security_group_name": record.Request.SecurityGroupName, "public_ip": false, "resource_group": p.ResourceGroup, "network_cidr": p.NetworkCIDR, "subnet_cidr": p.SubnetCIDR}
	data, err := json.MarshalIndent(vars, "", "  ")
	if err != nil {
		return nil, ErrInput
	}
	files["terraform.tfvars.json"] = append(data, '\n')
	var outputs []commandio.File
	for name, data := range files {
		outputs = append(outputs, commandio.File{Path: filepath.Join(dir, name), Data: data})
	}
	if commandio.WriteNewFiles(outputs) != nil {
		return nil, ErrOperation
	}
	fail := func(err error) (*Plan, error) {
		_ = writeStatus(dir, "planning_failed")
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, err
	}
	operationError := func(err error) error {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return ErrOperation
	}
	if err := executor.Login(ctx, dir, record.Request.Region, p.ResourceGroup); err != nil {
		return fail(operationError(err))
	}
	account, err := executor.Account(ctx, dir)
	if err != nil {
		return fail(operationError(err))
	}
	var identity struct {
		AccountID string `json:"account_id"`
		ID        string `json:"id"`
	}
	if json.Unmarshal(account, &identity) != nil {
		return fail(ErrOperation)
	}
	plan.AccountID = identity.AccountID
	if plan.AccountID == "" {
		plan.AccountID = identity.ID
	}
	if !accountPattern.MatchString(plan.AccountID) {
		return fail(ErrOperation)
	}
	for _, step := range []func(context.Context, string) error{executor.Init, executor.Validate, executor.Plan} {
		if err := step(ctx, dir); err != nil {
			return fail(operationError(err))
		}
	}
	raw, err := executor.Show(ctx, dir)
	if err != nil {
		return fail(operationError(err))
	}
	plan.Changes, err = validatePlan(raw, record.Request, p)
	if err != nil {
		return fail(err)
	}
	snapshot, err := fingerprint(dir)
	if err != nil {
		return fail(err)
	}
	plan.Snapshot = snapshot
	plan.Digest = hashJSON(struct {
		Account    string
		Request    landingzone.Request
		Parameters Parameters
		Snapshot   map[string]string
	}{plan.AccountID, plan.Request, p, snapshot})
	plan.Status = "planned"
	data, err = json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return fail(ErrOperation)
	}
	if commandio.WriteNewFiles([]commandio.File{{Path: filepath.Join(dir, "execution-plan.json"), Data: append(data, '\n')}}) != nil {
		return fail(ErrOperation)
	}
	if writeStatus(dir, "planned") != nil {
		return fail(ErrOperation)
	}
	return plan, nil
}

// Apply verifies the unchanged saved plan and an exact interactive approval phrase.
// Failure/cancellation after starting apply requires reconciliation, never automatic replay.
func Apply(ctx context.Context, executor Executor, plan *Plan, approval, actor string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if executor == nil || plan == nil || plan.Status != "planned" || approval != "apply "+plan.Digest || !regexp.MustCompile(`^os-uid:[0-9]+$`).MatchString(actor) {
		return ErrApproval
	}
	current, err := fingerprint(plan.Directory)
	if err != nil || hashJSON(current) != hashJSON(plan.Snapshot) {
		return ErrApproval
	}
	expected := hashJSON(struct {
		Account    string
		Request    landingzone.Request
		Parameters Parameters
		Snapshot   map[string]string
	}{plan.AccountID, plan.Request, plan.Parameters, current})
	if expected != plan.Digest {
		return ErrApproval
	}
	var status struct {
		Status string `json:"status"`
	}
	if commandio.ReadJSON(filepath.Join(plan.Directory, "execution-status.json"), 4096, &status) != nil || status.Status != "planned" {
		return ErrApproval
	}
	approvalJSON, _ := json.MarshalIndent(map[string]string{"actor": actor, "plan_sha256": plan.Digest, "decision": "apply"}, "", "  ")
	if commandio.WriteNewFiles([]commandio.File{{Path: filepath.Join(plan.Directory, "apply-approval.json"), Data: append(approvalJSON, '\n')}}) != nil {
		return ErrApproval
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if writeStatus(plan.Directory, "applying") != nil {
		return ErrOperation
	}
	plan.Status = "applying"
	if executor.Apply(ctx, plan.Directory) != nil {
		plan.Status = "reconciliation_required"
		_ = writeStatus(plan.Directory, plan.Status)
		return ErrReconcile
	}
	plan.Status = "applied"
	if writeStatus(plan.Directory, "applied") != nil {
		return ErrReconcile
	}
	data, err := executor.Outputs(ctx, plan.Directory)
	if err != nil || len(data) > maxArtifactBytes || !json.Valid(data) {
		return ErrOperation
	}
	if commandio.WriteNewFiles([]commandio.File{{Path: filepath.Join(plan.Directory, "terraform-outputs.json"), Data: data}}) != nil {
		return ErrOperation
	}
	return nil
}
func hashJSON(value any) string { data, _ := json.Marshal(value); return hash(data) }
func loadTemplate(dir string) (map[string][]byte, error) {
	data, _ := templateManifest.ReadFile("template-manifest.json")
	var expected map[string]string
	if json.Unmarshal(data, &expected) != nil {
		return nil, ErrOperation
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ErrOperation
	}
	defer func() { _ = root.Close() }()
	files := map[string][]byte{}
	for name, digest := range expected {
		file, err := root.Open(name)
		if err != nil {
			return nil, ErrOperation
		}
		data, err := io.ReadAll(io.LimitReader(file, 128<<10))
		_ = file.Close()
		if err != nil || hash(data) != digest {
			return nil, ErrOperation
		}
		files[name] = data
	}
	return files, nil
}
func fingerprint(dir string) (map[string]string, error) {
	names := []string{"main.tf", "variables.tf", "outputs.tf", "versions.tf", "terraform.tfvars.json", ".terraform.lock.hcl", "tfplan"}
	snapshot := map[string]string{}
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxArtifactBytes {
			return nil, ErrOperation
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, ErrOperation
		}
		data, err := io.ReadAll(io.LimitReader(file, maxArtifactBytes+1))
		closeErr := file.Close()
		if err != nil || closeErr != nil || len(data) > maxArtifactBytes {
			return nil, ErrOperation
		}
		snapshot[name] = hash(data)
	}
	for _, name := range []string{"terraform.tfstate", "terraform.tfstate.backup"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return nil, ErrApproval
		}
	}
	return snapshot, nil
}
func writeStatus(dir, status string) error {
	data, _ := json.Marshal(map[string]string{"status": status})
	file, err := os.CreateTemp(dir, ".execution-status-")
	if err != nil {
		return ErrOperation
	}
	temp := file.Name()
	defer func() { _ = os.Remove(temp) }()
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return ErrOperation
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return ErrOperation
	}
	if file.Close() != nil {
		return ErrOperation
	}
	if os.Rename(temp, filepath.Join(dir, "execution-status.json")) != nil {
		return ErrOperation
	}
	return nil
}

func validatePlan(raw []byte, request landingzone.Request, p Parameters) ([]Change, error) {
	if len(raw) > 64<<20 {
		return nil, ErrPlan
	}
	var plan struct {
		Errored         bool `json:"errored"`
		ResourceChanges []struct {
			Address, Type, Mode string
			Change              struct {
				Actions      []string
				After        map[string]any
				AfterUnknown map[string]any `json:"after_unknown"`
			}
		} `json:"resource_changes"`
	}
	if json.Unmarshal(raw, &plan) != nil || plan.Errored || len(plan.ResourceChanges) > 32 {
		return nil, ErrPlan
	}
	counts := map[string]int{}
	var changes []Change
	allowed := map[string]bool{"ibm_is_vpc": true, "ibm_is_subnet": true, "ibm_is_vpc_address_prefix": true, "ibm_is_network_acl": true}
	for _, resource := range plan.ResourceChanges {
		if resource.Mode == "data" {
			if resource.Type != "ibm_resource_group" && resource.Type != "ibm_is_vpc" && resource.Type != "ibm_is_vpc_address_prefixes" {
				return nil, ErrPlan
			}
			continue
		}
		if !allowed[resource.Type] || len(resource.Change.Actions) != 1 || resource.Change.Actions[0] != "create" {
			return nil, ErrPlan
		}
		after := resource.Change.After
		switch resource.Type {
		case "ibm_is_vpc":
			if after["name"] != request.VPCName || after["default_security_group_name"] != request.SecurityGroupName || after["no_sg_acl_rules"] != true {
				return nil, ErrPlan
			}
		case "ibm_is_subnet":
			if after["name"] != request.SubnetName || after["zone"] != request.Zone || after["ipv4_cidr_block"] != p.SubnetCIDR {
				return nil, ErrPlan
			}
		case "ibm_is_vpc_address_prefix":
			if after["zone"] != request.Zone || after["cidr"] != p.NetworkCIDR {
				return nil, ErrPlan
			}
		case "ibm_is_network_acl":
			rules, ok := after["rules"].([]any)
			if !ok && resource.Change.AfterUnknown["rules"] == true {
				// IBM represents computed IDs and inline rules as unknown at plan.
				// The checksum-verified template supplies the literal deny-all policy.
				break
			}
			if !ok || len(rules) != 2 {
				return nil, ErrPlan
			}
			directions := map[string]bool{}
			for _, r := range rules {
				rule, ok := r.(map[string]any)
				if !ok || rule["action"] != "deny" || rule["source"] != "0.0.0.0/0" || rule["destination"] != "0.0.0.0/0" {
					return nil, ErrPlan
				}
				direction, ok := rule["direction"].(string)
				if !ok || directions[direction] {
					return nil, ErrPlan
				}
				directions[direction] = true
			}
			if !directions["inbound"] || !directions["outbound"] {
				return nil, ErrPlan
			}
		}
		counts[resource.Type]++
		changes = append(changes, Change{Address: resource.Address, Type: resource.Type})
	}
	for kind := range allowed {
		if counts[kind] != 1 {
			return nil, ErrPlan
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Address < changes[j].Address })
	return changes, nil
}
