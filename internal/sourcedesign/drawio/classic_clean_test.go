package drawio

import (
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

func cleanFixtureTopology() sourcedesign.Topology {
	cpu, mem := 2, 4096
	cap := 100.0
	vlanNum := 89
	return sourcedesign.Topology{
		Resources: []classic.Resource{
			{Kind: "vm", ID: "111", AccountID: 77, Name: "app-a", DataCenter: "dal10", CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.11", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d1", CapacityGB: &cap, Type: "local"}}},
			{Kind: "vm", ID: "222", AccountID: 77, Name: "app-b", DataCenter: "dal10", CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.12", VLANIDs: []string{"2"}},
			{Kind: "vm", ID: "333", AccountID: 77, Name: "other-vm", DataCenter: "dal10", CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.13", VLANIDs: []string{"9"}},
			{Kind: "vlan", ID: "2", AccountID: 77, Name: "private-vlan", DataCenter: "dal10", Network: "PRIVATE", VLANNumber: &vlanNum,
				Attachments: []classic.ResourceReference{{Kind: "router", ID: "20", Relation: "primary_router"}}},
			{Kind: "vlan", ID: "9", AccountID: 77, Name: "other-vlan", DataCenter: "dal10", Network: "PRIVATE", VLANNumber: intPtr(99)},
			{Kind: "router", ID: "20", AccountID: 77, Name: "bcr01a.dal10", DataCenter: "dal10", Network: "PRIVATE", ProviderManaged: true},
			{Kind: "gateway", ID: "5", AccountID: 77, Name: "vra-dal10", DataCenter: "dal10", VLANIDs: []string{"2"}},
			{Kind: "subnet", ID: "31", AccountID: 77, CIDR: "10.10.1.0/24", VLANIDs: []string{"2"}, DataCenter: "dal10"},
			{Kind: "storage", ID: "nas-01", AccountID: 77, Name: "nas-01", DataCenter: "dal10", CapacityGB: &cap},
			{Kind: "managed_service", ID: "db", Name: "database", ManagedService: &classic.ManagedService{CloudAccountID: "acct", Region: "us-south", CRN: "crn", ServiceID: "databases", Type: "service_instance"}},
		},
		Relationships: []sourcedesign.Relationship{
			{From: "vm:111", To: "vlan:2", Kind: "vlan_membership"},
			{From: "vm:222", To: "vlan:2", Kind: "vlan_membership"},
			{From: "vm:333", To: "vlan:9", Kind: "vlan_membership"},
			{From: "subnet:31", To: "vlan:2", Kind: "vlan_membership"},
			{From: "gateway:5", To: "vlan:2", Kind: "vlan_membership"},
			{From: "vlan:2", To: "router:20", Kind: "primary_router"},
		},
		Categories: []classic.Category{
			{Kind: "vm", Count: 3, Complete: true},
			{Kind: "vlan", Count: 2, Complete: true},
			{Kind: "router", Count: 1, Complete: true},
			{Kind: "gateway", Count: 1, Complete: true},
			{Kind: "subnet", Count: 1, Complete: true},
			{Kind: "storage", Count: 1, Complete: true},
			{Kind: "managed_service", Count: 1, Complete: true},
		},
	}
}

func intPtr(v int) *int { return &v }

func TestCleanClassicRendersRailsFCRLabelsAndBlockStorage(t *testing.T) {
	topo := cleanFixtureTopology()
	art, err := NewRenderer().Render(context.Background(), topo)
	if err != nil {
		t.Fatal(err)
	}
	xml := art.XML
	if art.RendererVersion != "source-design-drawio-v11" {
		t.Fatalf("version %s", art.RendererVersion)
	}
	for _, want := range []string{
		"IBM Public Network / Internet",
		"IBM Private Network / Backbone",
		"Private routing",
		"Associated VLAN",
		"Block Storage",
		"100 GB",
		"bcr01a.dal10",
		"(BCR)",
		"vra-dal10",
		"Classic VLAN 89",
		"2 vCPU | 4 GB",
		`data-renderer-version="source-design-drawio-v11"`,
	} {
		if !strings.Contains(xml, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(xml, "html=1") {
		t.Fatal("clean layout must stay html=0 for artifact validation")
	}
	if strings.Contains(xml, "CPU:") || strings.Contains(xml, "Memory:") {
		t.Fatal("diagram labels should use compact vCPU|GB form, not CPU/Memory evidence lines")
	}
}

func TestCleanNeighborhoodFiltersUnselectedVMs(t *testing.T) {
	topo := cleanFixtureTopology()
	topo.SelectedVMIDs = []string{"111", "222"}
	topo.Highlighted = sourcedesign.HighlightKeys(classic.Inventory{Resources: topo.Resources}, topo.SelectedVMIDs)
	art, err := NewRenderer().Render(context.Background(), topo)
	if err != nil {
		t.Fatal(err)
	}
	xml := art.XML
	if !strings.Contains(xml, "app-a") || !strings.Contains(xml, "app-b") {
		t.Fatal("selected VMs missing from diagram")
	}
	if strings.Contains(xml, "other-vm") {
		t.Fatal("unselected VM should not appear when SelectedVMIDs is set")
	}
	if strings.Contains(xml, "other-vlan") || strings.Contains(xml, "Classic VLAN 99") {
		t.Fatal("unrelated VLAN should not appear in neighborhood diagram")
	}
	if !strings.Contains(xml, "vra-dal10") || !strings.Contains(xml, "bcr01a.dal10") {
		t.Fatal("neighborhood should keep associated gateway and DC router")
	}
}

func TestCleanCardsSizedForLabels(t *testing.T) {
	topo := cleanFixtureTopology()
	art, err := NewRenderer().Render(context.Background(), topo)
	if err != nil {
		t.Fatal(err)
	}
	type geo struct {
		Height int `xml:"height,attr"`
		Width  int `xml:"width,attr"`
		Y      int `xml:"y,attr"`
	}
	type mxCell struct {
		ID       string `xml:"id,attr"`
		Value    string `xml:"value,attr"`
		Resource string `xml:"data-resource-key,attr"`
		Vertex   string `xml:"vertex,attr"`
		Parent   string `xml:"parent,attr"`
		Style    string `xml:"style,attr"`
		Geometry *geo   `xml:"mxGeometry"`
	}
	var doc struct {
		Cells []mxCell `xml:"diagram>mxGraphModel>root>mxCell"`
	}
	if err := xml.Unmarshal([]byte(art.XML), &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]mxCell{}
	iconParents := map[string]bool{}
	for _, c := range doc.Cells {
		byID[c.ID] = c
		if strings.Contains(c.Style, "shape=image;") {
			iconParents[c.Parent] = true
		}
	}
	resourcePlates := 0
	for _, c := range doc.Cells {
		if c.Resource == "" || c.Vertex != "1" || c.Geometry == nil {
			continue
		}
		kind, _, _ := strings.Cut(c.Resource, ":")
		if kind == "managed_service" || kind == "vlan" {
			continue
		}
		resourcePlates++
		if !iconParents[c.ID] {
			t.Fatalf("resource plate %s missing inset icon child", c.Resource)
		}
		// Workload plates use empty value + child text; routers/gateways keep label on plate.
		if c.Value != "" {
			_, need := labelSize(c.Value, cleanBodyFont, max(80, c.Geometry.Width))
			cleanNeed := cleanIconBand + need + cleanCardPadBottom
			if c.Geometry.Height < cleanNeed {
				t.Fatalf("card %s height %d < required %d", c.Resource, c.Geometry.Height, cleanNeed)
			}
			continue
		}
		var textH, textBottom int
		for _, child := range doc.Cells {
			if child.Parent != c.ID || child.Geometry == nil || child.Value == "" {
				continue
			}
			if strings.Contains(child.Style, "shape=image;") {
				continue
			}
			_, need := labelSize(child.Value, cleanBodyFont, max(40, child.Geometry.Width))
			if child.Geometry.Height < need {
				t.Fatalf("text cell under %s height %d < labelSize %d", c.Resource, child.Geometry.Height, need)
			}
			textH = child.Geometry.Height
			textBottom = child.Geometry.Y + child.Geometry.Height
		}
		if textH == 0 {
			t.Fatalf("workload plate %s missing label text child", c.Resource)
		}
		if c.Geometry.Height < textBottom+4 {
			t.Fatalf("plate %s height %d does not cover text bottom %d", c.Resource, c.Geometry.Height, textBottom)
		}
	}
	if resourcePlates < 5 {
		t.Fatalf("expected classic resource plates, got %d", resourcePlates)
	}
	// Block Storage must include a storage icon child.
	foundDiskIcon := false
	for _, c := range doc.Cells {
		if !strings.Contains(c.Value, "Block Storage") {
			continue
		}
		parent := byID[c.Parent]
		if iconParents[parent.ID] || iconParents[c.ID] {
			foundDiskIcon = true
			break
		}
	}
	if !foundDiskIcon {
		t.Fatal("Block Storage label missing storage icon")
	}
}

func TestCleanClassicDoesNotInventGatewayLinks(t *testing.T) {
	topo := cleanFixtureTopology()
	// Gateway without VLAN association / membership.
	for i := range topo.Resources {
		if topo.Resources[i].Kind == "gateway" {
			topo.Resources[i].VLANIDs = nil
		}
	}
	filtered := topo.Relationships[:0]
	for _, rel := range topo.Relationships {
		if rel.From == "gateway:5" || rel.To == "gateway:5" {
			continue
		}
		filtered = append(filtered, rel)
	}
	topo.Relationships = filtered

	art, err := NewRenderer().Render(context.Background(), topo)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(art.XML, "Associated VLAN") {
		t.Fatal("invented Associated VLAN edge without gateway↔vlan evidence")
	}
	if !strings.Contains(art.XML, "vra-dal10") {
		t.Fatal("gateway card should still render when discovered")
	}
}

func TestCleanClassicPublicRoutingLabelForFCR(t *testing.T) {
	topo := cleanFixtureTopology()
	for i := range topo.Resources {
		if topo.Resources[i].Kind == "router" {
			topo.Resources[i].Name = "fcr01a.dal10"
			topo.Resources[i].Network = "PUBLIC"
		}
		if topo.Resources[i].Kind == "vlan" && topo.Resources[i].ID == "2" {
			topo.Resources[i].Network = "PUBLIC"
		}
	}
	art, err := NewRenderer().Render(context.Background(), topo)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(art.XML, "Public routing") || !strings.Contains(art.XML, "(FCR)") {
		t.Fatal("expected FCR public routing presentation")
	}
}

func TestCleanContainedVLANMembershipEdgesAreUnlabeled(t *testing.T) {
	topo := cleanFixtureTopology()
	art, err := NewRenderer().Render(context.Background(), topo)
	if err != nil {
		t.Fatal(err)
	}
	type mxCell struct {
		Edge         string `xml:"edge,attr"`
		Value        string `xml:"value,attr"`
		Style        string `xml:"style,attr"`
		Relationship string `xml:"data-relationship-kind,attr"`
		Source       string `xml:"source,attr"`
		Target       string `xml:"target,attr"`
		Resource     string `xml:"data-resource-key,attr"`
		ID           string `xml:"id,attr"`
	}
	var doc struct {
		Cells []mxCell `xml:"diagram>mxGraphModel>root>mxCell"`
	}
	if err := xml.Unmarshal([]byte(art.XML), &doc); err != nil {
		t.Fatal(err)
	}
	idToResource := map[string]string{}
	for _, c := range doc.Cells {
		if c.Resource != "" {
			idToResource[c.ID] = c.Resource
		}
	}
	found := false
	for _, c := range doc.Cells {
		if c.Edge != "1" || c.Relationship != "vlan_membership" {
			continue
		}
		from, to := idToResource[c.Source], idToResource[c.Target]
		if !((strings.HasPrefix(from, "vm:") || strings.HasPrefix(to, "vm:")) &&
			(strings.HasPrefix(from, "vlan:") || strings.HasPrefix(to, "vlan:"))) {
			continue
		}
		found = true
		if c.Value != "" {
			t.Fatalf("contained membership edge should be unlabeled, got %q", c.Value)
		}
		if !strings.Contains(c.Style, "endArrow=none") {
			t.Fatal("contained membership edge should not use block arrows")
		}
	}
	if !found {
		t.Fatal("expected contained vm↔vlan membership edge for artifact coverage")
	}
}

func TestDumpDemoFixture(t *testing.T) {
	if os.Getenv("DUMP_DEMO_FIXTURE") != "1" {
		t.Skip("set DUMP_DEMO_FIXTURE=1 to regenerate assets/source-design/demo.drawio")
	}
	topo := cleanFixtureTopology()
	topo.SelectedVMIDs = []string{"111", "222"}
	topo.Highlighted = []string{"vm:111", "vm:222", "vlan:2", "subnet:31", "storage:nas-01", "gateway:5", "router:20"}
	art, err := NewRenderer().Render(context.Background(), topo)
	if err != nil {
		t.Fatal(err)
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	out := filepath.Join(root, "assets", "source-design", "demo.drawio")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(art.XML), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s (%d bytes)", out, len(art.XML))
}
