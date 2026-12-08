package evidence

import (
	"context"
	"sort"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// Mode selects review handling; automatic acceptance is only a test-stage policy.
type Mode string

// Supported modes never grant migration or mutation authorization.
const (
	Autonomous    Mode = "autonomous"
	Assisted      Mode = "assisted"
	PolicyVersion      = "inventory-design-test-v6"
	RulesEngine        = "deterministic-go-v6"
	Blocker            = "blocker"
	Warning            = "warning"
	Accepted           = "automatically_accepted"
	Pending            = "pending"
	Blocked            = "blocked"
)

// Valid reports whether an explicit mode is supported.
func (m Mode) Valid() bool { return m == Autonomous || m == Assisted }

// Review binds a test policy decision to facts and optionally a validated artifact.
// It is not a human approval or permission to change infrastructure.
type Review struct {
	Mode          Mode   `json:"mode"`
	Status        string `json:"status"`
	PolicyVersion string `json:"policy_version"`
	InputHash     string `json:"input_hash"`
	ArtifactHash  string `json:"artifact_hash,omitempty"`
}

// Finding identifies a deterministic evidence gap. Legacy discovery identity
// fields remain readable; new rules populate them together with ResourceKey.
type Finding struct {
	Code         string `json:"code"`
	ResourceKey  string `json:"resource_key,omitempty"`
	ResourceKind string `json:"resource_kind,omitempty"`
	ResourceID   string `json:"resource_id,omitempty"`
	Message      string `json:"message"`
	Severity     string `json:"severity,omitempty"`
}

// Evaluate checks stage evidence only. Call Normalize before evaluating facts.
func Evaluate(ctx context.Context, accountID int64, inventory classic.Inventory, mode Mode) ([]Finding, Review, error) {
	if err := ctx.Err(); err != nil {
		return nil, Review{}, err
	}
	hash, err := Hash(accountID, inventory)
	if err != nil {
		return nil, Review{}, err
	}
	findings := []Finding{}
	add := func(code, message, severity string, r classic.Resource) {
		key := ""
		if r.Kind != "" {
			key = r.Kind + ":" + r.ID
		}
		findings = append(findings, Finding{Code: code, Message: message, Severity: severity, ResourceKey: key, ResourceKind: r.Kind, ResourceID: r.ID})
	}
	categories := map[string]classic.Category{}
	counts := map[string]int{}
	known := map[string]classic.Resource{}
	for _, r := range inventory.Resources {
		if err := ctx.Err(); err != nil {
			return nil, Review{}, err
		}
		counts[r.Kind]++
		known[r.Kind+":"+r.ID] = r
	}
	for _, c := range inventory.Categories {
		categories[c.Kind] = c
	}
	requiredKinds := append([]string{}, classic.InventoryKinds()...)
	if inventory.SubnetScope {
		requiredKinds = append(requiredKinds, "subnet")
	}
	for _, kind := range requiredKinds {
		c, exists := categories[kind]
		if !exists || !c.Complete {
			add("inventory_incomplete", kind+" collection is incomplete", Blocker, classic.Resource{})
		}
		if exists && (c.Count != counts[kind] || (c.Complete && c.ErrorCode != "")) {
			add("category_inconsistent", kind+" count or completeness metadata is inconsistent", Blocker, classic.Resource{})
		}
	}
	if len(inventory.Resources) == 0 {
		add("no_resources", "No inventory resources were returned", Blocker, classic.Resource{})
	}
	for _, r := range inventory.Resources {
		if err := ctx.Err(); err != nil {
			return nil, Review{}, err
		}
		if r.Kind != "managed_service" && (r.AccountID == 0 || r.AccountID != accountID) {
			add("account_unverified", "Resource account identity is not verified", Blocker, r)
		}
		if networkPlacementConflict(r, known) {
			add("placement_conflict", "Observed network relationships identify conflicting datacenters", Blocker, r)
		}
		if storagePlacementConflict(r) {
			add("placement_conflict", "Verified storage placement sources disagree", Blocker, r)
		} else if r.Kind != "managed_service" && strings.TrimSpace(r.DataCenter) == "" {
			add("datacenter_unknown", "Datacenter is unknown", Blocker, r)
		}
		for _, ref := range []struct {
			kind string
			ids  []string
		}{{"vlan", r.VLANIDs}, {"storage", r.StorageVolumeIDs}} {
			for _, id := range ref.ids {
				target, exists := known[ref.kind+":"+id]
				if !exists {
					add("missing_reference", "Referenced "+ref.kind+" was not collected", Blocker, r)
					continue
				}
				if r.Kind == ref.kind && r.ID == id {
					add("identity_conflict", "Resource references itself", Blocker, r)
				}
				if r.DataCenter != "" && target.DataCenter != "" && r.DataCenter != target.DataCenter {
					add("location_conflict", "Membership evidence identifies conflicting datacenters", Blocker, r)
				}
			}
		}
		for _, ref := range r.Attachments {
			target, exists := known[ref.Kind+":"+ref.ID]
			if !exists {
				add("missing_reference", "Attached resource was not collected", Blocker, r)
				continue
			}
			if r.DataCenter != "" && target.DataCenter != "" && r.DataCenter != target.DataCenter {
				add("location_conflict", "Attached resources identify conflicting datacenters", Blocker, r)
			}
		}
		switch r.Kind {
		case "vm", "hardware":
			if r.OS == "" || r.OSVersion == "" {
				add("missing_os", "OS and version are required", Blocker, r)
			}
			if len(r.VLANIDs) == 0 {
				add("missing_vlan", "Observed VLAN membership is required", Blocker, r)
			}
			add("access_unverified", "Workload access has not been tested", Warning, r)
		case "vlan":
			add("routing_unverified", "Membership does not verify routing or traffic", Warning, r)
		case "subnet":
			if len(r.VLANIDs) == 0 {
				add("missing_vlan", "Observed VLAN membership is required", Blocker, r)
			}
			add("routing_unverified", "Subnet membership does not verify routing or traffic", Warning, r)
		case "managed_service":
			if r.ManagedService == nil {
				return nil, Review{}, ErrInvalid
			}
			if r.ManagedService.Region == "" {
				add("service_region_unknown", "Managed-service deployment region is unknown", Blocker, r)
			}
			add("cloud_account_scope", "IBM Cloud account identity is separate from the Classic numeric account; inventory is limited to IAM-visible instances", Warning, r)
			add("service_attachments_unverified", "Service-specific application and network attachments have not been inspected", Warning, r)
		case "load_balancer":
			add("backend_workloads_unverified", "Reported backend addresses have not been matched to workload identities", Warning, r)
		case "storage":
			for _, id := range r.StorageVolumeIDs {
				child, exists := known["storage:"+id]
				if !exists || !concreteLUN(r, child) {
					add("storage_container_unresolved", "Container placement requires all referenced LUNs with concrete placement", Blocker, r)
					break
				}
			}
			add("storage_unassociated", "Storage attachment has not been verified", Warning, r)
		}
	}
	add("dependencies_unverified", "Application dependencies require later-stage verification", Warning, classic.Resource{})
	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		return a.Code+"\x00"+a.ResourceKey+"\x00"+a.Message < b.Code+"\x00"+b.ResourceKey+"\x00"+b.Message
	})
	return findings, Decide(mode, hash, findings), nil
}

// Decide ignores saved review metadata and derives a decision from current rules.
func Decide(mode Mode, hash string, findings []Finding) Review {
	if mode == "" {
		mode = Assisted
	}
	review := Review{Mode: mode, Status: Pending, PolicyVersion: PolicyVersion, InputHash: hash}
	if mode == Autonomous {
		review.Status = Accepted
		for _, f := range findings {
			if f.Severity == Blocker {
				review.Status = Blocked
				break
			}
		}
	}
	return review
}

// Label is a concise diagram banner describing test review status.
func Label(review Review) string {
	switch review.Status {
	case Accepted:
		return "Test checks passed"
	case Blocked:
		return "Evidence incomplete"
	default:
		return "Awaiting review"
	}
}
