// Package targetdesign generates deterministic, review-required VPC drafts offline.
package targetdesign

import (
	"errors"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

// Safe errors omit input values and dependency diagnostics.
var (
	ErrInvalidInput = errors.New("invalid target design input")
	ErrLimit        = errors.New("target design limit exceeded")
	ErrReferences   = errors.New("target design references unavailable")
	ErrGeneration   = errors.New("target design generation failed")
)

// AgentConfig bounds execution. AppDir contains reviewed rules/ and skills/.
// IconDir optionally overrides the bundled, reviewed IBM SVG assets.
type AgentConfig struct {
	Timeout                                     time.Duration
	MaxResources, MaxInputBytes, MaxOutputBytes int
	// MaxRules is retained for source compatibility. Architecture generation emits no rules.
	// Deprecated: this bound no longer affects generation.
	MaxRules        int
	AppDir, IconDir string
}

// Input binds an explicit design request to saved stage outputs.
type Input struct {
	SourceDesign   sourcedesign.Result   `json:"source_design"`
	ProfileMapping profilemapping.Result `json:"profile_mapping"`
	Requirements   Requirements          `json:"requirements"`
}

// Requirements contains operator assertions, not discovered placement or approval.
type Requirements struct {
	AccountID       int64     `json:"account_id"`
	Selected        []string  `json:"selected"`
	Name            string    `json:"name"`
	Access          string    `json:"access"`
	Placement       Placement `json:"placement"`
	AddressPrefix   string    `json:"address_prefix"`
	SubnetCIDR      string    `json:"subnet_cidr"`
	ClassicCIDRs    []string  `json:"classic_cidrs"`
	OnPremCIDRs     []string  `json:"on_prem_cidrs"`
	RangesReviewed  bool      `json:"ranges_reviewed"`
	PublicWorkloads []string  `json:"public_workloads"`
	// Legacy security inputs are accepted for saved-file compatibility, not applied.
	// When PublicWorkloads is nil, only legacy ingress workload identities are reused.
	Ingress       []Flow         `json:"ingress,omitempty"`
	Egress        []Flow         `json:"egress,omitempty"`
	InternalFlows []InternalFlow `json:"internal_flows,omitempty"`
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

// Flow preserves legacy JSON input. Only ingress workload identities are used
// when PublicWorkloads is absent; transport and CIDR policies are not generated.
type Flow struct {
	Workloads   []string `json:"workloads"`
	Protocol    string   `json:"protocol"`
	Ports       Ports    `json:"ports"`
	ClientPorts Ports    `json:"client_ports"`
	CIDRs       []string `json:"cidrs"`
}

// InternalFlow preserves legacy input; architecture drafts do not apply its policy.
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

// Workload is a planned VSI and primary NIC, not an existing target cloud object.
type Workload struct {
	SourceKey     string `json:"source_key"`
	ID            string `json:"id"`
	NIC           string `json:"nic"`
	SecurityGroup string `json:"security_group"`
	Profile       string `json:"profile"`
	VCPUs         int    `json:"vcpus"`
	RAMGB         int    `json:"ram_gb"`
	FloatingIP    bool   `json:"floating_ip_planned"`
}

// ACLRule retains the earlier result schema. Architecture drafts emit no ACL rules.
type ACLRule struct {
	ID               string `json:"id"`
	Direction        string `json:"direction"`
	Protocol         string `json:"protocol"`
	Source           string `json:"source"`
	Destination      string `json:"destination"`
	SourcePorts      Ports  `json:"source_ports"`
	DestinationPorts Ports  `json:"destination_ports"`
}

// SGRule retains the earlier result schema. Architecture drafts emit no SG rules.
type SGRule struct {
	Group       string `json:"group"`
	Direction   string `json:"direction"`
	Protocol    string `json:"protocol"`
	Ports       Ports  `json:"ports"`
	RemoteCIDR  string `json:"remote_cidr,omitempty"`
	RemoteGroup string `json:"remote_group,omitempty"`
}

// DesignSpec describes one VPC, one zone, one subnet, and planned interfaces.
type DesignSpec struct {
	ID                   string    `json:"id"`
	Name                 string    `json:"name"`
	Placement            Placement `json:"placement"`
	AddressPrefix        string    `json:"address_prefix"`
	SubnetCIDR           string    `json:"subnet_cidr"`
	PublicGateway        bool      `json:"public_gateway"`
	NetworkACL           string    `json:"network_acl"`
	SecurityPolicyStatus string    `json:"security_policy_status"`
	// Legacy policy fields remain empty in architecture-only outputs.
	DefaultACLAction string       `json:"default_acl_action,omitempty"`
	DefaultSGAction  string       `json:"default_sg_action,omitempty"`
	Workloads        []Workload   `json:"workloads"`
	ACL              []ACLRule    `json:"acl_allow_rules,omitempty"`
	SecurityGroups   []SGRule     `json:"security_group_allow_rules,omitempty"`
	Rules            []RuleResult `json:"rules"`
	Diagram          string       `json:"-"`
	DiagramHash      string       `json:"diagram_sha256"`
}

// Result records provenance and diagnostics. RequiresReview is always true.
// Blocked results carry no successful options or recommendation.
type Result struct {
	Status             string       `json:"status"`
	PolicyVersion      string       `json:"policy_version"`
	RulesHash          string       `json:"rules_sha256"`
	SkillHash          string       `json:"skill_sha256"`
	IconsHash          string       `json:"icons_sha256"`
	InputHash          string       `json:"input_sha256"`
	SourceDesignHash   string       `json:"source_design_sha256"`
	ProfileMappingHash string       `json:"profile_mapping_sha256"`
	Requirements       Requirements `json:"requirements"`
	Rules              []RuleResult `json:"rules"`
	Options            []DesignSpec `json:"options,omitempty"`
	RecommendedOption  string       `json:"recommended_option,omitempty"`
	Warnings           []string     `json:"warnings,omitempty"`
	RequiresReview     bool         `json:"requires_review"`
	Report             string       `json:"-"`
}
