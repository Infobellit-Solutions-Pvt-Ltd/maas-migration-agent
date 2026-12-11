// Package classic reads fixed, allowlisted SoftLayer REST inventory methods.
package classic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

// Config supplies a trusted endpoint and bounded inventory collection settings.
type Config struct {
	BaseURL            string
	Timeout            time.Duration
	PageSize, MaxPages int
	HTTPClient         *http.Client
	// IncludeSubnets adds the read-only subnet category and marks the snapshot as subnet-scoped.
	IncludeSubnets bool
}

// Client reuses one immutable HTTP client and never stores source credentials.
type Client struct {
	baseURL            string
	http               *http.Client
	pageSize, maxPages int
	includeSubnets     bool
}

// diskCapacity accepts IBM capacities encoded as numbers or numeric strings.
type diskCapacity float64

func (c *diskCapacity) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return integrations.ErrDependency
		}
		data = []byte(text)
	}

	var value *float64
	if err := json.Unmarshal(data, &value); err != nil || value == nil {
		return integrations.ErrDependency
	}
	if *value < 0 {
		return integrations.ErrDependency
	}

	*c = diskCapacity(*value)
	return nil
}

// NewClient validates the endpoint and bounds every collection.
func NewClient(c Config) (*Client, error) {
	if c.BaseURL == "" {
		c.BaseURL = "https://api.softlayer.com/rest/v3.1"
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(c.BaseURL, "#") || c.Timeout < 0 || c.PageSize < 0 || c.MaxPages < 0 {
		return nil, integrations.ErrInvalid
	}
	if c.Timeout == 0 {
		c.Timeout = 30 * time.Second
	}
	if c.PageSize == 0 {
		c.PageSize = 200
	}
	if c.MaxPages == 0 {
		c.MaxPages = 100
	}
	if c.PageSize > 1000 || c.MaxPages > 10000 {
		return nil, integrations.ErrInvalid
	}
	h := http.Client{}
	if c.HTTPClient != nil {
		h = *c.HTTPClient
	} else {
		base, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return nil, integrations.ErrInvalid
		}
		h.Transport = base.Clone()
	}
	h.Timeout = c.Timeout
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{baseURL: strings.TrimRight(c.BaseURL, "/"), http: &h, pageSize: c.PageSize, maxPages: c.MaxPages, includeSubnets: c.IncludeSubnets}, nil
}

// Close releases this backend client's idle provider connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) get(ctx context.Context, method string, account int64, apiKey string, query url.Values) ([]byte, http.Header, error) {
	path := "/SoftLayer_Account/"
	if account > 0 {
		path += strconv.FormatInt(account, 10) + "/"
	}
	return c.getPath(ctx, path+method+".json", apiKey, query)
}

// getPath is private: callers supply only fixed read-only provider paths.
func (c *Client) getPath(ctx context.Context, path, apiKey string, query url.Values) ([]byte, http.Header, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, nil, integrations.ErrDependency
	}
	r.SetBasicAuth("apikey", apiKey)
	r.Header.Set("Accept", "application/json")
	response, err := c.http.Do(r)
	if err != nil {
		return nil, nil, transportError(ctx, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusUnauthorized {
		return nil, nil, integrations.ErrCredentials
	}
	if response.StatusCode == http.StatusForbidden {
		return nil, nil, integrations.ErrPermission
	}
	if response.StatusCode != http.StatusOK {
		err := providerError(ctx, response.Body)
		if err == integrations.ErrDependency {
			err = integrations.Diagnostic("provider_http_error")
		}
		return nil, nil, integrations.Unavailable(response.StatusCode, err)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
	if err != nil {
		return nil, nil, transportError(ctx, err)
	}
	if len(data) > 8<<20 {
		return nil, nil, integrations.ErrLimit
	}
	return data, response.Header, nil
}

// providerError recognizes only known faults. Provider text is never returned or logged.
func providerError(ctx context.Context, body io.Reader) error {
	const maxFaultSize = 16 << 10
	data, err := io.ReadAll(io.LimitReader(body, maxFaultSize+1))
	if err != nil {
		return transportError(ctx, err)
	}
	if len(data) > maxFaultSize {
		return integrations.ErrDependency
	}
	var fault struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &fault) != nil {
		return integrations.ErrDependency
	}
	message := strings.TrimSuffix(strings.TrimSpace(fault.Error), ".")
	switch {
	case fault.Code == "SoftLayer_Exception_User_Customer_Unauthorized":
		if message == "Invalid API key" {
			return errors.Join(integrations.ErrCredentials, integrations.ErrAPIKeyInvalid)
		}
		return integrations.ErrCredentials
	case fault.Code == "SoftLayer_Exception" && message == "Failed to exchange token":
		return errors.Join(integrations.ErrCredentials, integrations.ErrIdentityLink)
	case fault.Code == "SoftLayer_Exception_Public" && message == "Access Denied":
		return integrations.ErrCredentials
	default:
		return integrations.Diagnostic("provider_http_error")
	}
}

func transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return errors.Join(context.DeadlineExceeded, integrations.Diagnostic("provider_timeout"))
	}
	return integrations.Diagnostic("provider_transport_error")
}

// ValidateAccount verifies an IBM Cloud IAM API key and returns the account ID.
func (c *Client) ValidateAccount(ctx context.Context, apiKey string) (int64, error) {
	if strings.TrimSpace(apiKey) == "" || len(apiKey) > 4096 {
		return 0, integrations.ErrInvalid
	}
	body, _, err := c.get(ctx, "getObject", 0, apiKey, url.Values{"objectMask": {"mask[id]"}})
	if err != nil {
		return 0, err
	}
	var account struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal(body, &account) != nil {
		return 0, integrations.Diagnostic("provider_response_decode_failed")
	}
	if account.ID <= 0 {
		return 0, integrations.Diagnostic("provider_identity_conflict")
	}
	return account.ID, nil
}

type querySpec struct{ kind, method, mask string }

type categoryCollection struct {
	resources   []Resource
	firewalls   []Resource
	firewallErr error
}

// CollectInventory reads all pages of every required resource category. It never
// converts a permission failure or a configured page limit into complete inventory.
func (c *Client) CollectInventory(ctx context.Context, accountID int64, apiKey string) (Inventory, error) {
	if accountID <= 0 || strings.TrimSpace(apiKey) == "" || len(apiKey) > 4096 {
		return Inventory{}, integrations.ErrInvalid
	}
	specs := []querySpec{
		{"vm", "getVirtualGuests", "mask[id,accountId,hostname,maxCpu,maxMemory,primaryIpAddress,primaryBackendIpAddress,datacenter[name],operatingSystem[softwareLicense[softwareDescription[name,version]]],networkVlans[id],blockDevices[diskImage[id,capacity,units,type[keyName]]]]"},
		{"hardware", "getHardware", "mask[id,accountId,hostname,domain,serialNumber,manufacturerSerialNumber,operatingSystemReferenceCode,memory[id,capacity,hardwareComponentModel[id,manufacturer,name,version,capacity]],raidControllers[id,raidMode,hardwareComponentModel[id,manufacturer,name,version]],networkComponents[id,name,port,macAddress,primaryIpAddress,status,speed,maxSpeed,networkVlanId],allowedNetworkStorage[id],processorPhysicalCoreAmount,processorCount,processors[id,hardwareComponentModel[id,manufacturer,name,version]],memoryCapacity,primaryIpAddress,primaryBackendIpAddress,datacenter[name],operatingSystem[softwareLicense[softwareDescription[name,version]]],networkVlans[id],hardDrives[id,capacity,hardwareComponentModel[id,manufacturer,name,version,capacity]]]"},
		{"vlan", "getNetworkVlans", "mask[id,accountId,name,vlanNumber,networkSpace,datacenter[name],primaryRouter[id],attachedNetworkGateway[id],networkVlanFirewall[" + firewallMaskFields + "]]"},
		{"storage", "getNetworkStorage", "mask[id,accountId,capacityGb,nasType,serviceResource[datacenter[id,name]],billingItem[location[id,name]],storageType[keyName],iscsiLuns[id]]"},
	}
	specs = append(specs, networkQueries()...)
	if c.includeSubnets {
		specs = append(specs, subnetQuery())
	}
	firewalls := []Resource{}
	var firewallErr error
	inv := Inventory{CollectedAt: time.Now().UTC(), Resources: []Resource{}, Categories: []Category{}, SubnetScope: c.includeSubnets}
	for _, spec := range specs {
		collected, err := c.collectCategory(ctx, accountID, apiKey, spec)
		resources := collected.resources
		firewalls = append(firewalls, collected.firewalls...)
		if firewallErr == nil {
			firewallErr = collected.firewallErr
		}
		category := Category{Kind: spec.kind, Complete: err == nil, Count: len(resources)}
		if err != nil {
			category.ErrorCode = errorCode(err)
			category.ErrorDescription = errorDescription(err)
		}
		inv.Categories = append(inv.Categories, category)
		inv.Resources = append(inv.Resources, resources...)
		if ctx.Err() != nil {
			return inv, ctx.Err()
		}
	}
	collectFirewalls(&inv, firewalls, firewallErr)
	return inv, nil
}

func (c *Client) collectCategory(ctx context.Context, account int64, apiKey string, spec querySpec) (categoryCollection, error) {
	result := categoryCollection{resources: []Resource{}, firewalls: []Resource{}}
	seen := map[int64]bool{}
	var catalogue map[int64]string
	var enrichmentErr error
	catalogueLoaded := false
	for page := 0; page < c.maxPages; page++ {
		query := url.Values{"objectMask": {spec.mask}, "resultLimit": {strconv.Itoa(page*c.pageSize) + "," + strconv.Itoa(c.pageSize)}}
		var body []byte
		var headers http.Header
		var err error
		if spec.kind == "load_balancer" {
			body, headers, err = c.getPath(ctx, "/SoftLayer_Network_LBaaS_LoadBalancer/getAllObjects.json", apiKey, query)
		} else {
			body, headers, err = c.get(ctx, spec.method, account, apiKey, query)
		}
		if err != nil {
			return result, err
		}
		var rows []providerResource
		if json.Unmarshal(body, &rows) != nil || rows == nil {
			return result, integrations.Diagnostic("provider_response_decode_failed")
		}
		if len(rows) > c.pageSize {
			return result, integrations.Diagnostic("provider_pagination_invalid")
		}
		if spec.kind == "storage" && !catalogueLoaded && needsDatacenterCatalogue(rows) {
			catalogueLoaded = true
			catalogue, err = c.datacenterCatalogue(ctx, apiKey)
			if err != nil {
				enrichmentErr = errors.Join(integrations.Diagnostic("storage_location_lookup_failed"), err)
			}
		}
		for _, row := range rows {
			if row.ID <= 0 || seen[row.ID] || (spec.kind != "router" && row.AccountID != 0 && row.AccountID != account) || (spec.kind == "load_balancer" && row.AccountID != account) {
				return result, integrations.Diagnostic("provider_identity_conflict")
			}
			seen[row.ID] = true
			for _, lun := range row.IscsiLuns {
				if lun.ID <= 0 {
					return result, integrations.Diagnostic("provider_identity_conflict")
				}
			}
			resource := normalize(row, spec.kind, account)
			if spec.kind == "hardware" {
				if err := validateProviderHardware(row, resource); err != nil {
					return result, err
				}
			}
			if err := applyNetworkFacts(&resource, row); err != nil {
				return result, err
			}
			if spec.kind == "storage" {
				applyBillingPlacement(&resource, row, catalogue)
			}
			redactResource(&resource, apiKey)
			result.resources = append(result.resources, resource)
			if firewall := observedFirewall(row, spec.kind); firewall != nil {
				// A firewall that breaks a bound is dropped and makes only the firewall category incomplete.
				normalized, err := normalizeFirewall(*firewall, account, apiKey)
				if err != nil {
					if result.firewallErr == nil {
						result.firewallErr = err
					}
				} else {
					result.firewalls = append(result.firewalls, normalized)
				}
			}
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
		}
		if value := headers.Get("SoftLayer-Total-Items"); value != "" {
			total, err := strconv.Atoi(value)
			if err != nil || total < len(result.resources) {
				return result, integrations.Diagnostic("provider_pagination_invalid")
			}
			if len(result.resources) == total {
				return result, enrichmentErr
			}
			if len(rows) == 0 {
				return result, integrations.Diagnostic("provider_pagination_invalid")
			}
		} else if len(rows) < c.pageSize {
			return result, enrichmentErr
		}
	}
	return result, integrations.ErrLimit
}

type providerResource struct {
	ProcessorCount                                                               *int
	Processors                                                                   []providerComponent
	Domain, SerialNumber, ManufacturerSerialNumber, OperatingSystemReferenceCode string
	Memory, RAIDControllers                                                      []providerComponent
	NetworkComponents                                                            []providerNetworkInterface
	AllowedNetworkStorage                                                        []struct{ ID int64 }

	NetworkFirewall                               *providerFirewall
	PrimaryRouter                                 struct{ ID int64 }
	AttachedNetworkGateway                        struct{ ID int64 }
	NetworkVlanFirewall                           *providerFirewall
	NetworkGateway                                struct{ ID int64 }
	PrivateVlanID, PublicVlanID                   int64
	ManagementIPAddress, Address, OperatingStatus string
	InsideVlans                                   []struct{ NetworkVlanID int64 }
	Members                                       []struct {
		ID, HardwareID              int64
		Address, ProvisioningStatus string
	}

	VLANNumber                                                                                 *int
	VLANEvidence                                                                               []VLANEvidence `json:"-"`
	Account                                                                                    struct{ ID int64 }
	IscsiLuns                                                                                  []struct{ ID int64 }
	ID, AccountID                                                                              int64
	Hostname, Name, PrimaryIPAddress, PrimaryBackendIPAddress, NetworkSpace, NetworkIdentifier string
	MaxCPU, MaxMemory, ProcessorPhysicalCoreAmount, MemoryCapacity                             *int
	CIDR                                                                                       int
	CapacityGB                                                                                 *float64 `json:"capacityGb"`
	NASType                                                                                    string   `json:"nasType"`
	DataCenter                                                                                 struct{ Name string }
	ServiceResource                                                                            struct{ DataCenter providerLocation }
	BillingItem                                                                                struct{ Location providerLocation }
	StorageType                                                                                struct{ KeyName string }
	SubnetType                                                                                 string
	RoutingTypeKeyName                                                                         string
	BoundRouterFlag                                                                            *bool
	EndPointIPAddress                                                                          struct{ IPAddress string }
	OperatingSystem                                                                            struct {
		SoftwareLicense struct {
			SoftwareDescription struct{ Name, Version string }
		}
	}
	NetworkVlans  []struct{ ID int64 }
	NetworkVlan   struct{ ID int64 }
	NetworkVlanID int64 `json:"networkVlanId"`
	Subnets       []struct{ ID int64 }
	BlockDevices  []struct {
		DiskImage struct {
			ID       int64
			Capacity *float64
			Units    string
			Type     struct{ KeyName string }
		}
	}
	HardDrives []providerComponent
}

func normalize(p providerResource, kind string, account int64) Resource {
	r := Resource{ID: strconv.FormatInt(p.ID, 10), Kind: kind, AccountID: account, Name: p.Name, OS: p.OperatingSystem.SoftwareLicense.SoftwareDescription.Name,
		OSVersion: p.OperatingSystem.SoftwareLicense.SoftwareDescription.Version, PublicIP: p.PrimaryIPAddress, PrivateIP: p.PrimaryBackendIPAddress, DataCenter: p.DataCenter.Name,
		CPU: p.MaxCPU, MemoryMB: p.MaxMemory, Network: p.NetworkSpace, CapacityGB: p.CapacityGB}
	if kind == "vlan" {
		r.VLANNumber = p.VLANNumber
	}
	if p.Hostname != "" {
		r.Name = p.Hostname
	}
	if kind == "hardware" {
		r.Hardware = normalizeHardware(p)
		r.ProcessorCount = p.ProcessorCount
		for _, processor := range p.Processors {
			model := processor.HardwareComponentModel
			r.Processors = append(r.Processors, Processor{ID: strconv.FormatInt(processor.ID, 10), Model: strings.TrimSpace(model.Name), ModelID: optionalID(model.ID), Manufacturer: model.Manufacturer, Version: model.Version})
		}
		sort.Slice(r.Processors, func(i, j int) bool { return r.Processors[i].ID < r.Processors[j].ID })
		r.CPU = p.ProcessorPhysicalCoreAmount
		if p.MemoryCapacity != nil && *p.MemoryCapacity >= 0 && *p.MemoryCapacity < 1<<30 {
			mb := *p.MemoryCapacity * 1024
			r.MemoryMB = &mb
		}
	}
	if kind == "subnet" {
		r.VLANEvidence = append([]VLANEvidence{}, p.VLANEvidence...)
		r.SubnetType = p.SubnetType
		r.RoutingType = p.RoutingTypeKeyName
		r.BoundRouter = p.BoundRouterFlag
		r.EndpointIP = p.EndPointIPAddress.IPAddress
	}
	if kind == "subnet" && p.NetworkIdentifier != "" {
		r.CIDR = p.NetworkIdentifier + "/" + strconv.Itoa(p.CIDR)
	}
	if kind == "storage" {
		for _, lun := range p.IscsiLuns {
			r.StorageVolumeIDs = append(r.StorageVolumeIDs, strconv.FormatInt(lun.ID, 10))
		}
		r.Network = p.NASType
		r.DataCenter = p.ServiceResource.DataCenter.Name
		r.StorageType = p.StorageType.KeyName
		if r.DataCenter != "" {
			r.PlacementSource = "service_resource"
			r.PlacementEvidence = append(r.PlacementEvidence, PlacementEvidence{Source: "service_resource", DataCenter: r.DataCenter})
		}
	}
	for _, v := range p.NetworkVlans {
		if v.ID > 0 {
			r.VLANIDs = append(r.VLANIDs, strconv.FormatInt(v.ID, 10))
		}
	}
	if p.NetworkVlanID > 0 {
		r.VLANIDs = append(r.VLANIDs, strconv.FormatInt(p.NetworkVlanID, 10))
	}
	if p.NetworkVlan.ID > 0 {
		r.VLANIDs = append(r.VLANIDs, strconv.FormatInt(p.NetworkVlan.ID, 10))
	}
	for _, d := range p.BlockDevices {
		if d.DiskImage.ID > 0 {
			r.Disks = append(r.Disks, Disk{ID: strconv.FormatInt(d.DiskImage.ID, 10), CapacityGB: diskGB(d.DiskImage.Capacity, d.DiskImage.Units), Type: d.DiskImage.Type.KeyName})
		}
	}
	for _, d := range p.HardDrives {
		if d.ID <= 0 {
			continue
		}

		var capacityGB *float64
		if d.HardwareComponentModel.Capacity != nil {
			value := float64(*d.HardwareComponentModel.Capacity)
			capacityGB = &value
		}

		r.Disks = append(r.Disks, Disk{
			ID:               strconv.FormatInt(d.ID, 10),
			CapacityGB:       capacityGB,
			Type:             "local",
			ModelID:          optionalID(d.HardwareComponentModel.ID),
			Model:            d.HardwareComponentModel.Name,
			Manufacturer:     d.HardwareComponentModel.Manufacturer,
			Version:          d.HardwareComponentModel.Version,
			ReportedCapacity: reportedCapacity(d.Capacity),
		})
	}
	return r
}

func redactResource(r *Resource, apiKey string) {
	clean := func(s string) string {
		if apiKey != "" {
			s = strings.ReplaceAll(s, apiKey, "[REDACTED]")
		}
		if len(s) > 512 {
			s = s[:512]
		}
		return s
	}
	for _, p := range []*string{&r.Name, &r.OS, &r.OSVersion, &r.PublicIP, &r.PrivateIP, &r.DataCenter, &r.Network, &r.CIDR, &r.PlacementSource, &r.StorageType, &r.SubnetType, &r.RoutingType, &r.EndpointIP, &r.Endpoint, &r.Status} {
		*p = clean(*p)
	}
	for i := range r.BackendMembers {
		m := &r.BackendMembers[i]
		m.Address, m.Status = clean(m.Address), clean(m.Status)
	}
	for i := range r.VLANEvidence {
		observation := &r.VLANEvidence[i]
		for _, field := range []*string{&observation.VLANID, &observation.Source, &observation.InterfaceID, &observation.AddressID, &observation.PrimarySubnetID} {
			*field = clean(*field)
		}
	}
	for i := range r.PlacementEvidence {
		r.PlacementEvidence[i].Source = clean(r.PlacementEvidence[i].Source)
		r.PlacementEvidence[i].DataCenter = clean(r.PlacementEvidence[i].DataCenter)
		r.PlacementEvidence[i].ResourceID = clean(r.PlacementEvidence[i].ResourceID)
	}
	for i := range r.FirewallRules {
		rule := &r.FirewallRules[i]
		for _, field := range []*string{&rule.ID, &rule.Action, &rule.Protocol, &rule.Status, &rule.SourceIPAddress, &rule.SourceIPSubnetMask, &rule.DestinationIPAddress, &rule.DestinationIPSubnetMask} {
			*field = clean(*field)
		}
	}
	RedactHardwareDetails(r, apiKey)
	for i := range r.Disks {
		r.Disks[i].Type = clean(r.Disks[i].Type)
	}
}

func errorCode(err error) string {
	var provider *integrations.ProviderError
	if errors.As(err, &provider) {
		return provider.Code()
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "collection_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "provider_timeout"
	case errors.Is(err, integrations.ErrAPIKeyInvalid):
		return "invalid_api_key"
	case errors.Is(err, integrations.ErrIdentityLink):
		return "identity_link_required"
	case errors.Is(err, integrations.ErrPermission):
		return "permission_denied"
	case errors.Is(err, integrations.ErrCredentials):
		return "credentials_rejected"
	case errors.Is(err, integrations.ErrLimit):
		return "collection_limit"
	default:
		return "collection_failed"
	}
}

func diskGB(capacity *float64, units string) *float64 {
	if capacity == nil || *capacity < 0 {
		return nil
	}
	value := *capacity
	switch strings.ToUpper(units) {
	case "", "GB":
	case "MB":
		value /= 1024
	case "TB":
		value *= 1024
	default:
		return nil
	}
	return &value
}

func errorDescription(err error) string {
	var provider *integrations.ProviderError
	if errors.As(err, &provider) {
		return provider.Description()
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "Inventory collection was cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "IBM request timed out"
	case errors.Is(err, integrations.ErrCredentials):
		return "IBM rejected the supplied credentials"
	case errors.Is(err, integrations.ErrPermission):
		return "IBM denied inventory access"
	case errors.Is(err, integrations.ErrLimit):
		return "Inventory exceeded a configured collection limit"
	default:
		return "IBM inventory collection failed"
	}
}
