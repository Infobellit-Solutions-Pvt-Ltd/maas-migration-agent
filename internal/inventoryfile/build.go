package inventoryfile

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

var (
	reVLAN    = regexp.MustCompile(`(?i)VLAN\s*(\d+)`)
	reCIDR    = regexp.MustCompile(`\b(\d+\.\d+\.\d+\.\d+/\d+)\b`)
	reIPv4    = regexp.MustCompile(`\b(\d+\.\d+\.\d+\.\d+)\b`)
	reDiskGB  = regexp.MustCompile(`(?i)Size\s*=\s*(\d+)\s*GB`)
	reNatRule = regexp.MustCompile(`(?i)Rule\s+(\d+)\s*:\s*([0-9./]+)\s*→\s*(\S+)`)
)

func finalizeInventory(inv classic.Inventory) classic.Inventory {
	inv.CollectedAt = time.Now().UTC()
	counts := map[string]int{}
	for _, r := range inv.Resources {
		counts[r.Kind]++
	}
	kinds := append([]string{}, classic.InventoryKinds()...)
	if inv.SubnetScope || counts["subnet"] > 0 {
		inv.SubnetScope = true
		kinds = append(kinds, "subnet")
	}
	inv.Categories = nil
	for _, k := range kinds {
		inv.Categories = append(inv.Categories, classic.Category{Kind: k, Complete: true, Count: counts[k]})
	}
	return inv
}

func intPtr(v int) *int { return &v }

func f64Ptr(v float64) *float64 { return &v }

func parseMemMB(s string) *int {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "n/a" {
		return nil
	}
	s = strings.ReplaceAll(s, ",", "")
	if strings.HasSuffix(s, "gb") {
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(s, "gb")))
		if err == nil {
			return intPtr(n * 1024)
		}
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	// Cognos Memory column for VSIs is already MiB in the LB_FW workbook.
	return intPtr(n)
}

func parseCPU(s string) *int {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "n/a") {
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return intPtr(n)
}

func parseDisks(blockDevices string) []classic.Disk {
	if strings.TrimSpace(blockDevices) == "" || strings.EqualFold(strings.TrimSpace(blockDevices), "n/a") {
		return nil
	}
	disks := []classic.Disk{}
	for i, m := range reDiskGB.FindAllStringSubmatch(blockDevices, -1) {
		gb, _ := strconv.ParseFloat(m[1], 64)
		disks = append(disks, classic.Disk{ID: fmt.Sprintf("disk-%d", i+1), CapacityGB: f64Ptr(gb), Type: "local"})
	}
	if len(disks) == 0 {
		disks = append(disks, classic.Disk{ID: "disk-1", CapacityGB: f64Ptr(50), Type: "local"})
	}
	return disks
}

func na(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "n/a") || strings.EqualFold(s, "none") {
		return ""
	}
	return s
}

func extractVLANID(s string) string {
	if m := reVLAN.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "n/a") {
		return ""
	}
	if _, err := strconv.Atoi(s); err == nil {
		return s
	}
	return ""
}

func ensureVLAN(resources *[]classic.Resource, accountID int64, vlanID, dc string) {
	if vlanID == "" {
		return
	}
	for _, r := range *resources {
		if r.Kind == "vlan" && r.ID == vlanID {
			return
		}
	}
	vn, _ := strconv.Atoi(vlanID)
	*resources = append(*resources, classic.Resource{
		Kind: "vlan", ID: vlanID, AccountID: accountID, DataCenter: dc, Name: "VLAN " + vlanID, VLANNumber: intPtr(vn),
	})
}

func ensureSubnet(resources *[]classic.Resource, accountID int64, cidr, vlanID, dc string) {
	if cidr == "" {
		return
	}
	id := strings.ReplaceAll(cidr, "/", "-")
	for _, r := range *resources {
		if r.Kind == "subnet" && r.ID == id {
			return
		}
	}
	vlans := []string{}
	if vlanID != "" {
		vlans = []string{vlanID}
	}
	*resources = append(*resources, classic.Resource{
		Kind: "subnet", ID: id, AccountID: accountID, DataCenter: dc, CIDR: cidr, Network: cidr, VLANIDs: vlans,
	})
}

func parseGatewayPrivate(s string) (ip, cidr, vlanID string) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "n/a") {
		return "", "", ""
	}
	vlanID = extractVLANID(s)
	if m := reCIDR.FindStringSubmatch(s); len(m) == 2 {
		cidr = m[1]
		ip = strings.Split(cidr, "/")[0]
		return
	}
	if m := reIPv4.FindStringSubmatch(s); len(m) == 2 {
		ip = m[1]
	}
	return
}

func firewallRulesFromNAT(natBlob string) []classic.FirewallRule {
	rules := []classic.FirewallRule{}
	for _, m := range reNatRule.FindAllStringSubmatch(natBlob, -1) {
		id := m[1]
		src := m[2]
		rules = append(rules, classic.FirewallRule{
			ID: id, Action: "permit", Protocol: "any", Status: "active",
			SourceIPAddress: src, DestinationIPAddress: "0.0.0.0", DestinationPortStart: intPtr(0), DestinationPortEnd: intPtr(0),
		})
	}
	return rules
}
