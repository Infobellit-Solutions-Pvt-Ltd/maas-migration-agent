// Package evidence normalizes observed inventory and applies a local test policy.
package evidence

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// ErrInvalid means inventory facts are malformed or contradictory identities exist.
var ErrInvalid = errors.New("invalid inventory facts")

// Normalize copies, validates, sorts and reconciles explicit provider facts.
// Subnets are kept only for snapshots that declare subnet scope; legacy snapshots exclude them.
// Collection time is omitted from canonical facts.
func Normalize(ctx context.Context, input classic.Inventory, accountID int64) (classic.Inventory, error) {
	if err := ctx.Err(); err != nil {
		return classic.Inventory{}, err
	}
	input = input.WithoutSubnets()
	for _, resource := range input.Resources {
		if err := ctx.Err(); err != nil {
			return classic.Inventory{}, err
		}
		if !validResource(resource) || (accountID > 0 && resource.AccountID > 0 && resource.AccountID != accountID) {
			return classic.Inventory{}, ErrInvalid
		}
		if accountID == 0 && resource.AccountID > 0 {
			accountID = resource.AccountID
		}
	}
	for _, category := range input.Categories {
		if !classic.IsInventoryKind(category.Kind) || category.Count < 0 || !validXMLText(category.ErrorCode) {
			return classic.Inventory{}, ErrInvalid
		}
	}
	// Deliberately omit collection time from canonical facts and provenance hashes.
	input.CollectedAt = classic.Inventory{}.CollectedAt
	data, err := json.Marshal(input)
	if err != nil {
		return classic.Inventory{}, ErrInvalid
	}
	var canonical classic.Inventory
	if json.Unmarshal(data, &canonical) != nil {
		return classic.Inventory{}, ErrInvalid
	}
	resources := make(map[string][]byte, len(canonical.Resources))
	unique := []classic.Resource{}
	for _, resource := range canonical.Resources {
		if err := ctx.Err(); err != nil {
			return classic.Inventory{}, err
		}
		if err := normalizeNetwork(&resource); err != nil {
			return classic.Inventory{}, err
		}
		if err := normalizePlacement(&resource); err != nil {
			return classic.Inventory{}, err
		}
		resource.VLANIDs = sortedReferences(resource.VLANIDs)
		resource.StorageVolumeIDs = sortedReferences(resource.StorageVolumeIDs)
		resource.Disks, err = canonicalDisks(resource.Disks)
		if err != nil {
			return classic.Inventory{}, err
		}
		for i := range resource.Processors {
			resource.Processors[i].Model = strings.TrimSpace(resource.Processors[i].Model)
		}
		sort.Slice(resource.Processors, func(i, j int) bool { return resource.Processors[i].ID < resource.Processors[j].ID })
		normalizeHardwareMetadata(&resource)
		encoded, err := json.Marshal(resource)
		if err != nil {
			return classic.Inventory{}, ErrInvalid
		}
		key := resource.Kind + ":" + resource.ID
		if previous, exists := resources[key]; exists {
			if !bytes.Equal(previous, encoded) {
				return classic.Inventory{}, ErrInvalid
			}
			continue
		}
		resources[key] = encoded
		unique = append(unique, resource)
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i].Kind+":"+unique[i].ID < unique[j].Kind+":"+unique[j].ID })
	canonical.Resources = unique
	categories := map[string]classic.Category{}
	for _, category := range canonical.Categories {
		if !classic.IsInventoryKind(category.Kind) || category.Count < 0 || !validXMLText(category.ErrorCode) {
			return classic.Inventory{}, ErrInvalid
		}
		if previous, exists := categories[category.Kind]; exists && previous != category {
			return classic.Inventory{}, ErrInvalid
		}
		categories[category.Kind] = category
	}
	canonical.Categories = []classic.Category{}
	for _, category := range categories {
		canonical.Categories = append(canonical.Categories, category)
	}
	sort.Slice(canonical.Categories, func(i, j int) bool { return canonical.Categories[i].Kind < canonical.Categories[j].Kind })
	if err := reconcile(ctx, &canonical); err != nil {
		return classic.Inventory{}, err
	}
	return canonical, nil
}

func canonicalDisks(disks []classic.Disk) ([]classic.Disk, error) {
	result := []classic.Disk{}
	seen := map[string]classic.Disk{}
	for _, disk := range disks {
		if disk.ID != "" {
			if previous, exists := seen[disk.ID]; exists {
				if !reflect.DeepEqual(previous, disk) {
					return nil, ErrInvalid
				}
				continue
			}
			seen[disk.ID] = disk
		}
		result = append(result, disk)
	}
	sort.Slice(result, func(i, j int) bool {
		a, _ := json.Marshal(result[i])
		b, _ := json.Marshal(result[j])
		return bytes.Compare(a, b) < 0
	})
	return result, nil
}

func sortedReferences(values []string) []string {
	result := append([]string{}, values...)
	sort.Strings(result)
	unique := result[:0]
	for _, value := range result {
		if len(unique) == 0 || unique[len(unique)-1] != value {
			unique = append(unique, value)
		}
	}
	return unique
}

func validResource(resource classic.Resource) bool {
	if !classic.IsInventoryKind(resource.Kind) || strings.TrimSpace(resource.ID) == "" || resource.AccountID < 0 {
		return false
	}
	if resource.VLANNumber != nil && *resource.VLANNumber < 0 {
		return false
	}
	if (resource.CPU != nil && *resource.CPU < 0) || (resource.MemoryMB != nil && *resource.MemoryMB < 0) || !validCapacity(resource.CapacityGB) {
		return false
	}
	if classic.ValidateHardware(resource) != nil {
		return false
	}
	fields := []string{resource.ID, resource.Kind, resource.Name, resource.OS, resource.OSVersion, resource.PublicIP, resource.PrivateIP, resource.DataCenter, resource.Network, resource.CIDR, resource.PlacementSource, resource.StorageType, resource.SubnetType, resource.RoutingType, resource.EndpointIP, resource.Endpoint, resource.Status}
	for _, value := range fields {
		if !validXMLText(value) {
			return false
		}
	}
	if len(resource.VLANEvidence) > 0 {
		return false // Interface evidence belongs only to excluded legacy subnets.
	}
	if len(resource.StorageVolumeIDs) > 0 && resource.Kind != "storage" {
		return false
	}
	references := append(append([]string{}, resource.VLANIDs...), resource.StorageVolumeIDs...)
	for _, value := range references {
		if strings.TrimSpace(value) == "" || !validXMLText(value) {
			return false
		}
	}
	for _, disk := range resource.Disks {
		if !validXMLText(disk.ID) || !validXMLText(disk.Type) || !validCapacity(disk.CapacityGB) {
			return false
		}
	}
	return true
}

func validCapacity(capacity *float64) bool {
	return capacity == nil || (*capacity >= 0 && !math.IsNaN(*capacity) && !math.IsInf(*capacity, 0))
}

func validXMLText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r != '\t' && r != '\n' && r != '\r' && (r < 0x20 || r == 0xfffe || r == 0xffff) {
			return false
		}
	}
	return true
}

// Hash binds an account to its canonical inventory, excluding collection time.
func Hash(accountID int64, inventory classic.Inventory) (string, error) {
	data, err := json.Marshal(struct {
		AccountID  int64              `json:"account_id"`
		Resources  []classic.Resource `json:"resources"`
		Categories []classic.Category `json:"categories"`
	}{AccountID: accountID, Resources: inventory.Resources, Categories: inventory.Categories})
	if err != nil {
		return "", ErrInvalid
	}
	return hashBytes(data), nil
}

func hashBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
