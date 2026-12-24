// Package revision records immutable plan revisions and computes selective approval impact.
package revision

import (
	"sort"
	"strings"
	"time"
)

const (
	StageDiscovery          = "DISCOVERY"
	StageSourceDesign       = "SOURCE_DESIGN"
	StageProfileMapping     = "PROFILE_MAPPING"
	StageTargetDesign       = "TARGET_DESIGN"
	StageMigrationExecution = "MIGRATION_EXECUTION"

	KindPlanRevision = "plan-revision"
	KindFailureRoute = "failure-route"

	ApprovalInvalidated = "INVALIDATED"
	ApprovalGranted     = "GRANTED"
	ApprovalReRequested = "REAPPROVAL_REQUIRED"
)

// Change describes what changed in a plan.
type Change struct {
	Stage          string   `json:"stage"`
	Reason         string   `json:"reason"`
	ChangeType     string   `json:"change_type,omitempty"`
	EntityIDs      []string `json:"changed_entity_ids,omitempty"`
	DependencyKeys []string `json:"dependency_keys,omitempty"`
	ArtifactID     string   `json:"artifact_id,omitempty"`
	ArtifactSHA256 string   `json:"artifact_sha256,omitempty"`
	VisualOnly     bool     `json:"visual_only,omitempty"`
}

// ApprovalImpact records the effect of a revision on one stage approval.
type ApprovalImpact struct {
	Stage          string   `json:"stage"`
	Status         string   `json:"status"`
	DependencyKeys []string `json:"dependency_keys,omitempty"`
	RevisionID     string   `json:"invalidating_revision_id,omitempty"`
}

// Revision is an immutable plan-revision record.
type Revision struct {
	SchemaVersion      string           `json:"schema_version"`
	ProjectID          string           `json:"project_id"`
	RevisionID         string           `json:"revision_id"`
	Number             int              `json:"number"`
	ParentRevisionID   string           `json:"parent_revision_id,omitempty"`
	ChangedStage       string           `json:"changed_stage"`
	ChangeType         string           `json:"change_type,omitempty"`
	Reason             string           `json:"reason"`
	ChangedEntityIDs   []string         `json:"changed_entity_ids"`
	DependencyKeys     []string         `json:"dependency_keys"`
	ArtifactID         string           `json:"artifact_id,omitempty"`
	ArtifactSHA256     string           `json:"artifact_sha256,omitempty"`
	ImpactedStages     []string         `json:"impacted_stages"`
	PreservedStages    []string         `json:"preserved_stages"`
	ApprovalStatus     string           `json:"approval_status"`
	ApprovalImpacts    []ApprovalImpact `json:"approval_impacts"`
	SupersededRevision string           `json:"superseded_revision_id,omitempty"`
	Actor              string           `json:"actor"`
	CreatedAt          time.Time        `json:"created_at"`
}

var stageOrder = []string{StageDiscovery, StageSourceDesign, StageProfileMapping, StageTargetDesign, StageMigrationExecution}

// Impact returns stages whose approvals and outputs are affected by a change.
func Impact(c Change) (impacted []string, preserved []string) {
	set := map[string]bool{}
	add := func(stages ...string) {
		for _, s := range stages {
			set[s] = true
		}
	}
	if c.VisualOnly || c.ChangeType == "diagram_visual" {
		add(c.Stage)
	} else {
		switch c.Stage {
		case StageDiscovery:
			add(StageDiscovery, StageSourceDesign, StageProfileMapping, StageTargetDesign, StageMigrationExecution)
		case StageSourceDesign:
			add(StageSourceDesign)
			if sourceChangeAffectsDownstream(c) {
				add(StageProfileMapping, StageTargetDesign)
			}
		case StageProfileMapping:
			add(StageProfileMapping, StageTargetDesign)
		case StageTargetDesign:
			add(StageTargetDesign, StageMigrationExecution)
		default:
			if c.Stage != "" {
				add(c.Stage)
			}
		}
	}
	for _, s := range stageOrder {
		if set[s] {
			impacted = append(impacted, s)
		} else {
			preserved = append(preserved, s)
		}
	}
	if impacted == nil {
		impacted = []string{}
	}
	return impacted, preserved
}

func sourceChangeAffectsDownstream(c Change) bool {
	if len(c.DependencyKeys) == 0 {
		switch c.ChangeType {
		case "label", "notes":
			return false
		}
		// Unspecified source design changes affect downstream planning.
		return c.ChangeType != "label"
	}
	for _, key := range c.DependencyKeys {
		k := strings.ToLower(key)
		if strings.HasPrefix(k, "network:") || strings.HasPrefix(k, "compute:") || strings.HasPrefix(k, "storage:") {
			return true
		}
	}
	return false
}

// DependencyKeysFromOverlay derives dependency keys from applied overlay fields.
func DependencyKeysFromOverlay(fields []OverlayField) []string {
	keys := []string{}
	seen := map[string]bool{}
	for _, f := range fields {
		field := strings.ToLower(f.Field)
		prefix := ""
		switch {
		case f.Kind == "component":
			prefix = "network"
			if strings.HasPrefix(f.ResourceKey, "datastore:") {
				prefix = "storage"
			}
		case field == "cpu" || field == "memory_mib" || field == "memory" || field == "memory_mb" || field == "guest_os" || field == "os" || field == "os_name" || field == "os_version" || field == "firmware" || field == "boot_mode":
			prefix = "compute"
		case field == "boot_disk_id" || field == "boot_disk":
			prefix = "storage"
		case field == "network" || field == "port_group" || field == "nic_network" || field == "vlan_id" || field == "vlan" || field == "vlan_ids" || field == "subnet_ids" || field == "relations" || field == "private_ip" || field == "public_ip":
			prefix = "network"
		case field == "disk_capacity" || field == "capacity_gb" || field == "storage_volume_ids":
			prefix = "storage"
		case field == "name" || field == "display_label" || field == "label" || field == "notes":
			prefix = "label"
		default:
			prefix = "network"
		}
		entity := f.ResourceKey
		key := prefix + ":" + entity
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// OverlayField is the subset of an applied overlay change used for impact.
type OverlayField struct {
	ResourceKey string
	Field       string
	Kind        string
}

// Compare summarizes differences between two revisions.
type Comparison struct {
	From              string   `json:"from"`
	To                string   `json:"to"`
	ChangedStages     []string `json:"changed_stages"`
	ChangedEntities   []string `json:"changed_entities"`
	ImpactedStages    []string `json:"impacted_stages"`
	InvalidatedStages []string `json:"invalidated_approval_stages"`
}

func Compare(a, b Revision) Comparison {
	c := Comparison{From: a.RevisionID, To: b.RevisionID, ChangedStages: []string{}, ChangedEntities: []string{}, ImpactedStages: []string{}, InvalidatedStages: []string{}}
	stages := map[string]bool{}
	entities := map[string]bool{}
	impacted := map[string]bool{}
	invalid := map[string]bool{}
	for _, r := range []Revision{a, b} {
		if r.ChangedStage != "" {
			stages[r.ChangedStage] = true
		}
		for _, e := range r.ChangedEntityIDs {
			entities[e] = true
		}
		for _, s := range r.ImpactedStages {
			impacted[s] = true
		}
		for _, ai := range r.ApprovalImpacts {
			if ai.Status == ApprovalInvalidated || ai.Status == ApprovalReRequested {
				invalid[ai.Stage] = true
			}
		}
	}
	c.ChangedStages = sorted(stages)
	c.ChangedEntities = sorted(entities)
	c.ImpactedStages = sorted(impacted)
	c.InvalidatedStages = sorted(invalid)
	return c
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
