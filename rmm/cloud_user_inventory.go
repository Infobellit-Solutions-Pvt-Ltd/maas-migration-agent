package rmm

import (
	"context"
	"encoding/json"
	"strings"
)

// CloudUserInventory contains only approved provisioning metadata.
type CloudUserInventory struct {
	Observation    CloudUserObservation
	ResourceGroups []string
	Regions        []ProvisioningRegion
}

// ProvisioningRegion preserves the region-to-VPC relationships returned by RMM.
type ProvisioningRegion struct {
	Name        string            `json:"name"`
	Zones       []string          `json:"zones"`
	VSIProfiles []string          `json:"vsi_profiles"`
	Images      []string          `json:"images"`
	VPCs        []ProvisioningVPC `json:"vpcs"`
}

// ProvisioningVPC contains the resources belonging to one VPC.
type ProvisioningVPC struct {
	Name           string   `json:"name"`
	Subnets        []string `json:"subnets"`
	SecurityGroups []string `json:"security_groups"`
}

// ShowCloudUserInventory reads inventory without decrypting or returning credentials.
func (c *Client) ShowCloudUserInventory(ctx context.Context, name string) (CloudUserInventory, error) {
	body, status, err := c.showCloudUsers(ctx, name)
	if err != nil {
		return CloudUserInventory{}, err
	}
	result, err := parseCloudUserInventory(body, name)
	result.Observation.HTTPStatus = status
	if err != nil {
		return CloudUserInventory{Observation: result.Observation}, &RequestError{Reason: ErrInvalidResponse, StatusCode: status}
	}
	return result, nil
}

type inventoryName struct {
	Name string `json:"name"`
}
type inventoryVPC struct {
	Name           string          `json:"name"`
	Subnets        []inventoryName `json:"subnet"`
	SecurityGroups []inventoryName `json:"sg"`
}
type inventoryRegion struct {
	Name     string          `json:"name"`
	Zones    []inventoryName `json:"zone"`
	Profiles []inventoryName `json:"vsi"`
	Images   []inventoryName `json:"image"`
	VPCs     []inventoryVPC  `json:"vpc"`
}

func parseCloudUserInventory(body []byte, name string) (CloudUserInventory, error) {
	observation, err := parseCloudUserObservation(body, name)
	if err != nil {
		return CloudUserInventory{}, err
	}
	result := CloudUserInventory{Observation: observation, ResourceGroups: []string{}, Regions: []ProvisioningRegion{}}
	if !observation.Found || observation.Provider != CloudUserProviderIBMGen2 || observation.State != CloudUserStateReady {
		return result, nil
	}
	var envelope struct {
		Payload struct {
			Info []struct {
				Name  string          `json:"name"`
				Cloud json.RawMessage `json:"cloud"`
			} `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return result, ErrInvalidResponse
	}
	for _, row := range envelope.Payload.Info {
		if row.Name != name {
			continue
		}
		var cloud struct {
			IBM *struct {
				ResourceGroups []inventoryName   `json:"rg"`
				Regions        []inventoryRegion `json:"region"`
			} `json:"ibm"`
		}
		if json.Unmarshal(row.Cloud, &cloud) != nil || cloud.IBM == nil {
			return result, ErrInvalidResponse
		}
		result.ResourceGroups, err = inventoryNames(cloud.IBM.ResourceGroups)
		if err != nil {
			return result, err
		}
		for _, region := range cloud.IBM.Regions {
			if strings.TrimSpace(region.Name) == "" {
				return result, ErrInvalidResponse
			}
			mapped := ProvisioningRegion{Name: region.Name, VPCs: []ProvisioningVPC{}}
			mapped.Zones, err = inventoryNames(region.Zones)
			if err != nil {
				return result, err
			}
			mapped.VSIProfiles, err = inventoryNames(region.Profiles)
			if err != nil {
				return result, err
			}
			mapped.Images, err = inventoryNames(region.Images)
			if err != nil {
				return result, err
			}
			for _, vpc := range region.VPCs {
				if strings.TrimSpace(vpc.Name) == "" {
					return result, ErrInvalidResponse
				}
				subnets, err := inventoryNames(vpc.Subnets)
				if err != nil {
					return result, err
				}
				groups, err := inventoryNames(vpc.SecurityGroups)
				if err != nil {
					return result, err
				}
				mapped.VPCs = append(mapped.VPCs, ProvisioningVPC{Name: vpc.Name, Subnets: subnets, SecurityGroups: groups})
			}
			result.Regions = append(result.Regions, mapped)
		}
	}
	return result, nil
}

func inventoryNames(items []inventoryName) ([]string, error) {
	names := make([]string, 0, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.Name) == "" {
			return nil, ErrInvalidResponse
		}
		names = append(names, item.Name)
	}
	return names, nil
}
