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

const migrationPathHyperV = "VMWARE_TO_HYPERV"

func isHyperVPath(env contract.ExecutionEnvelope, snap map[string]any) bool {
	if strings.EqualFold(env.MigrationPath, migrationPathHyperV) {
		return true
	}
	if p, ok := snap["migration_path"].(string); ok && strings.EqualFold(p, migrationPathHyperV) {
		return true
	}
	return false
}

func runHyperVDiscovery(ctx context.Context, env contract.ExecutionEnvelope, access Access, snap map[string]any, started time.Time) (contract.ResultEnvelope, error) {
	coll, _ := snap["collection_mode"].(string)
	if coll == "" {
		coll = "FIXTURE"
	}
	vms := selectedVMs(snap, nil)
	discovered := vms
	if len(discovered) == 0 {
		discovered = []string{"vm-esxi-01", "vm-esxi-02"}
	}
	vmDetails := make([]map[string]any, 0, len(discovered))
	for _, id := range discovered {
		vmDetails = append(vmDetails, map[string]any{
			"id":          id,
			"name":        id,
			"hypervisor":  "vmware",
			"guest_os":    "Ubuntu Linux (64-bit)",
			"firmware":    "efi",
			"cpu":         2,
			"memory_mb":   4096,
			"disks":       []string{"Hard disk 1", "Hard disk 2"},
			"nics":        []string{"VM Network"},
			"power_state": "poweredOn",
		})
	}
	sum := sha256.Sum256([]byte(strings.Join(discovered, "|")))
	payload := map[string]any{
		"schema_version":    "discovery-output.v1",
		"migration_path":    migrationPathHyperV,
		"source_platform":   "vmware",
		"collection_source": coll,
		"discovered_vms":    discovered,
		"selected_vms":      vms,
		"inventory_hash":    hex.EncodeToString(sum[:]),
		"inventory":         map[string]any{"vms": vmDetails, "selected_vms": vms},
		"warnings":          []any{},
		"blockers":          []any{},
		"analysis_status":   "completed",
	}
	return writeResult(ctx, env, access, "discovery-output", "discovery-output.v1", payload, "VMware Discovery collected inventory for Hyper-V pilot selection", started)
}

func runHyperVSourceDesign(ctx context.Context, env contract.ExecutionEnvelope, access Access, discovery artifact, snap map[string]any, started time.Time) (contract.ResultEnvelope, error) {
	vms := selectedVMs(snap, discovery.Payload)
	if len(vms) == 0 {
		return contract.ResultEnvelope{}, fmt.Errorf("at least one selected VM is required for Hyper-V source design")
	}
	payload := map[string]any{
		"schema_version":  "source-design-output.v1",
		"migration_path":  migrationPathHyperV,
		"input_hash":      discovery.SHA256,
		"selected_vm_ids": vms,
		"topology":        map[string]any{"platform": "vmware", "vms": vms, "source": "discovery-output.v1"},
		"overlay_applied": []any{},
		"findings":        []any{},
		"review":          map[string]any{"status": "proposed"},
	}
	return writeResult(ctx, env, access, "source-design-output", "source-design-output.v1", payload, "VMware Source Design built topology for selected pilot VM(s)", started)
}

func runHyperVProfileMapping(ctx context.Context, env contract.ExecutionEnvelope, access Access, source artifact, snap map[string]any, started time.Time) (contract.ResultEnvelope, error) {
	vms := selectedVMs(snap, source.Payload)
	if len(vms) == 0 {
		return contract.ResultEnvelope{}, fmt.Errorf("at least one selected VM is required for Hyper-V profile mapping")
	}
	mappings := make([]map[string]any, 0, len(vms))
	readiness := make([]map[string]any, 0, len(vms))
	for _, vm := range vms {
		mappings = append(mappings, map[string]any{
			"resource_id": vm,
			"status":      "mapped",
			"target_type": "hyperv",
			"cpu":         2,
			"memory_mb":   4096,
			"generation":  2,
			"firmware":    "efi",
			"disks":       []string{"Hard disk 1", "Hard disk 2"},
		})
		readiness = append(readiness, map[string]any{
			"resource_id": vm,
			"score":       100,
			"status":      "READY",
		})
	}
	payload := map[string]any{
		"schema_version":     "profile-mapping-output.v1",
		"migration_path":     migrationPathHyperV,
		"source_design_hash": source.SHA256,
		"policy_version":     "hyperv-shape-mapping-v1",
		"mappings":           mappings,
		"readiness":          readiness,
		"excluded_resources": []any{},
		"findings":           []any{},
	}
	return writeResult(ctx, env, access, "profile-mapping-output", "profile-mapping-output.v1", payload, "Hyper-V Profile Mapping produced target VM shape and readiness", started)
}

func runHyperVTargetDesign(ctx context.Context, env contract.ExecutionEnvelope, access Access, discovery, source, mapping artifact, snap map[string]any, started time.Time) (contract.ResultEnvelope, error) {
	vms := selectedVMs(snap, source.Payload)
	if len(vms) == 0 {
		return contract.ResultEnvelope{}, fmt.Errorf("at least one selected VM is required for Hyper-V target design")
	}
	hostRef, _ := snap["hyperv_inventory_ref"].(string)
	if hostRef == "" {
		hostRef = "lab-hyperv-01"
	}
	reqRefs := make([]map[string]any, 0, len(vms))
	for _, vm := range vms {
		reqObj := map[string]any{
			"schema_version":  "starwind-migrate-request.v1",
			"source_vm_id":    vm,
			"disks":           []string{"Hard disk 1", "Hard disk 2"},
			"hyperv_host_ref": hostRef,
			"switch_name":     "vSwitch-Lab",
			"storage_path":    `C:\Hyper-V\vms`,
			"vm_name":         vm + "-hv",
			"generation":      2,
			"cpu":             2,
			"memory_mb":       4096,
			"shutdown_source": true,
			"secret_handles": map[string]string{
				"vcenter": "secret://vcenter/lab",
				"hyperv":  "secret://hyperv/" + hostRef,
				"guest":   "secret://guest/" + vm,
			},
		}
		raw, err := marshal(reqObj)
		if err != nil {
			return contract.ResultEnvelope{}, err
		}
		if containsSecret(raw) {
			return contract.ResultEnvelope{}, fmt.Errorf("starwind-migrate-request contains secret material")
		}
		id, ver, digest, err := access.WriteJSONArtifact(ctx, env.TenantID, env.ProjectID, env.ExecutionID, "starwind-migrate-request", "starwind-migrate-request.v1", raw)
		if err != nil {
			return contract.ResultEnvelope{}, err
		}
		reqRefs = append(reqRefs, map[string]any{
			"source_vm_id": vm,
			"artifact_id":  id,
			"version":      ver,
			"sha256":       digest,
		})
	}
	payload := map[string]any{
		"schema_version":            "target-design-output.v1",
		"migration_path":            migrationPathHyperV,
		"status":                    "PASS",
		"discovery_hash":            discovery.SHA256,
		"source_design_hash":        source.SHA256,
		"profile_mapping_hash":      mapping.SHA256,
		"selected_vm_ids":           vms,
		"hyperv_host_ref":           hostRef,
		"switch_name":               "vSwitch-Lab",
		"storage_path":              `C:\Hyper-V\vms`,
		"starwind_migrate_requests": reqRefs,
		"warnings":                  []any{},
	}
	return writeResult(ctx, env, access, "target-design-output", "target-design-output.v1", payload, "Hyper-V Target Design pinned host, switch, storage, and starwind-migrate-request", started)
}

func runHyperVMigrationExecution(ctx context.Context, env contract.ExecutionEnvelope, access Access, target artifact, snap map[string]any, started time.Time) (contract.ResultEnvelope, error) {
	vms := selectedVMs(snap, target.Payload)
	if len(vms) == 0 {
		return contract.ResultEnvelope{}, fmt.Errorf("at least one selected VM is required for Hyper-V migration execution")
	}
	payload := map[string]any{
		"schema_version":            "migration-execution-output.v1",
		"migration_path":            migrationPathHyperV,
		"selected_vm_ids":           vms,
		"target_design_ref":         map[string]any{"artifact_id": target.ID, "sha256": target.SHA256},
		"starwind_status":           "STARWIND_PLAN_READY",
		"starwind_migrate_requests": target.Payload["starwind_migrate_requests"],
		"workflow_type":             "STAGE",
		"summary":                   "Hyper-V Migration Execution pinned starwind-migrate-request. Run starwind_precheck, then ACTION-approve starwind_migrate.",
	}
	return writeResult(ctx, env, access, "migration-execution-output", "migration-execution-output.v1", payload, "Hyper-V StarWind migrate request ready for precheck and ACTION approval", started)
}
