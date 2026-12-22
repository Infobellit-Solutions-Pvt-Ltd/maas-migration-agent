package stageagent

import "encoding/json"

// Target Design schema / artifact kind constants.
const (
	SchemaTargetDesignInput     = "target-design-input.v1"
	SchemaTargetDesignOutput    = "target-design-output.v1"
	SchemaTargetDesignDiagram   = "target-design-diagram"
	SchemaTargetDesignDrawio    = "target-design-drawio"
	SchemaSecurityGroupPolicy   = "security-group-policy.v1"

	KindTargetDesignInput   = "target-design-input"
	KindTargetDesignOutput  = "target-design-output"
	KindTargetDesignDiagram = "target-design-diagram"
	KindTargetDesignDrawio  = "target-design-drawio"
	KindSecurityGroupPolicy = "security-group-policy"
)

// TargetDesignPlacement is operator-supplied region/zone mapping.
type TargetDesignPlacement struct {
	ClassicDatacenter string `json:"classic_datacenter"`
	Region            string `json:"region"`
	Zone              string `json:"zone"`
}

// TargetDesignIPOverride pins a subnet IP for a source VM.
type TargetDesignIPOverride struct {
	SourceResourceID string `json:"source_resource_id"`
	TargetIP         string `json:"target_ip"`
}

// TargetDesignRequirements is the editable requirements block.
type TargetDesignRequirements struct {
	Name                 string                   `json:"name"`
	Access               string                   `json:"access"`
	Controls             string                   `json:"controls,omitempty"`
	Placement            TargetDesignPlacement    `json:"placement"`
	AddressPrefix        string                   `json:"address_prefix"`
	SubnetCIDR           string                   `json:"subnet_cidr"`
	Subnets              []TargetDesignSubnetRequirement `json:"subnets,omitempty"`
	SecurityGroups       []TargetDesignSecurityGroupRequirement `json:"security_groups,omitempty"`
	ClassicCIDRs         []string                 `json:"classic_cidrs"`
	OnPremCIDRs          []string                 `json:"on_prem_cidrs"`
	RangesReviewed       bool                     `json:"ranges_reviewed"`
	PublicWorkloads      []string                 `json:"public_workloads"`
	IPOverrides          []TargetDesignIPOverride `json:"ip_overrides,omitempty"`
	AcceptedUntranslated []string                 `json:"accepted_untranslated,omitempty"`
}

// TargetDesignSubnetRequirement is one requested VPC subnet.
type TargetDesignSubnetRequirement struct {
	ID            string   `json:"id,omitempty"`
	Name          string   `json:"name"`
	CIDR          string   `json:"cidr"`
	Zone          string   `json:"zone,omitempty"`
	SourceVLANIDs []string `json:"source_vlan_ids,omitempty"`
	Workloads     []string `json:"workloads,omitempty"`
}

// TargetDesignSecurityGroupRequirement groups workloads into one security group.
type TargetDesignSecurityGroupRequirement struct {
	Name      string   `json:"name"`
	Workloads []string `json:"workloads"`
}

// TargetDesignSubnetDTO is one planned subnet with its Network ACL.
type TargetDesignSubnetDTO struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	CIDR             string          `json:"cidr"`
	Zone             string          `json:"zone,omitempty"`
	NetworkACL       string          `json:"network_acl"`
	DefaultACLAction string          `json:"default_acl_action,omitempty"`
	ACLRules         json.RawMessage `json:"acl_rules,omitempty"`
	ACLRuleCount     int             `json:"acl_rule_count"`
	Workloads        []string        `json:"workloads"`
	SourceVLANIDs    []string        `json:"source_vlan_ids,omitempty"`
}

// TargetDesignSecurityGroupDTO is a planned security group.
type TargetDesignSecurityGroupDTO struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Workloads []string `json:"workloads"`
}

// TargetDesignInput is target-design-input.v1.
type TargetDesignInput struct {
	SchemaVersion      string                   `json:"schema_version"`
	SourceDesignRef    ArtifactRef              `json:"source_design_ref"`
	ProfileMappingRef  ArtifactRef              `json:"profile_mapping_ref"`
	DiscoveryRef       ArtifactRef              `json:"discovery_ref"`
	AccountID          int64                    `json:"account_id"`
	Requirements       TargetDesignRequirements `json:"requirements"`
	ProfileIntents     []ProfileIntentChoice    `json:"profile_intents,omitempty"`
}

// TargetDesignIPMappingDTO is one VLAN→subnet IP assignment.
type TargetDesignIPMappingDTO struct {
	SourceResourceID string `json:"source_resource_id"`
	SourceIP         string `json:"source_ip"`
	VLANID           string `json:"vlan_id,omitempty"`
	TargetWorkloadID string `json:"target_workload_id"`
	TargetIP         string `json:"target_ip"`
	Method           string `json:"method"`
	SubnetID         string `json:"subnet_id,omitempty"`
}

// TargetDesignOptionComparisonDTO summarizes one design option.
type TargetDesignOptionComparisonDTO struct {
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

// TargetDesignWorkloadDTO is a planned VSI.
type TargetDesignWorkloadDTO struct {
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

// TargetDesignOptionDTO is one access×controls design.
type TargetDesignOptionDTO struct {
	ID                   string                    `json:"id"`
	Access               string                    `json:"access,omitempty"`
	Controls             string                    `json:"controls,omitempty"`
	Name                 string                    `json:"name"`
	Placement            TargetDesignPlacement     `json:"placement"`
	AddressPrefix        string                    `json:"address_prefix"`
	SubnetCIDR           string                    `json:"subnet_cidr"`
	PublicGateway        bool                      `json:"public_gateway"`
	NetworkACL           string                    `json:"network_acl"`
	SecurityPolicyStatus string                    `json:"security_policy_status"`
	DefaultACLAction     string                    `json:"default_acl_action,omitempty"`
	DefaultSGAction      string                    `json:"default_sg_action,omitempty"`
	Workloads            []TargetDesignWorkloadDTO `json:"workloads"`
	DiagramSHA256        string                    `json:"diagram_sha256,omitempty"`
	DiagramRef           *ArtifactRef              `json:"diagram_ref,omitempty"`
	DrawioRef            *ArtifactRef              `json:"drawio_ref,omitempty"`
	ACLRuleCount         int                       `json:"acl_rule_count,omitempty"`
	Subnets              []TargetDesignSubnetDTO   `json:"subnets,omitempty"`
	SecurityGroups       []TargetDesignSecurityGroupDTO `json:"security_groups,omitempty"`
}

// TargetDesignRuleDTO is a design rule result.
type TargetDesignRuleDTO struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// TargetDesignOutput is target-design-output.v1.
type TargetDesignOutput struct {
	SchemaVersion          string                            `json:"schema_version"`
	Status                 string                            `json:"status"`
	PolicyVersion          string                            `json:"policy_version"`
	RulesHash              string                            `json:"rules_sha256"`
	InputHash              string                            `json:"input_sha256"`
	SourceDesignHash       string                            `json:"source_design_sha256"`
	ProfileMappingHash     string                            `json:"profile_mapping_sha256"`
	DiscoveryHash          string                            `json:"discovery_sha256,omitempty"`
	Requirements           TargetDesignRequirements          `json:"requirements"`
	Rules                  []TargetDesignRuleDTO             `json:"rules"`
	Options                []TargetDesignOptionDTO           `json:"options,omitempty"`
	OptionComparison       []TargetDesignOptionComparisonDTO `json:"option_comparison,omitempty"`
	IPMappings             []TargetDesignIPMappingDTO        `json:"ip_mappings,omitempty"`
	RecommendedOption      string                            `json:"recommended_option,omitempty"`
	Warnings               []string                          `json:"warnings,omitempty"`
	SecurityGroupPolicyRef *ArtifactRef                      `json:"security_group_policy_ref,omitempty"`
	SGPolicyHash           string                            `json:"security_group_policy_sha256,omitempty"`
	RequiresReview         bool                              `json:"requires_review"`
}

// NewTargetDesignInput builds a system-owned input pinned to upstream artifacts.
func NewTargetDesignInput(discovery, source, mapping ArtifactRef, accountID int64, intents []ProfileIntentChoice) TargetDesignInput {
	return TargetDesignInput{
		SchemaVersion:     SchemaTargetDesignInput,
		DiscoveryRef:      discovery,
		SourceDesignRef:   source,
		ProfileMappingRef: mapping,
		AccountID:         accountID,
		Requirements:      TargetDesignRequirements{ClassicCIDRs: []string{}, OnPremCIDRs: []string{}, PublicWorkloads: []string{}},
		ProfileIntents:    append([]ProfileIntentChoice(nil), intents...),
	}
}
