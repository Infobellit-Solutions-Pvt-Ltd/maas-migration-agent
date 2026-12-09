package drawio

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio/icons"
)

// Clean IBM Classic layout (adapted from agentic-cloud-migration classic_clean.go).
// Visual rails/FCR/BCR/VRA placement; edges only for observed topology relationships.
const (
	cleanPageMargin   = 48
	cleanTitleY       = 20
	cleanPublicY      = 110
	cleanDCTop        = 200
	cleanDCGap        = 56
	cleanDCMinH       = 760
	cleanRouterLane   = 220
	cleanGatewayLane  = 260
	cleanVLANGap      = 40
	cleanCardMinW     = 180
	cleanCardMaxW     = 320
	cleanIconSize     = 42
	cleanIconBand     = 52
	cleanIconInset    = 6
	cleanCardPadBottom = 12
	cleanSlotGapX     = 20
	cleanSlotGapY     = 20
	cleanVLANPad       = 24
	cleanVLANHeaderMin = 56
	cleanMaxSlotW      = 420
	cleanDiskMinW      = 140
	cleanBodyFont      = 11
	cleanMetaFont      = 10
	cleanTextPad       = 8
)

type cleanVLANGroup struct {
	vlan       classic.Resource
	workloads  []classic.Resource
	network    string
	routerHost string
	vlanKey    string
	invented   bool // placeholder for unknown membership; no resource key
}

type cleanDCGroup struct {
	name  string
	vlans map[string]*cleanVLANGroup
}

type cleanWorkloadSlot struct {
	server                 classic.Resource
	label, diskLabel       string
	diskBeside             bool
	vmW, vmH, diskW, diskH int
	textW, textH           int
	diskTextW, diskTextH   int
	slotW, slotH           int
	headerH                int
}

type cleanVLANLayout struct {
	key        string
	group      *cleanVLANGroup
	x, y       int
	w, h       int
	columns    int
	boxID      string
	headerH    int
	slots      []cleanWorkloadSlot
	colWidths  []int
	rowHeights []int
}

type cleanDCLayout struct {
	name     string
	group    *cleanDCGroup
	x, y, w, h int
	vlans    []cleanVLANLayout
	gateways []classic.Resource
	lbs      []classic.Resource
	extras   []classic.Resource
}

type cleanTopologyIssue struct {
	RuleID, Datacenter, VLANKey, Message string
}

func buildCleanClassicPage(ctx context.Context, topology sourcedesign.Topology, rules classicArchitectureRules) (page, error) {
	resources := classicOnly(topology.Resources)
	resources = filterClassicNeighborhood(resources, topology.SelectedVMIDs)
	views, err := sourcedesign.ResourceViews(ctx, topology)
	if err != nil {
		return page{}, err
	}
	viewCounts := map[string]int{}
	for _, view := range views {
		if !strings.HasPrefix(view.ResourceKey, "managed_service:") {
			viewCounts[view.ResourceKey]++
		}
	}

	dcs := groupClassicByDatacenter(resources)
	routersByDC := routersByDatacenter(dcs, resources)
	gatewaysByDC := gatewaysByDatacenter(dcs, resources)
	lbsByDC := lbsByDatacenter(dcs, resources)
	extrasByDC := extrasByDatacenter(dcs, resources)
	issues := validateClassicTopology(dcs, routersByDC, rules)
	issuesByVLAN := map[string][]cleanTopologyIssue{}
	for _, issue := range issues {
		key := issue.Datacenter + "/" + issue.VLANKey
		issuesByVLAN[key] = append(issuesByVLAN[key], issue)
	}

	p := page{ID: "classic-source", Name: "Classic Architecture"}
	cells := []cell{{ID: "0"}, {ID: "1", Parent: "0"}}
	seq := 0
	nextID := func(prefix string) string {
		seq++
		return cellID(prefix, fmt.Sprintf("%d", seq))
	}
	endpoints := map[string][]viewEndpoint{}

	dcNames := make([]string, 0, len(dcs))
	for name := range dcs {
		dcNames = append(dcNames, name)
	}
	sort.Strings(dcNames)

	if len(dcNames) == 0 {
		cells = append(cells,
			cleanText(nextID("text"), "IBM Cloud Classic — Source Network Architecture", 40, cleanTitleY, 760, 36, 24, true),
			cleanBox(nextID("dc"), "No discovered Classic resources", 40, 95, 720, 180, "#FFFFFF", "#8D8D8D", true),
		)
		// Still place any classic resources that lack a datacenter grouping edge case.
		for _, view := range views {
			if strings.HasPrefix(view.ResourceKey, "managed_service:") {
				continue
			}
		}
		p.Graph = graph{Width: 800, Height: 600, Cells: cells}
		return p, nil
	}

	layouts := make([]cleanDCLayout, 0, len(dcNames))
	x := cleanPageMargin
	maxDCH := cleanDCMinH
	for _, name := range dcNames {
		if err := ctx.Err(); err != nil {
			return page{}, err
		}
		dc := dcs[name]
		gatewayList := gatewaysByDC[name]
		vlanKeys := make([]string, 0, len(dc.vlans))
		for key := range dc.vlans {
			vlanKeys = append(vlanKeys, key)
		}
		sort.Slice(vlanKeys, func(i, j int) bool {
			left, right := dc.vlans[vlanKeys[i]], dc.vlans[vlanKeys[j]]
			ln, rn := vlanNumber(left.vlan), vlanNumber(right.vlan)
			if ln != rn {
				return ln < rn
			}
			return vlanKeys[i] < vlanKeys[j]
		})
		vlanLayouts := make([]cleanVLANLayout, 0, len(vlanKeys))
		vlanAreaW, tallest := 0, 0
		for _, key := range vlanKeys {
			group := dc.vlans[key]
			associated := cleanVLANAssociated(group, gatewayList)
			layoutVLAN := measureVLANLayout(group, associated, viewCounts, issuesByVLAN[name+"/"+key])
			layoutVLAN.key = key
			vlanLayouts = append(vlanLayouts, layoutVLAN)
			if vlanAreaW > 0 {
				vlanAreaW += cleanVLANGap
			}
			vlanAreaW += layoutVLAN.w
			if layoutVLAN.h > tallest {
				tallest = layoutVLAN.h
			}
		}
		if vlanAreaW == 0 {
			vlanAreaW, tallest = 300, 220
		}
		gatewayLane := 0
		serviceCount := len(gatewayList) + len(lbsByDC[name]) + len(extrasByDC[name])
		if serviceCount > 0 {
			gatewayLane = cleanGatewayLane
			if len(extrasByDC[name]) > 3 {
				gatewayLane += 120
			}
		}
		serviceStackH := estimateServiceStackHeight(gatewayList, lbsByDC[name], extrasByDC[name], rules, viewCounts)
		dcW := 56 + cleanRouterLane + vlanAreaW + gatewayLane + 56
		dcH := max(cleanDCMinH, 360+tallest, 120+serviceStackH)
		layouts = append(layouts, cleanDCLayout{
			name: name, group: dc, x: x, y: cleanDCTop, w: dcW, h: dcH,
			vlans: vlanLayouts, gateways: gatewayList, lbs: lbsByDC[name], extras: extrasByDC[name],
		})
		x += dcW + cleanDCGap
		if dcH > maxDCH {
			maxDCH = dcH
		}
	}

	pageW := x - cleanDCGap + cleanPageMargin
	privateY := cleanDCTop + maxDCH + 40
	pageH := privateY + 125

	reviewNote := evidence.Label(topology.Review) + " — groups show placement; links show observed membership, not verified traffic."
	cells = append(cells,
		cleanText(nextID("text"), "IBM Cloud Classic — Source Network Architecture", 40, cleanTitleY, pageW-80, 36, 24, true),
		cleanText(nextID("text"), "Discovered routing: public/private networks → FCR/BCR → workload VLANs; VRA links are shown only for explicitly associated VLANs", 40, 56, pageW-80, 22, 11, false),
		cleanText(nextID("text"), reviewNote, 40, 78, pageW-80, 16, 10, false),
		cleanRail(nextID("rail"), "IBM Public Network / Internet", 40, cleanPublicY, pageW-80, 52, "#E5F6FF", "#1192e8"),
		cleanRail(nextID("rail"), "IBM Private Network / Backbone", 40, privateY, pageW-80, 52, "#E8F5E9", "#198038"),
	)

	placed := map[string]bool{} // resourceKey\x00viewKey
	for i := range layouts {
		if err := ctx.Err(); err != nil {
			return page{}, err
		}
		layout := &layouts[i]
		layout.h = maxDCH
		more, err := drawCleanDatacenter(ctx, nextID, layout, routersByDC[layout.name], issuesByVLAN, rules, topology, viewCounts, endpoints, placed)
		if err != nil {
			return page{}, err
		}
		cells = append(cells, more...)
	}

	// Place any remaining classic resource views (defensive).
	missX, missY := 40, privateY+90
	for _, view := range views {
		if err := ctx.Err(); err != nil {
			return page{}, err
		}
		if strings.HasPrefix(view.ResourceKey, "managed_service:") {
			continue
		}
		key := view.ResourceKey + "\x00" + view.Key
		if placed[key] {
			continue
		}
		r := resourceByKey(resources, view.ResourceKey)
		cardID := nextID("res")
		label := cleanResourceLabel(r, view, viewCounts[view.ResourceKey])
		cw, ch := cardSize(label, cleanCardMinW, cleanIconBand)
		node := cleanVertex(cardID, "1", label, missX, missY, cw, ch, cleanCardStyle(r, topology, cleanIconBand))
		node.ResourceKey, node.ViewKey = view.ResourceKey, view.Key
		cells = append(cells, node)
		if icon := cleanCardIcon(cardID, cw, cleanIconBand, r.Kind); icon.ID != "" {
			cells = append(cells, icon)
		}
		endpoints[view.ResourceKey] = append(endpoints[view.ResourceKey], viewEndpoint{page: "classic-source", id: cardID, view: view})
		placed[key] = true
		missX += cw + 16
		if missX > pageW-cw {
			missX = 40
			missY += ch + 16
			pageH = max(pageH, missY+ch+40)
		}
	}

	cells = append(cells, cleanText(nextID("text"),
		"Routing relationships come from discovery and the runtime IBM Classic rules. Missing gateways or associations are not invented.",
		40, privateY+65, pageW-80, 30, 10, false))

	// Observed topology edges only (evidence-only). Artifact validation requires every
	// topology relationship to appear; contained VM↔VLAN membership stays unlabeled and
	// thin so containment is visual while coverage remains complete.
	for _, edge := range topology.Relationships {
		if err := ctx.Err(); err != nil {
			return page{}, err
		}
		if strings.HasPrefix(edge.From, "managed_service:") || strings.HasPrefix(edge.To, "managed_service:") {
			continue
		}
		source := selectEndpoint(endpoints[edge.From], edge.To)
		target := selectEndpoint(endpoints[edge.To], edge.From)
		if source.id == "" || target.id == "" {
			continue
		}
		label, color := cleanEdgePresentation(edge, resources)
		width := 1.5
		arrow := true
		if edge.Kind == "vlan_membership" {
			from := resourceByKey(resources, edge.From)
			to := resourceByKey(resources, edge.To)
			if (from.Kind == "vm" || from.Kind == "hardware" || to.Kind == "vm" || to.Kind == "hardware") &&
				from.Kind != "gateway" && to.Kind != "gateway" {
				width = 0.5
				arrow = false
				color = "#D0D0D0"
			} else if strings.Contains(label, "Associated") {
				arrow = true
			} else {
				arrow = false
			}
		}
		cells = append(cells, cleanEdge(nextID("edge"), source.id, target.id, label, color, width, arrow, edge.Kind, cleanEdgeAnchors(edge, resources)))
	}

	p.Graph = graph{Width: max(pageW, missX+cleanCardMinW+40), Height: max(pageH, missY+80), Cells: cells}
	return p, nil
}

func classicOnly(resources []classic.Resource) []classic.Resource {
	out := make([]classic.Resource, 0, len(resources))
	for _, r := range resources {
		if r.ManagedService != nil || r.Kind == "managed_service" {
			continue
		}
		out = append(out, r)
	}
	return out
}

func filterClassicNeighborhood(resources []classic.Resource, selectedVMIDs []string) []classic.Resource {
	if len(selectedVMIDs) == 0 {
		return resources
	}
	keys := map[string]bool{}
	for _, k := range sourcedesign.NeighborhoodKeys(classic.Inventory{Resources: resources}, selectedVMIDs) {
		keys[k] = true
	}
	if len(keys) == 0 {
		return resources
	}
	out := make([]classic.Resource, 0, len(keys))
	for _, r := range resources {
		if keys[sourcedesign.ResourceKey(r)] {
			out = append(out, r)
		}
	}
	return out
}

func estimateServiceStackHeight(gateways, lbs, extras []classic.Resource, rules classicArchitectureRules, viewCounts map[string]int) int {
	h := 0
	measure := func(label string) {
		_, ch := cardSize(label, 200, cleanIconBand)
		h += ch + cleanSlotGapY
	}
	for _, g := range gateways {
		measure(cleanGatewayLabel(g, rules))
	}
	for _, lb := range lbs {
		measure(cleanLBLabel(lb))
	}
	for _, extra := range extras {
		rk := sourcedesign.ResourceKey(extra)
		measure(cleanResourceLabel(extra, sourcedesign.ResourceView{ResourceKey: rk, Key: "primary"}, viewCounts[rk]))
	}
	return h
}

func resourceByKey(resources []classic.Resource, key string) classic.Resource {
	for _, r := range resources {
		if sourcedesign.ResourceKey(r) == key {
			return r
		}
	}
	return classic.Resource{}
}

func groupClassicByDatacenter(resources []classic.Resource) map[string]*cleanDCGroup {
	byID := map[string]classic.Resource{}
	for _, r := range resources {
		byID[sourcedesign.ResourceKey(r)] = r
	}
	dcs := map[string]*cleanDCGroup{}
	ensureDC := func(name string) *cleanDCGroup {
		if name == "" {
			name = "unknown"
		}
		if dcs[name] == nil {
			dcs[name] = &cleanDCGroup{name: name, vlans: map[string]*cleanVLANGroup{}}
		}
		return dcs[name]
	}
	for _, r := range resources {
		if r.Kind != "vlan" {
			continue
		}
		dc := ensureDC(r.DataCenter)
		g := &cleanVLANGroup{vlan: r, network: strings.ToUpper(r.Network), vlanKey: r.ID}
		for _, a := range r.Attachments {
			if a.Relation == "primary_router" || a.Kind == "router" {
				if rt, ok := byID[a.Kind+":"+a.ID]; ok {
					g.routerHost = rt.Name
					if g.routerHost == "" {
						g.routerHost = "router-" + rt.ID
					}
				}
			}
		}
		dc.vlans[r.ID] = g
	}
	findVLAN := func(vid string) *cleanVLANGroup {
		for _, dc := range dcs {
			if g := dc.vlans[vid]; g != nil && !g.invented {
				return g
			}
		}
		return nil
	}
	for _, r := range resources {
		if r.Kind != "vm" && r.Kind != "hardware" {
			continue
		}
		vlanIDs := append([]string{}, r.VLANIDs...)
		sort.Strings(vlanIDs)
		known := false
		previous := ""
		for _, vid := range vlanIDs {
			if vid == previous {
				continue
			}
			previous = vid
			// Inventory VLANs are global; join by ID even when VLAN.DataCenter differs from the workload.
			if g := findVLAN(vid); g != nil {
				known = true
				g.workloads = append(g.workloads, r)
			}
		}
		if !known {
			dc := ensureDC(r.DataCenter)
			key := "unknown"
			if dc.vlans[key] == nil {
				dc.vlans[key] = &cleanVLANGroup{
					vlan:     classic.Resource{Kind: "vlan", ID: "unknown", Name: "VLAN unknown", DataCenter: r.DataCenter},
					vlanKey:  key,
					invented: true,
				}
			}
			dc.vlans[key].workloads = append(dc.vlans[key].workloads, r)
		}
	}
	// Ensure DCs exist for non-VLAN resources that have a datacenter.
	for _, r := range resources {
		if r.Kind == "vlan" || r.Kind == "vm" || r.Kind == "hardware" {
			continue
		}
		if r.DataCenter != "" || dcs["unknown"] != nil || len(dcs) == 0 {
			ensureDC(r.DataCenter)
		}
	}
	if len(dcs) == 0 && len(resources) > 0 {
		ensureDC("unknown")
	}
	return dcs
}

func routersByDatacenter(dcs map[string]*cleanDCGroup, resources []classic.Resource) map[string][]classic.Resource {
	out := map[string][]classic.Resource{}
	for _, r := range resources {
		if r.Kind != "router" {
			continue
		}
		dcName := r.DataCenter
		if dcName == "" {
			dcName = "unknown"
		}
		if dcs[dcName] == nil {
			for name, dc := range dcs {
				for _, g := range dc.vlans {
					if routerConnectsVLAN(r, g) {
						out[name] = append(out[name], r)
					}
				}
			}
			if len(dcs) > 0 && len(out) == 0 {
				// Fallback: first DC so the router still appears.
				names := make([]string, 0, len(dcs))
				for name := range dcs {
					names = append(names, name)
				}
				sort.Strings(names)
				out[names[0]] = append(out[names[0]], r)
			}
			continue
		}
		out[dcName] = append(out[dcName], r)
	}
	for name := range out {
		sort.Slice(out[name], func(i, j int) bool {
			li, lj := classicRouterRole(out[name][i]) == "fcr", classicRouterRole(out[name][j]) == "fcr"
			if li != lj {
				return li
			}
			return routerHostname(out[name][i]) < routerHostname(out[name][j])
		})
	}
	return out
}

func gatewaysByDatacenter(dcs map[string]*cleanDCGroup, resources []classic.Resource) map[string][]classic.Resource {
	out := map[string][]classic.Resource{}
	for _, r := range resources {
		if r.Kind != "gateway" {
			continue
		}
		dc := r.DataCenter
		if dc == "" {
			dc = "unknown"
		}
		if dcs[dc] == nil && len(dcs) > 0 {
			names := make([]string, 0, len(dcs))
			for name := range dcs {
				names = append(names, name)
			}
			sort.Strings(names)
			dc = names[0]
		}
		if dcs[dc] != nil {
			out[dc] = append(out[dc], r)
		}
	}
	for name := range out {
		sort.Slice(out[name], func(i, j int) bool { return out[name][i].ID < out[name][j].ID })
	}
	return out
}

func lbsByDatacenter(dcs map[string]*cleanDCGroup, resources []classic.Resource) map[string][]classic.Resource {
	out := map[string][]classic.Resource{}
	for _, r := range resources {
		if r.Kind != "load_balancer" && r.Kind != "adc" {
			continue
		}
		dc := r.DataCenter
		if dc == "" {
			dc = "unknown"
		}
		if dcs[dc] == nil && len(dcs) > 0 {
			names := make([]string, 0, len(dcs))
			for name := range dcs {
				names = append(names, name)
			}
			sort.Strings(names)
			dc = names[0]
		}
		if dcs[dc] != nil {
			out[dc] = append(out[dc], r)
		}
	}
	return out
}

func extrasByDatacenter(dcs map[string]*cleanDCGroup, resources []classic.Resource) map[string][]classic.Resource {
	out := map[string][]classic.Resource{}
	for _, r := range resources {
		switch r.Kind {
		case "vlan", "vm", "hardware", "router", "gateway", "load_balancer", "adc":
			continue
		}
		dc := r.DataCenter
		if dc == "" {
			dc = "unknown"
		}
		if dcs[dc] == nil && len(dcs) > 0 {
			names := make([]string, 0, len(dcs))
			for name := range dcs {
				names = append(names, name)
			}
			sort.Strings(names)
			dc = names[0]
		}
		if dcs[dc] != nil {
			out[dc] = append(out[dc], r)
		}
	}
	for name := range out {
		sort.Slice(out[name], func(i, j int) bool {
			a, b := out[name][i], out[name][j]
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
			return a.ID < b.ID
		})
	}
	return out
}

func cleanVLANAssociated(group *cleanVLANGroup, gateways []classic.Resource) bool {
	for _, gw := range gateways {
		if gatewayAssociatesVLAN(gw, group) {
			return true
		}
	}
	return false
}

func cardSize(label string, baseWidth, iconBand int) (width, height int) {
	width = baseWidth
	if width < cleanCardMinW {
		width = cleanCardMinW
	}
	if width > cleanCardMaxW {
		width = cleanCardMaxW
	}
	label = softBreakLabel(label, max(12, (width-28)/7))
	tw, textH := labelSize(label, cleanBodyFont, width)
	if tw > width {
		width = min(cleanCardMaxW, tw)
	}
	if iconBand < 0 {
		iconBand = 0
	}
	height = iconBand + textH + cleanCardPadBottom
	if height < iconBand+36 {
		height = iconBand + 36
	}
	return width, height
}

func workloadPlateSize(label string) (plateW, plateH, textW, textH int) {
	maxTextW := cleanCardMaxW - 16
	label = softBreakLabel(label, max(12, (maxTextW-20)/7))
	textW, textH = labelSize(label, cleanBodyFont, maxTextW)
	if textW < 120 {
		textW = 120
	}
	plateW = max(cleanIconSize+2*cleanIconInset, textW+16)
	if plateW > cleanCardMaxW {
		plateW = cleanCardMaxW
		textW = plateW - 16
		_, textH = labelSize(label, cleanBodyFont, textW)
	}
	plateH = cleanIconInset + cleanIconSize + cleanTextPad + textH + cleanCardPadBottom
	return plateW, plateH, textW, textH
}

func diskPlateSize(label string) (plateW, plateH, textW, textH int) {
	maxTextW := 200
	label = softBreakLabel(label, max(12, (maxTextW-16)/6))
	textW, textH = labelSize(label, cleanMetaFont, maxTextW)
	if textW < cleanDiskMinW {
		textW = cleanDiskMinW
	}
	plateW = max(cleanIconSize+2*cleanIconInset, textW+12)
	plateH = cleanIconInset + cleanIconSize + cleanTextPad + textH + 8
	return plateW, plateH, textW, textH
}

func cleanVertex(id, parent, label string, x, y, w, h int, style string) cell {
	return cell{
		ID: id, Parent: parent, Value: label, Vertex: "1", Style: style,
		Geometry: &geometry{X: x, Y: y, Width: w, Height: h, As: "geometry"},
	}
}

func cleanCardIcon(cardID string, cardW, iconBand int, kind string) cell {
	image := icons.ForResource(kind)
	if image == "" {
		return cell{}
	}
	size := cleanIconSize
	if size > iconBand-2*cleanIconInset {
		size = iconBand - 2*cleanIconInset
	}
	if size < 16 {
		size = 16
	}
	x := (cardW - size) / 2
	y := cleanIconInset + max(0, (iconBand-2*cleanIconInset-size)/2)
	return cell{
		ID: cellID("icon", cardID), Parent: cardID, Vertex: "1",
		Style: "html=0;shape=image;aspect=fixed;imageAspect=0;image=" + image + ";connectable=0;",
		Geometry: &geometry{X: x, Y: y, Width: size, Height: size, As: "geometry"},
	}
}

func measureWorkloadSlot(server classic.Resource, viewKey string, viewCount int) cleanWorkloadSlot {
	label := cleanServerLabel(server)
	if viewCount > 1 {
		label += "\nSame resource • " + viewKey + " view"
	}
	label = softBreakLabel(label, max(12, (cleanCardMaxW-28)/7))
	vmW, vmH, textW, textH := workloadPlateSize(label)
	slot := cleanWorkloadSlot{
		server: server, label: label,
		vmW: vmW, vmH: vmH, textW: textW, textH: textH,
		slotW: vmW, slotH: vmH,
	}
	_, diskCount := storageInfo(server)
	if diskCount == 0 {
		return slot
	}
	disks := append([]classic.Disk{}, server.Disks...)
	sort.Slice(disks, func(i, j int) bool { return disks[i].ID < disks[j].ID })
	parts := make([]string, 0, len(disks))
	for _, disk := range disks {
		parts = append(parts, capacity(disk.CapacityGB)+" GB")
	}
	slot.diskLabel = softBreakLabel(fmt.Sprintf("Block Storage\n%d vol | %s", diskCount, strings.Join(parts, ", ")), 24)
	dw, dh, dtw, dth := diskPlateSize(slot.diskLabel)
	slot.diskW, slot.diskH, slot.diskTextW, slot.diskTextH = dw, dh, dtw, dth
	if vmW+cleanSlotGapX+dw <= cleanMaxSlotW {
		slot.diskBeside = true
		slot.slotW = vmW + cleanSlotGapX + dw
		slot.slotH = max(vmH, dh)
	} else {
		slot.slotW = max(vmW, dw)
		slot.slotH = vmH + cleanSlotGapY + dh
	}
	return slot
}

func measureVLANLayout(group *cleanVLANGroup, associated bool, viewCounts map[string]int, issues []cleanTopologyIssue) cleanVLANLayout {
	count := len(group.workloads)
	if count < 1 {
		count = 1
	}
	columns := min(2, count)
	if associated {
		columns = 1
	}
	slots := make([]cleanWorkloadSlot, 0, len(group.workloads))
	for _, server := range group.workloads {
		rk := sourcedesign.ResourceKey(server)
		viewKey := "primary"
		if !group.invented {
			viewKey = "vlan:" + group.vlan.ID
		}
		slots = append(slots, measureWorkloadSlot(server, viewKey, viewCounts[rk]))
	}
	title := softBreakLabel(cleanVLANLabel(group, associated, issues), 42)
	_, titleH := labelSize(title, 12, 360)
	headerH := max(cleanVLANHeaderMin, titleH+24)
	if len(slots) == 0 {
		return cleanVLANLayout{
			group: group, columns: 1, w: 280, h: headerH + 120, headerH: headerH,
			colWidths: []int{220}, rowHeights: []int{120},
		}
	}
	colWidths := make([]int, columns)
	rows := (len(slots) + columns - 1) / columns
	rowHeights := make([]int, rows)
	for i, slot := range slots {
		col, row := i%columns, i/columns
		if slot.slotW > colWidths[col] {
			colWidths[col] = slot.slotW
		}
		if slot.slotH > rowHeights[row] {
			rowHeights[row] = slot.slotH
		}
	}
	contentW := 0
	for i, cw := range colWidths {
		if i > 0 {
			contentW += cleanSlotGapX
		}
		contentW += cw
	}
	contentH := 0
	for i, rh := range rowHeights {
		if i > 0 {
			contentH += cleanSlotGapY
		}
		contentH += rh
	}
	titleW, _ := labelSize(title, 12, 480)
	w := max(280, cleanVLANPad*2+contentW, titleW+64)
	h := headerH + cleanVLANPad + contentH + cleanVLANPad
	if h < 200 {
		h = 200
	}
	return cleanVLANLayout{
		group: group, columns: columns, w: w, h: h, headerH: headerH,
		slots: slots, colWidths: colWidths, rowHeights: rowHeights,
	}
}

func drawCleanDatacenter(
	ctx context.Context,
	nextID func(string) string,
	layout *cleanDCLayout,
	routers []classic.Resource,
	issuesByVLAN map[string][]cleanTopologyIssue,
	rules classicArchitectureRules,
	topology sourcedesign.Topology,
	viewCounts map[string]int,
	endpoints map[string][]viewEndpoint,
	placed map[string]bool,
) ([]cell, error) {
	cells := []cell{}
	dcLabel := layout.name
	if layout.name == "unknown" {
		dcLabel = "Datacenter unknown"
	}
	cells = append(cells, cleanBox(nextID("dc"), dcLabel, layout.x, layout.y, layout.w, layout.h, "#F4F4F4", "#8D8D8D", true))

	vlanX := layout.x + 40 + cleanRouterLane
	for i := range layout.vlans {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		vlan := &layout.vlans[i]
		vlan.x = vlanX
		vlan.y = layout.y + (layout.h-vlan.h)/2
		associated := cleanVLANAssociated(vlan.group, layout.gateways)
		title := cleanVLANLabel(vlan.group, associated, issuesByVLAN[layout.name+"/"+vlan.key])
		vlan.boxID = nextID("vlan")
		fill, stroke := "#EDF5FF", "#0F62FE"
		if net := classicNetworkRole(vlan.group.network); net == "public" {
			fill, stroke = "#E5F6FF", "#1192e8"
		} else if net == "private" {
			fill, stroke = "#E8F5E9", "#198038"
		}
		c := cleanVLANBox(vlan.boxID, title, vlan.x, vlan.y, vlan.w, vlan.h, fill, stroke)
		if !vlan.group.invented {
			rk := sourcedesign.ResourceKey(vlan.group.vlan)
			c.ResourceKey, c.ViewKey, c.VLANID = rk, "primary", vlan.group.vlan.ID
			endpoints[rk] = append(endpoints[rk], viewEndpoint{page: "classic-source", id: vlan.boxID, view: sourcedesign.ResourceView{ResourceKey: rk, Key: "primary"}})
			placed[rk+"\x00primary"] = true
		}
		cells = append(cells, c)
		if !vlan.group.invented && icons.ForResource("vlan") != "" {
			iconY := 10
			if vlan.headerH > 0 {
				iconY = min(14, max(8, vlan.headerH/4))
			}
			cells = append(cells, resourceIcon(vlan.boxID, vlan.boxID, vlan.w-52, iconY, "vlan"))
		}
		workCells := placeCleanWorkloads(nextID, vlan, topology, endpoints, placed)
		cells = append(cells, workCells...)
		vlanX += vlan.w + cleanVLANGap
	}

	roleIndex := map[string]int{}
	for _, router := range routers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		role := classicRouterRole(router)
		index := roleIndex[role]
		roleIndex[role]++
		rk := sourcedesign.ResourceKey(router)
		label := cleanRouterLabel(router, rules)
		if viewCounts[rk] > 1 {
			label += "\nSame resource • primary view"
		}
		cw, ch := cardSize(label, cleanCardMinW, cleanIconBand)
		rx := layout.x + 48 + index*(cw+16)
		ry := layout.y + 72
		switch role {
		case "fcr":
			ry = layout.y + 72
		case "bcr":
			ry = layout.y + layout.h - ch - 36
		default:
			ry += index * (ch + 20)
		}
		cardID := nextID("rt")
		node := cleanVertex(cardID, "1", label, rx, ry, cw, ch, cleanCardStyle(router, topology, cleanIconBand))
		node.ResourceKey, node.ViewKey = rk, "primary"
		cells = append(cells, node)
		if icon := cleanCardIcon(cardID, cw, cleanIconBand, "router"); icon.ID != "" {
			cells = append(cells, icon)
		}
		endpoints[rk] = append(endpoints[rk], viewEndpoint{page: "classic-source", id: cardID, view: sourcedesign.ResourceView{ResourceKey: rk, Key: "primary"}})
		placed[rk+"\x00primary"] = true
	}

	extraX := vlanX + 28
	serviceY := layout.y + 96
	placeService := func(r classic.Resource, label string) {
		rk := sourcedesign.ResourceKey(r)
		if placed[rk+"\x00primary"] {
			return
		}
		if viewCounts[rk] > 1 {
			label += "\nSame resource • primary view"
		}
		cw, ch := cardSize(label, 200, cleanIconBand)
		cardID := nextID("svc")
		node := cleanVertex(cardID, "1", label, extraX, serviceY, cw, ch, cleanCardStyle(r, topology, cleanIconBand))
		node.ResourceKey, node.ViewKey = rk, "primary"
		cells = append(cells, node)
		if icon := cleanCardIcon(cardID, cw, cleanIconBand, r.Kind); icon.ID != "" {
			cells = append(cells, icon)
		}
		endpoints[rk] = append(endpoints[rk], viewEndpoint{page: "classic-source", id: cardID, view: sourcedesign.ResourceView{ResourceKey: rk, Key: "primary"}})
		placed[rk+"\x00primary"] = true
		serviceY += ch + cleanSlotGapY
	}
	for _, gateway := range layout.gateways {
		placeService(gateway, cleanGatewayLabel(gateway, rules))
	}
	for _, lb := range layout.lbs {
		placeService(lb, cleanLBLabel(lb))
	}
	for _, extra := range layout.extras {
		placeService(extra, cleanResourceLabel(extra, sourcedesign.ResourceView{ResourceKey: sourcedesign.ResourceKey(extra), Key: "primary"}, viewCounts[sourcedesign.ResourceKey(extra)]))
	}
	return cells, nil
}

func placeCleanWorkloads(
	nextID func(string) string,
	vlan *cleanVLANLayout,
	topology sourcedesign.Topology,
	endpoints map[string][]viewEndpoint,
	placed map[string]bool,
) []cell {
	cells := []cell{}
	headerH := vlan.headerH
	if headerH < cleanVLANHeaderMin {
		headerH = cleanVLANHeaderMin
	}
	for i, slot := range vlan.slots {
		server := slot.server
		rk := sourcedesign.ResourceKey(server)
		viewKey := "primary"
		if !vlan.group.invented {
			viewKey = "vlan:" + vlan.group.vlan.ID
		}
		placeKey := rk + "\x00" + viewKey
		if placed[placeKey] {
			continue
		}
		col, row := i%vlan.columns, i/vlan.columns
		relX := cleanVLANPad
		for c := 0; c < col; c++ {
			relX += vlan.colWidths[c] + cleanSlotGapX
		}
		relY := headerH
		for r := 0; r < row; r++ {
			relY += vlan.rowHeights[r] + cleanSlotGapY
		}
		parent := "1"
		absX, absY := vlan.x+relX, vlan.y+relY
		if !vlan.group.invented {
			parent = vlan.boxID
			absX, absY = relX, relY
		}
		serverID := nextID("vm")
		view := sourcedesign.ResourceView{ResourceKey: rk, Key: viewKey}
		if !vlan.group.invented {
			view.VLANID = vlan.group.vlan.ID
		}
		plateStyle := cleanWorkloadPlateStyle(server, topology)
		node := cleanVertex(serverID, parent, "", absX, absY, slot.vmW, slot.vmH, plateStyle)
		node.ResourceKey, node.ViewKey = rk, viewKey
		cells = append(cells, node)
		if icon := cleanCardIcon(serverID, slot.vmW, cleanIconInset+cleanIconSize+cleanIconInset, server.Kind); icon.ID != "" {
			cells = append(cells, icon)
		}
		textID := nextID("vmtxt")
		textY := cleanIconInset + cleanIconSize + cleanTextPad
		textStyle := fmt.Sprintf("html=0;text;strokeColor=none;fillColor=none;align=center;verticalAlign=top;whiteSpace=wrap;overflow=hidden;fontFamily=Helvetica;fontSize=%d;fontColor=#161616;", cleanBodyFont)
		cells = append(cells, cleanVertex(textID, serverID, slot.label, 8, textY, max(40, slot.vmW-16), slot.textH, textStyle))
		endpoints[rk] = append(endpoints[rk], viewEndpoint{page: "classic-source", id: serverID, view: view})
		placed[placeKey] = true

		if slot.diskLabel == "" {
			continue
		}
		diskID := nextID("disk")
		diskX, diskY := absX, absY
		if slot.diskBeside {
			diskX = absX + slot.vmW + cleanSlotGapX
			diskY = absY
		} else {
			diskY = absY + slot.vmH + cleanSlotGapY
		}
		diskPlate := "html=0;rounded=1;whiteSpace=wrap;overflow=hidden;verticalAlign=top;align=center;fontFamily=Helvetica;fontSize=10;fontColor=#161616;fillColor=#FFFFFF;strokeColor=#C6C6C6;"
		cells = append(cells, cleanVertex(diskID, parent, "", diskX, diskY, slot.diskW, slot.diskH, diskPlate))
		if icon := cleanCardIcon(diskID, slot.diskW, cleanIconInset+cleanIconSize+cleanIconInset, "storage"); icon.ID != "" {
			cells = append(cells, icon)
		}
		diskTextY := cleanIconInset + cleanIconSize + cleanTextPad
		diskTextStyle := fmt.Sprintf("html=0;text;strokeColor=none;fillColor=none;align=center;verticalAlign=top;whiteSpace=wrap;overflow=hidden;fontFamily=Helvetica;fontSize=%d;fontColor=#161616;", cleanMetaFont)
		cells = append(cells, cleanVertex(nextID("disktxt"), diskID, slot.diskLabel, 6, diskTextY, max(40, slot.diskW-12), slot.diskTextH, diskTextStyle))
	}
	return cells
}

func cleanVLANLabel(group *cleanVLANGroup, associated bool, issues []cleanTopologyIssue) string {
	title := "Classic VLAN"
	if n := vlanNumber(group.vlan); n > 0 {
		title += fmt.Sprintf(" %d", n)
	}
	if group.vlan.Name != "" {
		title += " — " + group.vlan.Name
	}
	if group.invented {
		title = "VLAN unknown"
	}
	detail := "Workload VLAN"
	switch classicNetworkRole(group.network) {
	case "public":
		detail = "Public workload VLAN"
	case "private":
		detail = "Private workload VLAN"
	}
	if associated {
		detail = "Associated workload VLAN"
	}
	lines := []string{title, detail}
	for _, issue := range issues {
		lines = append(lines, issue.RuleID+": "+issue.Message)
	}
	return strings.Join(lines, "\n")
}

func cleanServerLabel(r classic.Resource) string {
	name := r.Name
	if name == "" {
		name = strings.ToUpper(r.Kind) + " " + r.ID
	}
	vcpu := integer(r.CPU)
	memGB := "not discovered"
	if r.MemoryMB != nil {
		memGB = strconv.Itoa(max(1, *r.MemoryMB/1024))
	}
	lines := []string{name, vcpu + " vCPU | " + memGB + " GB"}
	if r.PrivateIP != "" {
		lines = append(lines, "Private: "+r.PrivateIP)
	}
	if r.PublicIP != "" {
		lines = append(lines, "Public: "+r.PublicIP)
	}
	return strings.Join(lines, "\n")
}

func cleanRouterLabel(router classic.Resource, rules classicArchitectureRules) string {
	name := routerHostname(router)
	if name == "" {
		name = "Classic Router"
	}
	role, path := "Classic Router", "Routing path"
	switch classicRouterRole(router) {
	case "fcr":
		role = rules.renderAs("FCR", "Front-end Customer Router") + " (FCR)"
		path = "Public path"
	case "bcr":
		role = rules.renderAs("BCR", "Back-end Customer Router") + " (BCR)"
		path = "Private path"
	}
	lines := []string{name, role, path}
	if router.ProviderManaged {
		lines = append(lines, "Provider-managed infrastructure")
	}
	return strings.Join(lines, "\n")
}

func cleanGatewayLabel(gateway classic.Resource, rules classicArchitectureRules) string {
	name := gateway.Name
	if name == "" {
		name = "Vyatta VRA"
	}
	lines := []string{name, rules.renderAs("VRA/Vyatta", "Gateway Appliance") + " (VRA)"}
	if gateway.PrivateIP != "" {
		lines = append(lines, "Private: "+gateway.PrivateIP)
	}
	return strings.Join(lines, "\n")
}

func cleanLBLabel(lb classic.Resource) string {
	name := lb.Name
	if name == "" {
		name = "Load balancer " + lb.ID
	}
	lines := []string{name, "Load balancer"}
	for _, member := range lb.BackendMembers {
		lines = append(lines, "Reported backend "+member.ID+": "+member.Address+" / "+unknown(member.Status))
	}
	return strings.Join(lines, "\n")
}

func cleanResourceLabel(r classic.Resource, view sourcedesign.ResourceView, viewCount int) string {
	label := resourceLabel(r)
	if r.Kind == "storage" && len(r.StorageVolumeIDs) > 0 {
		label += "\ncontainers retain observed LUN membership"
	}
	if viewCount > 1 {
		label += "\nSame resource • " + view.Key + " view"
	}
	return label
}

func cleanCardStyle(r classic.Resource, topology sourcedesign.Topology, iconBand int) string {
	base := fmt.Sprintf("html=0;rounded=1;whiteSpace=wrap;overflow=hidden;verticalAlign=top;align=center;fontFamily=Helvetica;fontSize=%d;fontColor=#161616;spacingLeft=10;spacingRight=10;spacingTop=%d;", cleanBodyFont, iconBand)
	fill, stroke := "#ffffff", "#c6c6c6"
	extra := ""
	if r.Origin == sourcedesign.OriginUSER {
		fill, stroke, extra = "#fff8e1", "#f1c21b", "strokeWidth=2;"
	} else if highlighted(topology, sourcedesign.ResourceKey(r)) {
		fill, stroke, extra = "#edf5ff", "#0f62fe", "strokeWidth=2;"
	}
	return base + fmt.Sprintf("fillColor=%s;strokeColor=%s;%s", fill, stroke, extra)
}

func cleanWorkloadPlateStyle(r classic.Resource, topology sourcedesign.Topology) string {
	fill, stroke := "#FFFFFF", "#C6C6C6"
	extra := "strokeWidth=1;"
	if r.Origin == sourcedesign.OriginUSER {
		fill, stroke, extra = "#FFF8E1", "#F1C21B", "strokeWidth=2;"
	} else if highlighted(topology, sourcedesign.ResourceKey(r)) {
		fill, stroke, extra = "#EDF5FF", "#0F62FE", "strokeWidth=2;"
	}
	return fmt.Sprintf("html=0;rounded=1;whiteSpace=wrap;overflow=hidden;verticalAlign=top;align=center;fontFamily=Helvetica;fontSize=%d;fontColor=#161616;fillColor=%s;strokeColor=%s;%s", cleanBodyFont, fill, stroke, extra)
}

type cleanEdgeAnchor struct {
	exitX, exitY, entryX, entryY string
}

func cleanEdgeAnchors(edge sourcedesign.Relationship, resources []classic.Resource) cleanEdgeAnchor {
	from := resourceByKey(resources, edge.From)
	to := resourceByKey(resources, edge.To)
	switch edge.Kind {
	case "primary_router", "attached_router":
		router := to
		if router.Kind != "router" {
			router = from
		}
		switch classicRouterRole(router) {
		case "fcr":
			if from.Kind == "router" {
				return cleanEdgeAnchor{exitX: "0.5", exitY: "1", entryX: "0.5", entryY: "0"}
			}
			return cleanEdgeAnchor{exitX: "0.5", exitY: "0", entryX: "0.5", entryY: "1"}
		case "bcr":
			if from.Kind == "router" {
				return cleanEdgeAnchor{exitX: "0.5", exitY: "0", entryX: "0.5", entryY: "1"}
			}
			return cleanEdgeAnchor{exitX: "0.5", exitY: "1", entryX: "0.5", entryY: "0"}
		}
	case "vlan_membership", "attached_gateway", "associated_vlan":
		if from.Kind == "gateway" || to.Kind == "gateway" {
			return cleanEdgeAnchor{exitX: "0", exitY: "0.5", entryX: "1", entryY: "0.5"}
		}
	}
	return cleanEdgeAnchor{}
}

func storageInfo(r classic.Resource) (totalGB int, count int) {
	for _, d := range r.Disks {
		count++
		if d.CapacityGB != nil {
			totalGB += int(*d.CapacityGB)
		}
	}
	return totalGB, count
}

func classicNetworkRole(networkSpace string) string {
	switch strings.ToUpper(strings.TrimSpace(networkSpace)) {
	case "PUBLIC":
		return "public"
	case "PRIVATE":
		return "private"
	default:
		return "unknown"
	}
}

func classicRouterRole(router classic.Resource) string {
	hostname := strings.ToLower(routerHostname(router))
	space := strings.ToUpper(strings.TrimSpace(router.Network))
	switch {
	case strings.HasPrefix(hostname, "fcr"), space == "PUBLIC":
		return "fcr"
	case strings.HasPrefix(hostname, "bcr"), space == "PRIVATE":
		return "bcr"
	default:
		return "unknown"
	}
}

func routerHostname(r classic.Resource) string {
	if r.Name != "" {
		return r.Name
	}
	return "router-" + r.ID
}

func routerConnectsVLAN(router classic.Resource, group *cleanVLANGroup) bool {
	if group == nil || group.invented {
		return false
	}
	if group.routerHost != "" && strings.EqualFold(group.routerHost, routerHostname(router)) {
		return true
	}
	for _, vid := range router.VLANIDs {
		if vid == group.vlan.ID {
			return true
		}
	}
	for _, a := range router.Attachments {
		if a.Kind == "vlan" && a.ID == group.vlan.ID {
			return true
		}
	}
	return false
}

func gatewayAssociatesVLAN(gateway classic.Resource, group *cleanVLANGroup) bool {
	if group == nil || group.invented {
		return false
	}
	for _, vid := range gateway.VLANIDs {
		if vid == group.vlan.ID {
			return true
		}
	}
	for _, a := range gateway.Attachments {
		if a.Kind == "vlan" && a.ID == group.vlan.ID {
			return true
		}
	}
	return false
}

func validateClassicTopology(dcs map[string]*cleanDCGroup, routersByDC map[string][]classic.Resource, rules classicArchitectureRules) []cleanTopologyIssue {
	issues := make([]cleanTopologyIssue, 0)
	for dcName, dc := range dcs {
		for vlanKey, group := range dc.vlans {
			if group.invented {
				if len(group.workloads) > 0 {
					issues = append(issues, cleanTopologyIssue{
						RuleID: rules.ruleID(3), Datacenter: dcName, VLANKey: vlanKey,
						Message: "VLAN membership was not discovered",
					})
				}
				continue
			}
			role := classicNetworkRole(group.network)
			expected, ruleNumber := "", 0
			switch role {
			case "public":
				expected, ruleNumber = "fcr", 1
			case "private":
				expected, ruleNumber = "bcr", 2
			default:
				continue
			}
			found := false
			for _, router := range routersByDC[dcName] {
				if classicRouterRole(router) == expected && routerConnectsVLAN(router, group) {
					found = true
					break
				}
			}
			if !found {
				issues = append(issues, cleanTopologyIssue{
					RuleID: rules.ruleID(ruleNumber), Datacenter: dcName, VLANKey: vlanKey,
					Message: strings.ToUpper(expected) + " relationship not discovered",
				})
			}
		}
	}
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Datacenter != issues[j].Datacenter {
			return issues[i].Datacenter < issues[j].Datacenter
		}
		return issues[i].VLANKey < issues[j].VLANKey
	})
	return issues
}

func vlanNumber(r classic.Resource) int {
	if r.VLANNumber != nil {
		return *r.VLANNumber
	}
	return 0
}

func cleanEdgePresentation(edge sourcedesign.Relationship, resources []classic.Resource) (label, color string) {
	label = "Observed " + strings.ReplaceAll(edge.Kind, "_", " ")
	color = "#6f6f6f"
	from := resourceByKey(resources, edge.From)
	to := resourceByKey(resources, edge.To)

	switch edge.Kind {
	case "primary_router", "attached_router":
		router := to
		if router.Kind != "router" {
			router = from
		}
		switch classicRouterRole(router) {
		case "fcr":
			return "Public routing", "#525252"
		case "bcr":
			return "Private routing", "#198038"
		}
		return label, "#525252"
	case "vlan_membership":
		if from.Kind == "gateway" || to.Kind == "gateway" {
			return "Associated VLAN", "#198038"
		}
		// Workloads already sit inside the VLAN box — keep the edge for coverage, hide the label.
		if from.Kind == "vm" || from.Kind == "hardware" || to.Kind == "vm" || to.Kind == "hardware" {
			return "", "#A8A8A8"
		}
	case "attached_gateway", "associated_vlan":
		return "Associated VLAN", "#198038"
	}
	return label, color
}

func cleanText(id, label string, x, y, w, h, fontSize int, bold bool) cell {
	fontStyle := 0
	if bold {
		fontStyle = 1
	}
	return cell{
		ID: id, Parent: "1", Value: label, Vertex: "1",
		Style: fmt.Sprintf("text;html=0;strokeColor=none;fillColor=none;align=left;verticalAlign=middle;whiteSpace=wrap;fontFamily=Helvetica;fontSize=%d;fontStyle=%d;fontColor=#161616;", fontSize, fontStyle),
		Geometry: &geometry{X: x, Y: y, Width: w, Height: h, As: "geometry"},
	}
}

func cleanRail(id, label string, x, y, w, h int, fill, stroke string) cell {
	return cell{
		ID: id, Parent: "1", Value: label, Vertex: "1",
		Style: fmt.Sprintf("rounded=1;whiteSpace=wrap;html=0;fillColor=%s;strokeColor=%s;strokeWidth=1.5;fontFamily=Helvetica;fontSize=13;fontStyle=1;fontColor=#161616;align=center;verticalAlign=middle;", fill, stroke),
		Geometry: &geometry{X: x, Y: y, Width: w, Height: h, As: "geometry"},
	}
}

func cleanBox(id, label string, x, y, w, h int, fill, stroke string, dashed bool) cell {
	dash := ""
	if dashed {
		dash = "dashed=1;dashPattern=6 4;"
	}
	return cell{
		ID: id, Parent: "1", Value: label, Vertex: "1",
		Style: fmt.Sprintf("rounded=1;whiteSpace=wrap;html=0;fillColor=%s;strokeColor=%s;strokeWidth=1.5;%sarcSize=8;fontFamily=Helvetica;fontSize=14;fontStyle=1;verticalAlign=top;align=left;spacingTop=12;spacingLeft=14;fontColor=#161616;", fill, stroke, dash),
		Geometry: &geometry{X: x, Y: y, Width: w, Height: h, As: "geometry"},
	}
}

func cleanVLANBox(id, label string, x, y, w, h int, fill, stroke string) cell {
	return cell{
		ID: id, Parent: "1", Value: label, Vertex: "1",
		Style: fmt.Sprintf("rounded=1;whiteSpace=wrap;html=0;fillColor=%s;strokeColor=%s;strokeWidth=1.8;fontFamily=Helvetica;fontSize=12;fontColor=#161616;align=left;verticalAlign=top;spacingTop=10;spacingLeft=12;", fill, stroke),
		Geometry: &geometry{X: x, Y: y, Width: w, Height: h, As: "geometry"},
	}
}

func cleanEdge(id, src, tgt, label, color string, width float64, arrow bool, kind string, anchor cleanEdgeAnchor) cell {
	endArrow, endFill := "none", "0"
	if arrow {
		endArrow, endFill = "block", "1"
	}
	style := fmt.Sprintf("html=0;edgeStyle=orthogonalEdgeStyle;rounded=1;orthogonalLoop=1;jettySize=24;startArrow=none;endArrow=%s;endFill=%s;strokeWidth=%.1f;strokeColor=%s;fontFamily=Helvetica;fontSize=10;labelBackgroundColor=#FFFFFF;jumpStyle=arc;jumpSize=8;", endArrow, endFill, width, color)
	if anchor.exitX != "" {
		style += fmt.Sprintf("exitX=%s;exitY=%s;entryX=%s;entryY=%s;", anchor.exitX, anchor.exitY, anchor.entryX, anchor.entryY)
	}
	return cell{
		ID: id, Parent: "1", Value: label, Edge: "1", Source: src, Target: tgt, Relationship: kind,
		Style: style,
		Geometry: &geometry{Relative: "1", As: "geometry"},
	}
}
