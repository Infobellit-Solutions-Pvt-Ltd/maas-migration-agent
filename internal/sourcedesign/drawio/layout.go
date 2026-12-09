package drawio

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio/icons"
)

const (
	pageWidth  = 1640
	groupWidth = 1560
	nodeWidth  = 220
	iconSize   = 42
	plainStyle = "html=0;whiteSpace=wrap;align=left;verticalAlign=top;fontFamily=Helvetica;fontSize=11;fontColor=#161616;spacing=8;"
)

type placement struct {
	resource classic.Resource
	view     sourcedesign.ResourceView
}
type displaySection struct {
	key, label, network string
	resource            *classic.Resource
	items               []placement
}
type displayLocation struct {
	key, label string
	sections   map[string]*displaySection
}
type viewEndpoint struct {
	page, id string
	view     sourcedesign.ResourceView
}

func layout(ctx context.Context, topology sourcedesign.Topology) ([]page, error) {
	rules, err := loadEmbeddedClassicRules()
	if err != nil {
		return nil, err
	}
	classicPage, err := buildCleanClassicPage(ctx, topology, rules)
	if err != nil {
		return nil, err
	}

	views, err := sourcedesign.ResourceViews(ctx, topology)
	if err != nil {
		return nil, err
	}
	known := map[string]classic.Resource{}
	for _, r := range topology.Resources {
		known[sourcedesign.ResourceKey(r)] = r
	}
	// Managed-services page keeps the prior section layout.
	locations := map[string]*displayLocation{}
	endpoints := map[string][]viewEndpoint{}
	for _, view := range views {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := known[view.ResourceKey]
		if r.ManagedService == nil {
			continue
		}
		locationKey := r.ManagedService.CloudAccountID + "\x00" + r.ManagedService.Region
		locationLabel := "Cloud account: " + r.ManagedService.CloudAccountID + "  •  IBM Cloud region: " + unknown(r.ManagedService.Region)
		location := locations[locationKey]
		if location == nil {
			location = &displayLocation{key: locationKey, label: locationLabel, sections: map[string]*displaySection{}}
			locations[locationKey] = location
		}
		sectionKey := displayGroup(r, view)
		section := location.sections[sectionKey]
		if section == nil {
			section = &displaySection{key: sectionKey, label: sectionLabel(sectionKey), items: []placement{}}
			location.sections[sectionKey] = section
		}
		section.items = append(section.items, placement{resource: r, view: view})
	}
	managedPage := page{ID: "managed-services", Name: "Managed Services"}
	model, err := layoutPage(ctx, managedPage, locations, topology, views, endpoints)
	if err != nil {
		return nil, err
	}
	managedPage.Graph = model
	for _, edge := range topology.Relationships {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(edge.From, "managed_service:") && !strings.HasPrefix(edge.To, "managed_service:") {
			continue
		}
		source, target := selectEndpoint(endpoints[edge.From], edge.To), selectEndpoint(endpoints[edge.To], edge.From)
		if source.id == "" || target.id == "" || source.page != "managed-services" || target.page != "managed-services" {
			continue
		}
		key := edge.From + "\x00" + edge.To + "\x00" + edge.Kind
		managedPage.Graph.Cells = append(managedPage.Graph.Cells, cell{
			ID: cellID("edge", source.page+key), Parent: "1", Edge: "1", Source: source.id, Target: target.id,
			Relationship: edge.Kind, Value: "Observed " + strings.ReplaceAll(edge.Kind, "_", " "),
			Style: "html=0;endArrow=none;edgeStyle=orthogonalEdgeStyle;rounded=1;jettySize=24;fontSize=9;labelBackgroundColor=#ffffff;strokeWidth=1.5;strokeColor=#6f6f6f;",
			Geometry: &geometry{Relative: "1", As: "geometry"},
		})
	}
	return []page{classicPage, managedPage}, nil
}

func layoutPage(ctx context.Context, p page, locations map[string]*displayLocation, topology sourcedesign.Topology, views []sourcedesign.ResourceView, endpoints map[string][]viewEndpoint) (graph, error) {
	canvasWidth := pageWidth
	if p.ID == "classic-source" {
		canvasWidth = max(pageWidth, 80+len(locations)*(groupWidth+36)-36)
	}
	cells := []cell{{ID: "0"}, {ID: "1", Parent: "0"}}
	title := "IBM Cloud Classic — Source Network Architecture"
	if p.ID == "managed-services" {
		title = "IBM Cloud — Managed Services"
	}
	cells = append(cells, vertex("title", "1", title, 40, 20, canvasWidth-80, 36, "fontSize=24;fontStyle=1;fillColor=none;strokeColor=none;"))
	note := evidence.Label(topology.Review) + "\nGroups show placement; links show observed membership, not verified traffic."
	cells = append(cells, vertex("draft", "1", note, 40, 62, canvasWidth-80, 54, "fillColor=#fff4d9;strokeColor=#c9a34a;rounded=1;"))
	y := 140
	if p.ID == "classic-source" {
		bandWidth := (canvasWidth - 100) / 2
		cells = append(cells, vertex("public-context", "1", "IBM Public Network / Internet — context", 40, y, bandWidth, 42, "rounded=1;fillColor=#e5f6ff;strokeColor=#1192e8;fontStyle=1;align=center;"), vertex("private-context", "1", "IBM Private Network / Backbone — context", 60+bandWidth, y, bandWidth, 42, "rounded=1;fillColor=#e8f5e9;strokeColor=#198038;fontStyle=1;align=center;"))
		y += 68
	}
	keys := []string{}
	for key := range locations {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	viewCounts := map[string]int{}
	for _, view := range views {
		viewCounts[view.ResourceKey]++
	}
	maxHeight := y
	for locationIndexInPage, key := range keys {
		if err := ctx.Err(); err != nil {
			return graph{}, err
		}
		location := locations[key]
		locationID := cellID("location", p.ID+"\x00"+key)
		locationIndex := len(cells)
		locationX := 40
		if p.ID == "classic-source" {
			locationX += locationIndexInPage * (groupWidth + 36)
		}
		cells = append(cells, vertex(locationID, "1", location.label, locationX, y, groupWidth, 0, "rounded=1;fillColor=#f4f4f4;strokeColor=#8d8d8d;dashed=1;fontSize=15;fontStyle=1;"))
		sections := []*displaySection{}
		for _, section := range location.sections {
			sections = append(sections, section)
		}
		sort.Slice(sections, func(i, j int) bool { a, b := sections[i], sections[j]; return sectionOrder(a) < sectionOrder(b) })
		rowY, rowHeight, column := 52, 0, 0
		for _, section := range sections {
			if err := ctx.Err(); err != nil {
				return graph{}, err
			}
			wide := !strings.HasPrefix(section.key, "vlan:") && section.key != "unknown-workloads"
			if wide && column != 0 {
				rowY += rowHeight + 24
				column = 0
				rowHeight = 0
			}
			width, x := 740, 20+column*760
			if wide {
				width = 1520
				x = 20
			}
			sectionID := cellID("section", locationID+"\x00"+section.key)
			fill, stroke := vlanColors(section.network)
			if !strings.HasPrefix(section.key, "vlan:") {
				fill, stroke = "#ffffff", "#c6c6c6"
			}
			header := max(50, labelHeight(section.label)+8)
			sectionIndex := len(cells)
			group := vertex(sectionID, locationID, section.label, x, rowY, width, 0, "rounded=1;fillColor="+fill+";strokeColor="+stroke+";fontStyle=1;")
			if strings.HasPrefix(section.key, "vlan:") {
				group.VLANID = strings.TrimPrefix(section.key, "vlan:")
			}
			if section.resource != nil {
				resourceKey := sourcedesign.ResourceKey(*section.resource)
				group.ResourceKey, group.ViewKey = resourceKey, "primary"
				endpoints[resourceKey] = append(endpoints[resourceKey], viewEndpoint{page: p.ID, id: group.ID, view: sourcedesign.ResourceView{ResourceKey: resourceKey, Key: "primary"}})
			}
			cells = append(cells, group)
			if section.resource != nil {
				cells = append(cells, resourceIcon(sectionID, sectionID, width-52, 10, "vlan"))
			}
			columns := (width - 20) / (nodeWidth + 20)
			cardY, cardHeight := header, 0
			for i, item := range section.items {
				if err := ctx.Err(); err != nil {
					return graph{}, err
				}
				if i > 0 && i%columns == 0 {
					cardY += cardHeight + 20
					cardHeight = 0
				}
				label := resourceLabel(item.resource)
				if viewCounts[item.view.ResourceKey] > 1 {
					label += "\nSame resource • " + item.view.Key + " view"
				}
				height := labelHeight(label) + 60
				id := cellID("resource", p.ID+"\x00"+item.view.ResourceKey+"\x00"+item.view.Key)
				style := "rounded=1;fillColor=#ffffff;strokeColor=#c6c6c6;spacingTop=60;align=center;"
				if item.resource.Origin == sourcedesign.OriginUSER {
					style = "rounded=1;fillColor=#fff8e1;strokeColor=#f1c21b;strokeWidth=2;spacingTop=60;align=center;"
					label = "[USER] " + label
				} else if highlighted(topology, item.view.ResourceKey) {
					style = "rounded=1;fillColor=#edf5ff;strokeColor=#0f62fe;strokeWidth=2;spacingTop=60;align=center;"
				}
				node := vertex(id, sectionID, label, 20+(i%columns)*(nodeWidth+20), cardY, nodeWidth, height, style)
				node.ResourceKey, node.ViewKey = item.view.ResourceKey, item.view.Key
				cells = append(cells, node, resourceIcon(id, id, (nodeWidth-iconSize)/2, 10, item.resource.Kind))
				endpoints[item.view.ResourceKey] = append(endpoints[item.view.ResourceKey], viewEndpoint{page: p.ID, id: id, view: item.view})
				cardHeight = max(cardHeight, height)
			}
			height := cardY + cardHeight + 20
			cells[sectionIndex].Geometry.Height = height
			rowHeight = max(rowHeight, height)
			if wide || column == 1 {
				rowY += rowHeight + 24
				column = 0
				rowHeight = 0
			} else {
				column++
			}
		}
		if column != 0 {
			rowY += rowHeight + 24
		}
		cells[locationIndex].Geometry.Height = rowY
		maxHeight = max(maxHeight, y+rowY+36)
		if p.ID != "classic-source" {
			y += rowY + 36
		}
	}
	if len(keys) == 0 {
		label := "No Classic resources in this snapshot"
		if p.ID == "managed-services" {
			label = "Managed-service inventory unavailable"
			for _, c := range topology.Categories {
				if c.Kind == "managed_service" && c.Complete && c.Count == 0 {
					label = "No visible managed service instances returned"
				}
			}
		}
		cells = append(cells, vertex("empty", "1", label, 40, y, groupWidth, 50, "strokeColor=none;fillColor=none;"))
		y += 70
	}
	return graph{Width: canvasWidth, Height: max(800, max(maxHeight, y)+40), Cells: cells}, nil
}

func resourceIcon(id, parent string, x, y int, kind string) cell {
	return vertex(cellID("icon", id), parent, "", x, y, iconSize, iconSize, "shape=image;aspect=fixed;imageAspect=0;image="+icons.ForResource(kind)+";connectable=0;")
}

func selectEndpoint(endpoints []viewEndpoint, other string) viewEndpoint {
	for _, endpoint := range endpoints {
		if endpoint.view.VLANID != "" && other == "vlan:"+endpoint.view.VLANID {
			return endpoint
		}
	}
	if len(endpoints) > 0 {
		first := endpoints[0]
		for _, endpoint := range endpoints[1:] {
			if endpoint.view.Key < first.view.Key {
				first = endpoint
			}
		}
		return first
	}
	return viewEndpoint{}
}

func displayGroup(r classic.Resource, view sourcedesign.ResourceView) string {
	if r.Kind == "vlan" {
		return "vlan:" + r.ID
	}
	if view.VLANID != "" {
		return "vlan:" + view.VLANID
	}
	switch r.Kind {
	case "vm", "hardware":
		return "unknown-workloads"
	case "storage":
		return "storage"
	case "managed_service":
		return "managed"
	default:
		return "network-services"
	}
}

func sectionLabel(key string) string {
	switch key {
	case "network-services":
		return "Observed routers, gateways and network services"
	case "storage":
		return "Storage — attachment not discovered; containers retain observed LUN membership"
	case "managed":
		return "Managed services — attachments not inspected"
	default:
		return "VLAN unknown"
	}
}

func sectionOrder(s *displaySection) string {
	switch s.key {
	case "network-services", "managed":
		return "0" + s.key
	case "unknown-workloads":
		return "4"
	case "storage":
		return "5"
	}
	rank := "3"
	switch strings.ToUpper(s.network) {
	case "PUBLIC":
		rank = "1"
	case "PRIVATE":
		rank = "2"
	}
	return rank + s.key
}

func vlanColors(network string) (string, string) {
	switch strings.ToUpper(network) {
	case "PUBLIC":
		return "#e5f6ff", "#1192e8"
	case "PRIVATE":
		return "#e8f5e9", "#198038"
	default:
		return "#edf5ff", "#8d8d8d"
	}
}

func highlighted(topology sourcedesign.Topology, resourceKey string) bool {
	for _, k := range topology.Highlighted {
		if k == resourceKey {
			return true
		}
	}
	return false
}
func resourceLabel(r classic.Resource) string {
	lines := []string{strings.ToUpper(r.Kind) + ": " + unknown(r.Name), "ID: " + r.ID}
	if m := r.ManagedService; m != nil {
		return strings.Join(append(lines, "Service: "+m.ServiceID, "State: "+unknown(m.State)), "\n")
	}
	if r.Kind == "vm" || r.Kind == "hardware" {
		lines = append(lines, "CPU: "+integer(r.CPU)+" • Memory: "+integer(r.MemoryMB)+" MiB")
	}
	if r.ProviderManaged {
		lines = append(lines, "Provider-managed infrastructure")
	}
	if r.Endpoint != "" {
		lines = append(lines, "Endpoint: "+r.Endpoint)
	}
	if r.Status != "" {
		lines = append(lines, "Status: "+r.Status)
	}
	for _, member := range r.BackendMembers {
		lines = append(lines, "Reported backend "+member.ID+": "+member.Address+" / "+unknown(member.Status))
	}
	if r.PrivateIP != "" {
		lines = append(lines, "Private IP: "+r.PrivateIP)
	}
	if r.PublicIP != "" {
		lines = append(lines, "Public IP: "+r.PublicIP)
	}
	if r.Network != "" {
		lines = append(lines, "Network: "+r.Network)
	}
	if r.StorageType != "" {
		lines = append(lines, "Storage type: "+r.StorageType)
	}
	if r.Kind == "storage" || r.CapacityGB != nil {
		lines = append(lines, "Capacity: "+capacity(r.CapacityGB)+" GB")
	}
	if len(r.StorageVolumeIDs) > 0 {
		lines = append(lines, "Observed LUN IDs: "+strings.Join(r.StorageVolumeIDs, ", "))
	}
	for _, observation := range r.PlacementEvidence {
		source := observation.Source
		if observation.ResourceID != "" {
			source += " (" + observation.ResourceID + ")"
		}
		lines = append(lines, "Placement evidence: "+source+" / "+observation.DataCenter)
	}
	if len(r.Disks) > 0 {
		disks := append([]classic.Disk{}, r.Disks...)
		sort.Slice(disks, func(i, j int) bool { return disks[i].ID < disks[j].ID })
		capacities := []string{}
		for _, disk := range disks {
			capacities = append(capacities, capacity(disk.CapacityGB)+" GB")
		}
		lines = append(lines, "Observed disks ("+strconv.Itoa(len(disks))+"): "+strings.Join(capacities, ", "))
	}
	return strings.Join(lines, "\n")
}

func vertex(id, parent, label string, x, y, width, height int, style string) cell {
	return cell{ID: id, Parent: parent, Value: label, Vertex: "1", Style: plainStyle + style, Geometry: &geometry{X: x, Y: y, Width: width, Height: height, As: "geometry"}}
}

func labelHeight(label string) int {
	_, h := labelSize(label, 11, 220)
	return h
}

// labelSize estimates wrapped text dimensions for html=0 Helvetica at fontSize.
// maxWidth is the text cell width in px; wrapping uses the same budget as card packing.
func labelSize(label string, fontSize, maxWidth int) (width, height int) {
	if fontSize < 8 {
		fontSize = 8
	}
	charW := max(5, (fontSize*7)/11)
	padX := 20
	if maxWidth < padX+charW {
		maxWidth = padX + charW*8
	}
	cols := max(8, (maxWidth-padX)/charW)
	rows := 0
	maxLine := 0
	for _, line := range strings.Split(label, "\n") {
		n := utf8.RuneCountInString(line)
		if n > maxLine {
			maxLine = n
		}
		rows += max(1, (n+cols-1)/cols)
	}
	if rows == 0 {
		rows = 1
	}
	lineH := max(14, fontSize+4)
	height = 10 + rows*lineH
	width = min(maxWidth, maxLine*charW+padX)
	if width < 80 {
		width = 80
	}
	return width, height
}

// softBreakLabel inserts newlines so unbreakable tokens fit within maxChars per line.
func softBreakLabel(label string, maxChars int) string {
	if maxChars < 8 {
		maxChars = 8
	}
	var out []string
	for _, line := range strings.Split(label, "\n") {
		runes := []rune(line)
		if len(runes) <= maxChars {
			out = append(out, line)
			continue
		}
		for len(runes) > maxChars {
			out = append(out, string(runes[:maxChars]))
			runes = runes[maxChars:]
		}
		if len(runes) > 0 {
			out = append(out, string(runes))
		}
	}
	return strings.Join(out, "\n")
}

func unknown(value string) string {
	if value == "" {
		return "not discovered"
	}
	return value
}

func integer(value *int) string {
	if value == nil {
		return "not discovered"
	}
	return strconv.Itoa(*value)
}

func capacity(value *float64) string {
	if value == nil {
		return "not discovered"
	}
	return strconv.FormatFloat(*value, 'g', -1, 64)
}

func vlanLabel(r classic.Resource) string {
	title := "Classic VLAN"
	if r.VLANNumber != nil {
		title += " " + strconv.Itoa(*r.VLANNumber)
	}
	return title + " — " + unknown(r.Name) + "\nID: " + r.ID + " • " + unknown(r.Network)
}
