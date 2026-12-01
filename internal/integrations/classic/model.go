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
}

// WithoutSubnets returns the Classic discovery scope without changing the input.
// Legacy subnet fields remain decodable so saved discovery files can be reused.
func (i Inventory) WithoutSubnets() Inventory {
	result := Inventory{CollectedAt: i.CollectedAt, Resources: []Resource{}, Categories: []Category{}}
	for _, resource := range i.Resources {
		if resource.Kind == "subnet" {
			continue
		}
		resource.SubnetIDs = nil
		result.Resources = append(result.Resources, resource)
	}
	for _, category := range i.Categories {
		if category.Kind != "subnet" {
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
func IsInventoryKind(kind string) bool {
	for _, supported := range InventoryKinds() {
		if kind == supported {
			return true
		}
	}
	return false
}
