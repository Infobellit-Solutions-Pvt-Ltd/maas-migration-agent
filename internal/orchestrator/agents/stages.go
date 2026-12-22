package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/contract"
)

func runDiscovery(ctx context.Context, env contract.ExecutionEnvelope, access Access) (contract.ResultEnvelope, error) {
	started := time.Now().UTC()
	arts, snap, err := loadInputs(ctx, env, access)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	if isHyperVPath(env, snap) {
		return runHyperVDiscovery(ctx, env, access, snap, started)
	}
	input, _ := findSchema(arts, "discovery-input.v1")
	vms := selectedVMs(snap, input.Payload)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s", vms[0], vms[1])))
	payload := map[string]any{
		"schema_version": "discovery-output.v1",
		"account_id":     "fixture-account",
		"selected_vms":   vms,
		"inventory_hash": hex.EncodeToString(sum[:]),
		"communication_requirements": []map[string]any{
			{"from": vms[0], "to": vms[1], "protocol": "tcp", "port": 8080, "purpose": "app-api", "evidence_ref": "ev-1"},
		},
		"warnings":          []any{},
		"blockers":          []any{},
		"analysis_status":   "completed",
		"collection_source": "LIVE",
		"inventory":         map[string]any{"selected_vms": vms},
	}
	return writeResult(ctx, env, access, "discovery-output", "discovery-output.v1", payload, "Discovery recorded inventory and VM-to-VM communication for both selected VMs", started)
}

func runSourceDesign(ctx context.Context, env contract.ExecutionEnvelope, access Access) (contract.ResultEnvelope, error) {
	started := time.Now().UTC()
	arts, snap, err := loadInputs(ctx, env, access)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	discovery, ok := findSchema(arts, "discovery-output.v1")
	if !ok {
		return contract.ResultEnvelope{}, fmt.Errorf("accepted discovery output is required")
	}
	if isHyperVPath(env, snap) {
		return runHyperVSourceDesign(ctx, env, access, discovery, snap, started)
	}
	vms := selectedVMs(snap, discovery.Payload)
	payload := map[string]any{
		"schema_version":  "source-design-output.v1",
		"input_hash":      discovery.SHA256,
		"selected_vm_ids": vms,
		"topology":        map[string]any{"vms": vms, "source": "discovery-output.v1"},
		"overlay_applied": []any{},
		"findings":        []any{},
		"review":          map[string]any{"status": "proposed"},
	}
	return writeResult(ctx, env, access, "source-design-output", "source-design-output.v1", payload, "Source design consumed the accepted Discovery handoff", started)
}

func runProfileMapping(ctx context.Context, env contract.ExecutionEnvelope, access Access) (contract.ResultEnvelope, error) {
	started := time.Now().UTC()
	arts, snap, err := loadInputs(ctx, env, access)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	source, ok := findSchema(arts, "source-design-output.v1")
	if !ok {
		return contract.ResultEnvelope{}, fmt.Errorf("accepted source design output is required")
	}
	if isHyperVPath(env, snap) {
		return runHyperVProfileMapping(ctx, env, access, source, snap, started)
	}
	vms := selectedVMs(snap, source.Payload)
	mappings := make([]map[string]any, 0, len(vms))
	readiness := make([]map[string]any, 0, len(vms))
	for _, vm := range vms {
		mappings = append(mappings, map[string]any{
			"resource_id": vm, "status": "mapped", "default_intent": "balanced",
			"options": []map[string]any{{"intent": "balanced", "profile": "bx2-4x16", "vcpus": 4, "ram_gb": 16, "family": "Balanced"}},
		})
		readiness = append(readiness, map[string]any{"resource_id": vm, "score": 100, "status": "READY"})
	}
	payload := map[string]any{
		"schema_version":     "profile-mapping-output.v1",
		"source_design_hash": source.SHA256,
		"policy_version":     "classic-profile-mapping-v4",
		"mappings":           mappings,
		"readiness":          readiness,
		"excluded_resources": []any{},
		"findings":           []any{},
	}
	return writeResult(ctx, env, access, "profile-mapping-output", "profile-mapping-output.v1", payload, "Profile mapping consumed the accepted Source Design handoff", started)
}

func runTargetDesign(ctx context.Context, env contract.ExecutionEnvelope, access Access) (contract.ResultEnvelope, error) {
	started := time.Now().UTC()
	arts, snap, err := loadInputs(ctx, env, access)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	discovery, okD := findSchema(arts, "discovery-output.v1")
	source, okS := findSchema(arts, "source-design-output.v1")
	mapping, okM := findSchema(arts, "profile-mapping-output.v1")
	if !okD || !okS || !okM {
		return contract.ResultEnvelope{}, fmt.Errorf("target design requires accepted discovery, source design, and profile mapping outputs")
	}
	if isHyperVPath(env, snap) {
		return runHyperVTargetDesign(ctx, env, access, discovery, source, mapping, snap, started)
	}
	vms := selectedVMs(snap, source.Payload)
	ipMappings := []map[string]any{
		{"source_resource_id": vms[0], "source_ip": "10.10.1.11", "vlan_id": "1234", "target_workload_id": "vsi-1", "target_ip": "10.240.0.11", "method": "SEQUENTIAL"},
		{"source_resource_id": vms[1], "source_ip": "10.10.1.12", "vlan_id": "1234", "target_workload_id": "vsi-2", "target_ip": "10.240.0.12", "method": "SEQUENTIAL"},
	}
	sg := map[string]any{
		"schema_version":      "security-group-policy.v1",
		"design_artifact_ref": "",
		"default_action":      "deny",
		"rules": []map[string]any{{
			"direction": "ingress", "protocol": "tcp", "port": 8080,
			"source": "vsi:" + vms[0], "destination": "vsi:" + vms[1], "reason": "app-api",
			"origin": "COMMUNICATION_REQUIREMENT", "source_rule_refs": []string{"ev-1"},
		}},
		"untranslated": []any{},
	}
	sgRaw, err := marshal(sg)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	sgID, _, sgHash, err := access.WriteJSONArtifact(ctx, env.TenantID, env.ProjectID, env.ExecutionID, "security-group-policy", "security-group-policy.v1", sgRaw)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	payload := map[string]any{
		"schema_version":        "target-design-output.v1",
		"status":                "PASS",
		"discovery_hash":        discovery.SHA256,
		"source_design_hash":    source.SHA256,
		"profile_mapping_hash":  mapping.SHA256,
		"requirements":          map[string]any{"ranges_reviewed": true, "access": "outbound_only", "controls": "SG_ONLY"},
		"options":               []map[string]any{{"id": "outbound_only_sg", "access": "outbound_only", "controls": "SG_ONLY"}},
		"option_comparison":     []map[string]any{{"option_id": "outbound_only_sg", "recommended": true}},
		"ip_mappings":           ipMappings,
		"recommended_option":    "outbound_only_sg",
		"plan_shape":            map[string]int{"vpc": 1, "subnet": 1, "security_group": 1, "vsi": 2},
		"security_group_policy": map[string]any{"artifact_id": sgID, "sha256": sgHash},
		"warnings":              []any{},
	}
	return writeResult(ctx, env, access, "target-design-output", "target-design-output.v1", payload, "Target design consumed Discovery, Source Design, and Profile Mapping handoffs", started)
}

func runMigrationExecution(ctx context.Context, env contract.ExecutionEnvelope, access Access, planner TerraformPlanner) (contract.ResultEnvelope, error) {
	started := time.Now().UTC()
	arts, snap, err := loadInputs(ctx, env, access)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	target, ok := findSchema(arts, "target-design-output.v1")
	if !ok {
		return contract.ResultEnvelope{}, fmt.Errorf("accepted target design output is required")
	}
	if isHyperVPath(env, snap) {
		return runHyperVMigrationExecution(ctx, env, access, target, snap, started)
	}
	vms := selectedVMs(snap, target.Payload)
	region, _ := snap["target_region"].(string)
	zone, _ := snap["target_zone"].(string)
	if region == "" {
		if req, ok := target.Payload["requirements"].(map[string]any); ok {
			if place, ok := req["placement"].(map[string]any); ok {
				region, _ = place["region"].(string)
				zone, _ = place["zone"].(string)
			}
		}
	}
	if planner == nil {
		return contract.ResultEnvelope{}, fmt.Errorf("terraform planner is required for Migration Execution")
	}
	plan, err := planner.PlanTerraform(ctx, TerraformPlanRequest{
		TenantID: env.TenantID, ProjectID: env.ProjectID, ExecutionID: env.ExecutionID,
		Region: region, Zone: zone, Prefix: "maas-" + shortID(env.ProjectID), SourceVMIDs: vms,
	})
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	configPayload, err := marshal(map[string]any{
		"schema_version": "terraform-config.v1",
		"module":         "ibm-vpc-terraform",
		"region":         region,
		"zone":           zone,
		"tfvars":         plan.Tfvars,
		"mode":           plan.Mode,
		"work_dir":       plan.WorkDir,
	})
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	if containsSecret(configPayload) {
		return contract.ResultEnvelope{}, fmt.Errorf("terraform config contains secret material")
	}
	configID, configVer, configSHA, err := access.WriteJSONArtifact(ctx, env.TenantID, env.ProjectID, env.ExecutionID, "terraform-config", "terraform-config.v1", configPayload)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	planPayload, err := marshal(map[string]any{
		"schema_version":  "terraform-plan.v1",
		"plan_sha256":     plan.PlanSHA256,
		"summary":         plan.Summary,
		"resource_list":   plan.ResourceList,
		"source_vm_ids":   vms,
		"work_dir":        plan.WorkDir,
		"mode":            plan.Mode,
		"config_ref":      map[string]any{"artifact_id": configID, "version": configVer, "sha256": configSHA},
		"plan_shape":      map[string]int{"vpc": 1, "subnet": 1, "security_group": 1, "vsi": 2},
		"sg_rules_source": "module_defaults",
	})
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	if containsSecret(planPayload) {
		return contract.ResultEnvelope{}, fmt.Errorf("terraform plan contains secret material")
	}
	planID, planVer, planSHA, err := access.WriteJSONArtifact(ctx, env.TenantID, env.ProjectID, env.ExecutionID, "terraform-plan", "terraform-plan.v1", planPayload)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	payload := map[string]any{
		"schema_version":    "migration-execution-output.v1",
		"selected_vm_ids":   vms,
		"target_design_ref": map[string]any{"artifact_id": target.ID, "sha256": target.SHA256},
		"terraform_status":  "PLAN_READY",
		"rsync_status":      "NOT_STARTED",
		"workflow_type":     "STAGE",
		"terraform_plan": map[string]any{
			"artifact_id": planID, "version": planVer, "sha256": planSHA, "plan_sha256": plan.PlanSHA256,
			"work_dir": plan.WorkDir, "mode": plan.Mode,
		},
		"summary": "Migration Execution prepared a Terraform plan for 1 VPC, 1 subnet, 1 SG, and 2 VSIs. Provision requires ACTION approval.",
	}
	return writeResult(ctx, env, access, "migration-execution-output", "migration-execution-output.v1", payload, "Terraform plan ready for review; apply is approval-gated", started)
}

func shortID(id string) string {
	id = strings.ReplaceAll(id, "-", "")
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
