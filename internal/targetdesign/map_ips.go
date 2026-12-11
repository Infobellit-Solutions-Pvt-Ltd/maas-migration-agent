package targetdesign

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// MapIPsArgs is the tool input for targetdesign.map_ips.
type MapIPsArgs struct {
	SubnetCIDR  string
	Selected    []classic.Resource
	Overrides   []IPOverride
	SelectedIDs []string // resource keys in preferred order; defaults to Selected order
}

// MapIPsResult is the tool output.
type MapIPsResult struct {
	Mappings []IPMapping `json:"ip_mappings"`
	Blockers []string    `json:"blockers,omitempty"`
}

// MapIPs assigns each selected VM a private address in subnet_cidr.
// Order is resource-id ascending among SelectedIDs / Selected. Skips five IBM-reserved addresses.
func MapIPs(args MapIPsArgs) MapIPsResult {
	subnet, ok := prefix(args.SubnetCIDR)
	if !ok {
		return MapIPsResult{Blockers: []string{"ip_unmappable"}}
	}
	overrideByKey := map[string]string{}
	for _, o := range args.Overrides {
		if o.SourceResourceID != "" && o.TargetIP != "" {
			overrideByKey[o.SourceResourceID] = o.TargetIP
		}
	}
	keys := slices.Clone(args.SelectedIDs)
	if len(keys) == 0 {
		for _, r := range args.Selected {
			if r.Kind == "vm" || r.Kind == "hardware" {
				keys = append(keys, r.Kind+":"+r.ID)
			}
		}
	}
	slices.Sort(keys)
	byKey := map[string]classic.Resource{}
	for _, r := range args.Selected {
		byKey[r.Kind+":"+r.ID] = r
	}

	usable := usableIPs(subnet)
	used := map[string]bool{}
	out := make([]IPMapping, 0, len(keys))
	seq := 0
	for _, key := range keys {
		r, exists := byKey[key]
		if !exists {
			return MapIPsResult{Blockers: []string{"ip_unmappable"}}
		}
		sourceIP := r.PrivateIP
		vlanID := ""
		if len(r.VLANIDs) > 0 {
			vlanID = r.VLANIDs[0]
		}
		workloadID := plannedID(key)
		if tip, ok := overrideByKey[key]; ok {
			addr, err := netip.ParseAddr(tip)
			if err != nil || !addr.Is4() || !subnet.Contains(addr) || isReserved(subnet, addr) || used[tip] {
				return MapIPsResult{Blockers: []string{"ip_unmappable"}}
			}
			used[tip] = true
			out = append(out, IPMapping{
				SourceResourceID: key, SourceIP: sourceIP, VLANID: vlanID,
				TargetWorkloadID: workloadID, TargetIP: tip, Method: MethodOverride,
			})
			continue
		}
		for seq < len(usable) && used[usable[seq]] {
			seq++
		}
		if seq >= len(usable) {
			return MapIPsResult{Blockers: []string{"ip_unmappable"}}
		}
		tip := usable[seq]
		seq++
		used[tip] = true
		out = append(out, IPMapping{
			SourceResourceID: key, SourceIP: sourceIP, VLANID: vlanID,
			TargetWorkloadID: workloadID, TargetIP: tip, Method: MethodSequential,
		})
	}
	return MapIPsResult{Mappings: out}
}

func usableIPs(subnet netip.Prefix) []string {
	capacity := 1 << (32 - subnet.Bits())
	if capacity <= reservedSubnetAddresses {
		return nil
	}
	base := subnet.Addr()
	// Skip first 4 and last 1 (5 reserved).
	out := make([]string, 0, capacity-reservedSubnetAddresses)
	for i := 4; i < capacity-1; i++ {
		out = append(out, addrAt(base, i).String())
	}
	return out
}

func isReserved(subnet netip.Prefix, addr netip.Addr) bool {
	capacity := 1 << (32 - subnet.Bits())
	base := subnet.Addr()
	for i := 0; i < 4; i++ {
		if addr == addrAt(base, i) {
			return true
		}
	}
	return addr == addrAt(base, capacity-1)
}

func addrAt(base netip.Addr, offset int) netip.Addr {
	b := base.As4()
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n += uint32(offset)
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

func sourceKeyFromVMRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.Contains(ref, ":") {
		return ref
	}
	if strings.HasPrefix(ref, "vm-") {
		return "vm:" + strings.TrimPrefix(ref, "vm-")
	}
	if strings.HasPrefix(ref, "vsi:") {
		return strings.TrimPrefix(ref, "vsi:")
	}
	return ref
}

func formatCIDR(ip string, bits *int, mask string) string {
	if ip == "" {
		return ""
	}
	if bits != nil {
		return fmt.Sprintf("%s/%d", ip, *bits)
	}
	if mask != "" {
		ones, err := netMaskOnes(mask)
		if err == nil {
			return fmt.Sprintf("%s/%d", ip, ones)
		}
	}
	return ip + "/32"
}

func netMaskOnes(mask string) (int, error) {
	addr, err := netip.ParseAddr(mask)
	if err != nil || !addr.Is4() {
		return 0, fmt.Errorf("bad mask")
	}
	b := addr.As4()
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	ones := 0
	for i := 31; i >= 0; i-- {
		if n&(1<<uint(i)) == 0 {
			break
		}
		ones++
	}
	// Count from MSB.
	ones = 0
	for i := 31; i >= 0; i-- {
		if n&(1<<uint(i)) != 0 {
			ones++
		} else {
			break
		}
	}
	return ones, nil
}
