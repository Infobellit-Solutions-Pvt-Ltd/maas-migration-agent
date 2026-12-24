package stageagent

import "encoding/json"

// Target Design schema / artifact kind constants.
const (
	SchemaTargetDesignInput   = "target-design-input.v1"
	SchemaTargetDesignOutput  = "target-design-output.v1"
	SchemaTargetDesignDiagram = "target-design-diagram"
	SchemaTargetDesignDrawio  = "target-design-drawio"
	SchemaSecurityGroupPolicy = "security-group-policy.v1"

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
	Name                 string                                 `json:"name"`
	Access               string                                 `json:"access"`
	Controls             string                                 `json:"controls,omitempty"`
	Placement            TargetDesignPlacement                  `json:"placement"`
	AddressPrefix        string                                 `json:"address_prefix"`
	SubnetCIDR           string                                 `json:"subnet_cidr"`
	Subnets              []TargetDesignSubnetRequirement        `json:"subnets,omitempty"`
	SecurityGroups       []TargetDesignSecurityGroupRequirement `json:"security_groups,omitempty"`
	ClassicCIDRs         []string                               `json:"classic_cidrs"`
	OnPremCIDRs          []string                               `json:"on_prem_cidrs"`
	RangesReviewed       bool                                   `json:"ranges_reviewed"`
	PublicWorkloads      []string                               `json:"public_workloads"`
	IPOverrides          []TargetDesignIPOverride               `json:"ip_overrides,omitempty"`
	AcceptedUntranslated []string                               `json:"accepted_untranslated,omitempty"`
	// HyperV is the operator-supplied Failover Cluster requirements. Classic projects must omit it.
	HyperV *TargetDesignHyperVRequirements `json:"hyperv,omitempty"`
}

// TargetDesignHyperVRequirements is the editable Hyper-V cluster requirements block.
type TargetDesignHyperVRequirements struct {
	ClusterName        string                         `json:"cluster_name"`
	Nodes              []TargetDesignHyperVNode       `json:"nodes"`
	Storage            TargetDesignHyperVStorage      `json:"storage"`
	Networks           []TargetDesignHyperVNetwork    `json:"networks"`
	Switches           []TargetDesignHyperVSwitch     `json:"switches"`
	NICMappings        []TargetDesignHyperVNICMapping `json:"nic_mappings,omitempty"`
	SizingPolicyID     string                         `json:"sizing_policy_id,omitempty"`
	AcknowledgedGapIDs []string                       `json:"acknowledged_gap_ids,omitempty"`
}

// TargetDesignHyperVNode is one operator-supplied cluster node.
type TargetDesignHyperVNode struct {
	ID                string `json:"id"`
	LogicalProcessors int    `json:"logical_processors"`
	MemoryMiB         int    `json:"memory_mib"`
	ReservedCPU       int    `json:"reserved_cpu,omitempty"`
	ReservedMemoryMiB int    `json:"reserved_memory_mib,omitempty"`
}

// TargetDesignHyperVStorage is the operator-chosen storage architecture.
type TargetDesignHyperVStorage struct {
	Architecture string  `json:"architecture"` // CSV | S2D | OTHER | UNSPECIFIED
	CapacityGB   float64 `json:"capacity_gb,omitempty"`
	FreeGB       float64 `json:"free_gb,omitempty"`
}

// TargetDesignHyperVNetwork is one cluster network with an explicit role.
type TargetDesignHyperVNetwork struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"` // management | cluster | live_migration | vm_workload
	VLANID *int   `json:"vlan_id,omitempty"`
	CIDR   string `json:"cidr,omitempty"`
}

// TargetDesignHyperVSwitch is one virtual switch.
type TargetDesignHyperVSwitch struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	VLANID *int   `json:"vlan_id,omitempty"`
}

// TargetDesignHyperVNICMapping pins a VM NIC onto a virtual switch.
type TargetDesignHyperVNICMapping struct {
	ResourceID string `json:"resource_id"`
	NICID      string `json:"nic_id"`
	SwitchID   string `json:"switch_id"`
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
	SchemaVersion     string                   `json:"schema_version"`
	SourceDesignRef   ArtifactRef              `json:"source_design_ref"`
	ProfileMappingRef ArtifactRef              `json:"profile_mapping_ref"`
	DiscoveryRef      ArtifactRef              `json:"discovery_ref"`
	AccountID         int64                    `json:"account_id"`
	Requirements      TargetDesignRequirements `json:"requirements"`
	ProfileIntents    []ProfileIntentChoice    `json:"profile_intents,omitempty"`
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
	ID                   string                         `json:"id"`
	Access               string                         `json:"access,omitempty"`
	Controls             string                         `json:"controls,omitempty"`
	Name                 string                         `json:"name"`
	Placement            TargetDesignPlacement          `json:"placement"`
	AddressPrefix        string                         `json:"address_prefix"`
	SubnetCIDR           string                         `json:"subnet_cidr"`
	PublicGateway        bool                           `json:"public_gateway"`
	NetworkACL           string                         `json:"network_acl"`
	SecurityPolicyStatus string                         `json:"security_policy_status"`
	DefaultACLAction     string                         `json:"default_acl_action,omitempty"`
	DefaultSGAction      string                         `json:"default_sg_action,omitempty"`
	Workloads            []TargetDesignWorkloadDTO      `json:"workloads"`
	DiagramSHA256        string                         `json:"diagram_sha256,omitempty"`
	DiagramRef           *ArtifactRef                   `json:"diagram_ref,omitempty"`
	DrawioRef            *ArtifactRef                   `json:"drawio_ref,omitempty"`
	ACLRuleCount         int                            `json:"acl_rule_count,omitempty"`
	Subnets              []TargetDesignSubnetDTO        `json:"subnets,omitempty"`
	SecurityGroups       []TargetDesignSecurityGroupDTO `json:"security_groups,omitempty"`
	HyperV               *TargetDesignHyperVOptionDTO   `json:"hyperv,omitempty"`
}

// TargetDesignHyperVOptionDTO is one Hyper-V cluster alternative.
type TargetDesignHyperVOptionDTO struct {
	ClusterName         string                           `json:"cluster_name"`
	StorageArchitecture string                           `json:"storage_architecture"`
	Placement           []TargetDesignHyperVPlacementDTO `json:"placement"`
	Sizing              TargetDesignHyperVSizingDTO      `json:"sizing"`
	Failover            TargetDesignHyperVFailoverDTO    `json:"failover"`
	Networks            []TargetDesignHyperVNetwork      `json:"networks,omitempty"`
	Switches            []TargetDesignHyperVSwitch       `json:"switches,omitempty"`
	Constraints         []string                         `json:"constraints,omitempty"`
	Risks               []string                         `json:"risks,omitempty"`
	Gaps                []TargetDesignHyperVGapDTO       `json:"gaps,omitempty"`
	Rationale           string                           `json:"rationale,omitempty"`
}

// TargetDesignHyperVPlacementDTO places one VM on one node.
type TargetDesignHyperVPlacementDTO struct {
	ResourceID string   `json:"resource_id"`
	NodeID     string   `json:"node_id"`
	VCPUs      int      `json:"vcpus"`
	MemoryMiB  int      `json:"memory_mib"`
	DiskGB     float64  `json:"disk_gb"`
	Switches   []string `json:"switches,omitempty"`
}

// TargetDesignHyperVSizingDTO records deterministic capacity evidence.
type TargetDesignHyperVSizingDTO struct {
	PolicyID              string  `json:"policy_id"`
	PolicyVersion         string  `json:"policy_version"`
	PolicyHash            string  `json:"policy_hash"`
	RequiredVCPUs         int     `json:"required_vcpus"`
	RequiredMemoryMiB     int     `json:"required_memory_mib"`
	RequiredStorageGB     float64 `json:"required_storage_gb"`
	AvailableVCPUs        int     `json:"available_vcpus"`
	AvailableMemoryMiB    int     `json:"available_memory_mib"`
	AvailableStorageGB    float64 `json:"available_storage_gb"`
	CPUHeadroomPercent    int     `json:"cpu_headroom_percent"`
	MemoryHeadroomPercent int     `json:"memory_headroom_percent"`
	Fits                  bool    `json:"fits"`
}

// TargetDesignHyperVFailoverDTO records node-failure placement checks.
type TargetDesignHyperVFailoverDTO struct {
	Tolerance   int      `json:"tolerance"`
	Passed      bool     `json:"passed"`
	FailedNodes []string `json:"failed_nodes,omitempty"`
	UnplacedVMs []string `json:"unplaced_vms,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
}

// TargetDesignHyperVGapDTO is a flagged Hyper-V target-design gap.
type TargetDesignHyperVGapDTO struct {
	GapID      string `json:"gap_id"`
	ResourceID string `json:"resource_id,omitempty"`
	Severity   string `json:"severity"`
	Code       string `json:"code"`
	Message    string `json:"message"`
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
	Platform               string                            `json:"platform,omitempty"`
	TargetEnvironment      string                            `json:"target_environment,omitempty"`
	MigrationPath          string                            `json:"migration_path,omitempty"`
	SizingPolicyID         string                            `json:"sizing_policy_id,omitempty"`
	SizingPolicyVersion    string                            `json:"sizing_policy_version,omitempty"`
	SizingPolicyHash       string                            `json:"sizing_policy_sha256,omitempty"`
	HyperVGaps             []TargetDesignHyperVGapDTO        `json:"hyperv_gaps,omitempty"`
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
