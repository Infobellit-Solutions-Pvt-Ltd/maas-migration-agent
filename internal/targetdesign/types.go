// Package targetdesign generates deterministic, review-required VPC drafts offline.
package targetdesign

import (
	"errors"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// Safe errors omit input values and dependency diagnostics.
var (
	ErrInvalidInput = errors.New("invalid target design input")
	ErrLimit        = errors.New("target design limit exceeded")
	ErrReferences   = errors.New("target design references unavailable")
	ErrGeneration   = errors.New("target design generation failed")
)

const (
	AccessOutboundOnly    = "outbound_only"
	AccessInboundOutbound = "inbound_outbound"
	ControlsSGOnly        = "SG_ONLY"
	ControlsSGAndACL      = "SG_AND_ACL"

	OriginFirewallRule             = "FIREWALL_RULE"
	OriginCommunicationRequirement = "COMMUNICATION_REQUIREMENT"
	OriginOperator                 = "OPERATOR"

	MethodSequential = "SEQUENTIAL"
	MethodOverride   = "OVERRIDE"
)

// AgentConfig bounds execution. AppDir contains reviewed rules/ and skills/.
// IconDir optionally overrides the bundled, reviewed IBM SVG assets.
type AgentConfig struct {
	Timeout                                     time.Duration
	MaxResources, MaxInputBytes, MaxOutputBytes int
	// MaxRules is retained for source compatibility.
	// Deprecated: this bound no longer affects generation.
	MaxRules        int
	AppDir, IconDir string
}

// Input binds an explicit design request to saved stage outputs.
type Input struct {
	SourceDesign              sourcedesign.Result                   `json:"source_design"`
	ProfileMapping            profilemapping.Result                 `json:"profile_mapping"`
	Requirements              Requirements                          `json:"requirements"`
	DiscoveryInventory        *classic.Inventory                    `json:"discovery_inventory,omitempty"`
	CommunicationRequirements []stageagent.CommunicationRequirement `json:"communication_requirements,omitempty"`
	ProfileIntents            []stageagent.ProfileIntentChoice      `json:"profile_intents,omitempty"`
	// TrustProfileMapping skips remapping when the Orchestrator already pinned a Profile Mapping artifact.
	TrustProfileMapping bool `json:"trust_profile_mapping,omitempty"`
}

// IPOverride pins a target private IP for a source VM.
type IPOverride struct {
	SourceResourceID string `json:"source_resource_id"`
	TargetIP         string `json:"target_ip"`
}

// Requirements contains operator assertions, not discovered placement or approval.
type Requirements struct {
	AccountID            int64                      `json:"account_id"`
	Selected             []string                   `json:"selected"`
	Name                 string                     `json:"name"`
	Access               string                     `json:"access"`
	Controls             string                     `json:"controls,omitempty"`
	Placement            Placement                  `json:"placement"`
	AddressPrefix        string                     `json:"address_prefix"`
	SubnetCIDR           string                     `json:"subnet_cidr"`
	Subnets              []SubnetRequirement        `json:"subnets,omitempty"`
	SecurityGroups       []SecurityGroupRequirement `json:"security_groups,omitempty"`
	ClassicCIDRs         []string                   `json:"classic_cidrs"`
	OnPremCIDRs          []string                   `json:"on_prem_cidrs"`
	RangesReviewed       bool                       `json:"ranges_reviewed"`
	PublicWorkloads      []string                   `json:"public_workloads"`
	IPOverrides          []IPOverride               `json:"ip_overrides,omitempty"`
	AcceptedUntranslated []string                   `json:"accepted_untranslated,omitempty"`
	// Legacy security inputs are accepted for saved-file compatibility.
	Ingress       []Flow         `json:"ingress,omitempty"`
	Egress        []Flow         `json:"egress,omitempty"`
	InternalFlows []InternalFlow `json:"internal_flows,omitempty"`
}

// SubnetRequirement is one requested VPC subnet.
type SubnetRequirement struct {
	ID            string   `json:"id,omitempty"`
	Name          string   `json:"name"`
	CIDR          string   `json:"cidr"`
	Zone          string   `json:"zone,omitempty"`
	SourceVLANIDs []string `json:"source_vlan_ids,omitempty"`
	Workloads     []string `json:"workloads,omitempty"`
}

// SecurityGroupRequirement groups workloads into one security group.
type SecurityGroupRequirement struct {
	Name      string   `json:"name"`
	Workloads []string `json:"workloads"`
}

// SubnetDesign is one planned subnet and its Network ACL.
type SubnetDesign struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	CIDR             string    `json:"cidr"`
	Zone             string    `json:"zone,omitempty"`
	NetworkACL       string    `json:"network_acl"`
	DefaultACLAction string    `json:"default_acl_action,omitempty"`
	ACL              []ACLRule `json:"acl_rules,omitempty"`
	Workloads        []string  `json:"workloads"`
	SourceVLANIDs    []string  `json:"source_vlan_ids,omitempty"`
}

// SecurityGroupDesign is a planned security group and attached workloads.
type SecurityGroupDesign struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Workloads []string     `json:"workloads"`
	Rules     []PolicyRule `json:"rules,omitempty"`
}

// Placement is a supplied mapping; no account-relative physical-zone claim is made.
type Placement struct {
	ClassicDatacenter string `json:"classic_datacenter"`
	Region            string `json:"region"`
	Zone              string `json:"zone"`
}

// Ports is an inclusive, positive TCP/UDP port range.
type Ports struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// Flow preserves legacy JSON input.
type Flow struct {
	Workloads   []string `json:"workloads"`
	Protocol    string   `json:"protocol"`
	Ports       Ports    `json:"ports"`
	ClientPorts Ports    `json:"client_ports"`
	CIDRs       []string `json:"cidrs"`
}

// InternalFlow preserves legacy input.
type InternalFlow struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Protocol    string `json:"protocol"`
	Ports       Ports  `json:"ports"`
	ClientPorts Ports  `json:"client_ports"`
}

// RuleResult uses PASS, WARN, NEEDS_INPUT, BLOCK, NOT_RUN, or DEFERRED.
type RuleResult struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Workload is a planned VSI and primary NIC.
type Workload struct {
	SourceKey     string `json:"source_key"`
	ID            string `json:"id"`
	NIC           string `json:"nic"`
	SecurityGroup string `json:"security_group"`
	Profile       string `json:"profile"`
	VCPUs         int    `json:"vcpus"`
	RAMGB         int    `json:"ram_gb"`
	TargetIP      string `json:"target_ip,omitempty"`
	FloatingIP    bool   `json:"floating_ip_planned"`
	SubnetID      string `json:"subnet_id,omitempty"`
}

// ACLRule is a subnet ACL allow or deny entry.
type ACLRule struct {
	ID               string   `json:"id"`
	Action           string   `json:"action,omitempty"`
	Direction        string   `json:"direction"`
	Protocol         string   `json:"protocol"`
	Source           string   `json:"source"`
	Destination      string   `json:"destination"`
	SourcePorts      Ports    `json:"source_ports"`
	DestinationPorts Ports    `json:"destination_ports"`
	Origin           string   `json:"origin,omitempty"`
	SourceRuleRefs   []string `json:"source_rule_refs,omitempty"`
}

// PolicyRule is one security-group allow rule.
type PolicyRule struct {
	Direction      string   `json:"direction"`
	Protocol       string   `json:"protocol"`
	PortMin        int      `json:"port_min,omitempty"`
	PortMax        int      `json:"port_max,omitempty"`
	Source         string   `json:"source"`
	Destination    string   `json:"destination"`
	Reason         string   `json:"reason,omitempty"`
	Origin         string   `json:"origin"`
	SourceRuleRefs []string `json:"source_rule_refs,omitempty"`
	Broad          bool     `json:"broad,omitempty"`
}

// SGRule retains the earlier option-local schema for diagram compatibility.
type SGRule struct {
	Group       string `json:"group"`
	Direction   string `json:"direction"`
	Protocol    string `json:"protocol"`
	Ports       Ports  `json:"ports"`
	RemoteCIDR  string `json:"remote_cidr,omitempty"`
	RemoteGroup string `json:"remote_group,omitempty"`
}

// UntranslatedRule records a Classic firewall rule that could not become an SG rule.
type UntranslatedRule struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
}

// SecurityGroupPolicy is security-group-policy.v1.
type SecurityGroupPolicy struct {
	SchemaVersion     string             `json:"schema_version"`
	DesignArtifactRef string             `json:"design_artifact_ref,omitempty"`
	DefaultAction     string             `json:"default_action"`
	Rules             []PolicyRule       `json:"rules"`
	Untranslated      []UntranslatedRule `json:"untranslated,omitempty"`
}

// IPMapping maps a Classic VLAN IP to a planned subnet IP.
type IPMapping struct {
	SourceResourceID string `json:"source_resource_id"`
	SourceIP         string `json:"source_ip"`
	VLANID           string `json:"vlan_id,omitempty"`
	TargetWorkloadID string `json:"target_workload_id"`
	TargetIP         string `json:"target_ip"`
	Method           string `json:"method"`
	SubnetID         string `json:"subnet_id,omitempty"`
}

// OptionComparison summarizes one access × controls design for approval.
type OptionComparison struct {
	OptionID              string   `json:"option_id"`
	Access                string   `json:"access"`
	Controls              string   `json:"controls"`
	PublicGateway         bool     `json:"public_gateway"`
	FloatingIPCount       int      `json:"floating_ip_count"`
	SGRuleCount           int      `json:"sg_rule_count"`
	ACLRuleCount          int      `json:"acl_rule_count"`
	UntranslatedRuleCount int      `json:"untranslated_rule_count"`
	Warnings              []string `json:"warnings,omitempty"`
	Recommended           bool     `json:"recommended"`
}

// DesignSpec describes one VPC, one zone, one subnet, and planned interfaces.
type DesignSpec struct {
	ID                   string                  `json:"id"`
	Access               string                  `json:"access,omitempty"`
	Controls             string                  `json:"controls,omitempty"`
	Name                 string                  `json:"name"`
	Placement            Placement               `json:"placement"`
	AddressPrefix        string                  `json:"address_prefix"`
	SubnetCIDR           string                  `json:"subnet_cidr"`
	PublicGateway        bool                    `json:"public_gateway"`
	NetworkACL           string                  `json:"network_acl"`
	SecurityPolicyStatus string                  `json:"security_policy_status"`
	DefaultACLAction     string                  `json:"default_acl_action,omitempty"`
	DefaultSGAction      string                  `json:"default_sg_action,omitempty"`
	Workloads            []Workload              `json:"workloads"`
	ACL                  []ACLRule               `json:"acl_allow_rules,omitempty"`
	SecurityGroups       []SGRule                `json:"security_group_allow_rules,omitempty"`
	Rules                []RuleResult            `json:"rules"`
	Diagram              string                  `json:"-"`
	DiagramHash          string                  `json:"diagram_sha256"`
	DiagramRef           *stageagent.ArtifactRef `json:"diagram_ref,omitempty"`
	Drawio               string                  `json:"-"`
	DrawioHash           string                  `json:"drawio_sha256,omitempty"`
	Subnets              []SubnetDesign          `json:"subnets,omitempty"`
	SecurityGroupSet     []SecurityGroupDesign   `json:"security_groups,omitempty"`
}

// Result records provenance and diagnostics. RequiresReview is always true.
type Result struct {
	Status              string               `json:"status"`
	PolicyVersion       string               `json:"policy_version"`
	RulesHash           string               `json:"rules_sha256"`
	SkillHash           string               `json:"skill_sha256"`
	IconsHash           string               `json:"icons_sha256"`
	InputHash           string               `json:"input_sha256"`
	SourceDesignHash    string               `json:"source_design_sha256"`
	ProfileMappingHash  string               `json:"profile_mapping_sha256"`
	DiscoveryHash       string               `json:"discovery_sha256,omitempty"`
	Requirements        Requirements         `json:"requirements"`
	Rules               []RuleResult         `json:"rules"`
	Options             []DesignSpec         `json:"options,omitempty"`
	OptionComparison    []OptionComparison   `json:"option_comparison,omitempty"`
	IPMappings          []IPMapping          `json:"ip_mappings,omitempty"`
	SecurityGroupPolicy *SecurityGroupPolicy `json:"security_group_policy,omitempty"`
	SGPolicyHash        string               `json:"security_group_policy_sha256,omitempty"`
	RecommendedOption   string               `json:"recommended_option,omitempty"`
	Warnings            []string             `json:"warnings,omitempty"`
	Blockers            []string             `json:"blockers,omitempty"`
	RequiresReview      bool                 `json:"requires_review"`
	Report              string               `json:"-"`
}
