package classic

import "time"

// Disk is a reported storage attachment; absent capacity is not zero capacity.
type Disk struct {
	ID               string   `json:"id"`
	CapacityGB       *float64 `json:"capacity_gb,omitempty"`
	Type             string   `json:"type,omitempty"`
	ModelID          string   `json:"model_id,omitempty"`
	Model            string   `json:"model,omitempty"`
	Manufacturer     string   `json:"manufacturer,omitempty"`
	Version          string   `json:"version,omitempty"`
	ReportedCapacity *float64 `json:"reported_capacity,omitempty"`
}

// Processor identifies one observed physical processor component, not a core.
type Processor struct {
	ID           string `json:"id"`
	Model        string `json:"model,omitempty"`
	ModelID      string `json:"model_id,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Version      string `json:"version,omitempty"`
}

// PlacementEvidence is a datacenter reported by a specific verified provider path.
// Billing locations are included only after ID verification against the catalogue.
type PlacementEvidence struct {
	ResourceID string `json:"resource_id,omitempty"`
	Source     string `json:"source"`
	DataCenter string `json:"datacenter"`
}

// VLANEvidence records an interface VLAN reached through an explicit subnet IP
// relationship. A different primary subnet identifies context, not membership.
type VLANEvidence struct {
	VLANID          string `json:"vlan_id"`
	Source          string `json:"source"`
	InterfaceID     string `json:"interface_id"`
	AddressID       string `json:"address_id"`
	PrimarySubnetID string `json:"primary_subnet_id,omitempty"`
	VLANAccountID   int64  `json:"vlan_account_id,omitempty"`
}

// Resource holds allowlisted provider facts, without free-form notes or credentials.
type Resource struct {
	Endpoint        string              `json:"endpoint,omitempty"`
	Status          string              `json:"status,omitempty"`
	ProviderManaged bool                `json:"provider_managed,omitempty"`
	OwnerAccountID  int64               `json:"owner_account_id,omitempty"`
	Attachments     []ResourceReference `json:"attachments,omitempty"`
	BackendMembers  []BackendMember     `json:"backend_members,omitempty"`
	ManagedService  *ManagedService     `json:"managed_service,omitempty"`

	VLANNumber        *int                `json:"vlan_number,omitempty"`
	VLANEvidence      []VLANEvidence      `json:"vlan_evidence,omitempty"`
	StorageVolumeIDs  []string            `json:"storage_volume_ids,omitempty"`
	PlacementEvidence []PlacementEvidence `json:"placement_evidence,omitempty"`
	StorageType       string              `json:"storage_type,omitempty"`
	SubnetType        string              `json:"subnet_type,omitempty"`
	RoutingType       string              `json:"routing_type,omitempty"`
	BoundRouter       *bool               `json:"bound_router,omitempty"`
	EndpointIP        string              `json:"endpoint_ip,omitempty"`
	ID                string              `json:"id"`
	Kind              string              `json:"kind"`
	Name              string              `json:"name,omitempty"`
	Origin            string              `json:"origin,omitempty"` // empty = discovered; USER = overlay
	AccountID         int64               `json:"account_id"`
	OS                string              `json:"os,omitempty"`
	OSVersion         string              `json:"os_version,omitempty"`
	PublicIP          string              `json:"public_ip,omitempty"`
	PrivateIP         string              `json:"private_ip,omitempty"`
	PlacementSource   string              `json:"placement_source,omitempty"`
	DataCenter        string              `json:"datacenter,omitempty"`
	ProcessorCount    *int                `json:"processor_count,omitempty"`
	Processors        []Processor         `json:"processors,omitempty"`
	CPU               *int                `json:"cpu,omitempty"`
	MemoryMB          *int                `json:"memory_mb,omitempty"`
	Disks             []Disk              `json:"disks,omitempty"`
	VLANIDs           []string            `json:"vlan_ids,omitempty"`
	SubnetIDs         []string            `json:"subnet_ids,omitempty"`
	Network           string              `json:"network,omitempty"`
	CIDR              string              `json:"cidr,omitempty"`
	CapacityGB        *float64            `json:"capacity_gb,omitempty"`
	Hardware          *HardwareDetails    `json:"hardware,omitempty"`
	FirewallRules     []FirewallRule      `json:"firewall_rules,omitempty"`
}

// FirewallRule is an observed rule of a VLAN or gateway firewall. Free-form
// notes are never collected; rules are evidence, not converted VPC policy.
type FirewallRule struct {
	ID                      string `json:"id"`
	OrderValue              *int   `json:"order_value,omitempty"`
	Action                  string `json:"action,omitempty"`
	Protocol                string `json:"protocol,omitempty"`
	Version                 *int   `json:"version,omitempty"`
	Status                  string `json:"status,omitempty"`
	SourceIPAddress         string `json:"source_ip_address,omitempty"`
	SourceIPSubnetMask      string `json:"source_ip_subnet_mask,omitempty"`
	SourceIPCIDR            *int   `json:"source_ip_cidr,omitempty"`
	DestinationIPAddress    string `json:"destination_ip_address,omitempty"`
	DestinationIPSubnetMask string `json:"destination_ip_subnet_mask,omitempty"`
	DestinationIPCIDR       *int   `json:"destination_ip_cidr,omitempty"`
	DestinationPortStart    *int   `json:"destination_port_start,omitempty"`
	DestinationPortEnd      *int   `json:"destination_port_end,omitempty"`
}

// Category records independent inventory completeness.
type Category struct {
	Kind             string `json:"kind"`
	Complete         bool   `json:"complete"`
	Count            int    `json:"count"`
	ErrorCode        string `json:"error_code,omitempty"`
	ErrorDescription string `json:"error_description,omitempty"`
}

// Inventory is an observed, immutable source snapshot once collection finishes.
type Inventory struct {
	CollectedAt time.Time  `json:"collected_at"`
	Resources   []Resource `json:"resources"`
	Categories  []Category `json:"categories"`
	// SubnetScope is set only by collections that requested subnets; older files omit it.
	SubnetScope bool `json:"subnet_scope,omitempty"`
}

// WithoutSubnets returns the stage scope without changing the input. Snapshots
// that declare subnet scope keep their subnet facts; older snapshots drop them.
// Legacy subnet references are always cleared so saved discovery files remain readable.
func (i Inventory) WithoutSubnets() Inventory {
	result := Inventory{CollectedAt: i.CollectedAt, SubnetScope: i.SubnetScope, Resources: []Resource{}, Categories: []Category{}}
	for _, resource := range i.Resources {
		if resource.Kind == "subnet" && !i.SubnetScope {
			continue
		}
		resource.SubnetIDs = nil
		result.Resources = append(result.Resources, resource)
	}
	for _, category := range i.Categories {
		if category.Kind != "subnet" || i.SubnetScope {
			result.Categories = append(result.Categories, category)
		}
	}
	return result
}

// ResourceReference is an explicit provider relationship, never an inferred route.
type ResourceReference struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Relation string `json:"relation"`
}

// BackendMember records a reported load-balancer endpoint, not a matched workload.
type BackendMember struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Status  string `json:"status,omitempty"`
}

// ManagedService holds Resource Controller metadata, excluding parameters and keys.
// Region is an IBM Cloud deployment location, not a Classic datacenter.
type ManagedService struct {
	CloudAccountID  string `json:"cloud_account_id"`
	CRN             string `json:"crn"`
	Region          string `json:"region"`
	ServiceID       string `json:"service_id"`
	PlanID          string `json:"plan_id,omitempty"`
	ResourceGroupID string `json:"resource_group_id,omitempty"`
	State           string `json:"state,omitempty"`
	Type            string `json:"type,omitempty"`
	DeploymentCRN   string `json:"deployment_crn,omitempty"`
}

// InventoryKinds returns the categories required for a current discovery snapshot.
func InventoryKinds() []string {
	return []string{"vm", "hardware", "vlan", "storage", "router", "gateway", "firewall", "adc", "load_balancer", "managed_service"}
}

// IsInventoryKind reports whether the current collectors support this category.
// Subnet is accepted as a known kind, but it is required only in subnet-scoped snapshots.
func IsInventoryKind(kind string) bool {
	if kind == "subnet" {
		return true
	}
	for _, supported := range InventoryKinds() {
		if kind == supported {
			return true
		}
	}
	return false
}
