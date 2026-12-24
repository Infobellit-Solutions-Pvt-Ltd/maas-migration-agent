package hyperv

import (
	"fmt"
	"html"
	"strings"
)

func renderDiagrams(alt Alternative, topo Topology) (string, string) {
	return renderSVG(alt, topo), renderDrawio(alt, topo)
}

func renderSVG(alt Alternative, topo Topology) string {
	h := 280 + len(topo.Nodes)*90 + len(topo.Switches)*28
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="960" height="%d" viewBox="0 0 960 %d">`, h, h)
	fmt.Fprintf(&b, `<rect width="960" height="%d" fill="#fff"/>`, h)
	fmt.Fprintf(&b, `<text x="24" y="28" font-family="sans-serif" font-size="16" font-weight="700">Hyper-V Target Design · %s</text>`, html.EscapeString(alt.ID))
	fmt.Fprintf(&b, `<text x="24" y="50" font-family="sans-serif" font-size="12">Cluster %s · storage %s · failover %s</text>`, html.EscapeString(topo.ClusterName), html.EscapeString(alt.StorageArchitecture), passFail(alt.Failover.Passed))
	y := 72
	fmt.Fprintf(&b, `<rect x="24" y="%d" width="900" height="44" fill="#e8f4ea" stroke="#198038"/>`, y)
	fmt.Fprintf(&b, `<text x="40" y="%d" font-family="sans-serif" font-size="13">Storage %s · %.0f GB capacity · %.0f GB free</text>`, y+28, html.EscapeString(topo.Storage.Architecture), topo.Storage.CapacityGB, topo.Storage.FreeGB)
	y += 56
	for _, n := range topo.Nodes {
		fmt.Fprintf(&b, `<rect x="24" y="%d" width="900" height="78" fill="#f4f4f4" stroke="#0f62fe"/>`, y)
		fmt.Fprintf(&b, `<text x="40" y="%d" font-family="sans-serif" font-size="13">Node %s · %d LP · %d MiB</text>`, y+22, html.EscapeString(n.ID), n.LogicalProcessors, n.MemoryMiB)
		x := 40
		for _, p := range alt.Placement {
			if p.NodeID != n.ID {
				continue
			}
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="sans-serif" font-size="12">VM %s · %d vCPU · %d MiB</text>`, x, y+48, html.EscapeString(p.ResourceID), p.VCPUs, p.MemoryMiB)
			x += 220
		}
		y += 90
	}
	for _, sw := range topo.Switches {
		label := sw.Name
		if label == "" {
			label = sw.ID
		}
		if sw.VLANID != nil {
			fmt.Fprintf(&b, `<text x="40" y="%d" font-family="sans-serif" font-size="12">Switch %s · VLAN %d</text>`, y+16, html.EscapeString(label), *sw.VLANID)
		} else {
			fmt.Fprintf(&b, `<text x="40" y="%d" font-family="sans-serif" font-size="12">Switch %s</text>`, y+16, html.EscapeString(label))
		}
		y += 28
	}
	fmt.Fprintf(&b, `<text x="24" y="%d" font-family="sans-serif" font-size="11">Proposed architecture — resources not yet created.</text>`, y+16)
	b.WriteString(`</svg>`)
	return b.String()
}

func renderDrawio(alt Alternative, topo Topology) string {
	var b strings.Builder
	b.WriteString(`<mxfile host="maas-target-design" agent="target-design-agent" version="1.0"><diagram id="` + html.EscapeString(alt.ID) + `" name="` + html.EscapeString(alt.ID) + `"><mxGraphModel><root>`)
	b.WriteString(`<mxCell id="0"/><mxCell id="1" parent="0"/>`)
	fmt.Fprintf(&b, `<mxCell id="title" value="%s" style="text;html=1;fontStyle=1;" vertex="1" parent="1"><mxGeometry x="20" y="10" width="600" height="24" as="geometry"/></mxCell>`, html.EscapeString("Hyper-V · "+alt.ID+" · "+topo.ClusterName))
	y := 50
	fmt.Fprintf(&b, `<mxCell id="storage" value="%s" style="rounded=0;whiteSpace=wrap;html=1;align=left;spacingLeft=8;fillColor=#e8f4ea;" vertex="1" parent="1"><mxGeometry x="20" y="%d" width="700" height="40" as="geometry"/></mxCell>`, html.EscapeString(fmt.Sprintf("Storage %s · %.0f GB", topo.Storage.Architecture, topo.Storage.CapacityGB)), y)
	y += 52
	for i, n := range topo.Nodes {
		id := fmt.Sprintf("node-%d", i)
		fmt.Fprintf(&b, `<mxCell id="%s" value="%s" style="rounded=0;whiteSpace=wrap;html=1;align=left;spacingLeft=8;" vertex="1" parent="1"><mxGeometry x="20" y="%d" width="700" height="70" as="geometry"/></mxCell>`, id, html.EscapeString("Node "+n.ID), y)
		x := 40
		vi := 0
		for _, p := range alt.Placement {
			if p.NodeID != n.ID {
				continue
			}
			fmt.Fprintf(&b, `<mxCell id="%s-vm-%d" value="%s" style="rounded=1;whiteSpace=wrap;html=1;" vertex="1" parent="%s"><mxGeometry x="%d" y="28" width="140" height="32" as="geometry"/></mxCell>`, id, vi, html.EscapeString(p.ResourceID), id, x)
			x += 150
			vi++
		}
		y += 86
	}
	for i, sw := range topo.Switches {
		label := sw.Name
		if label == "" {
			label = sw.ID
		}
		fmt.Fprintf(&b, `<mxCell id="sw-%d" value="%s" style="rounded=1;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="20" y="%d" width="220" height="32" as="geometry"/></mxCell>`, i, html.EscapeString("Switch "+label), y)
		y += 40
	}
	b.WriteString(`</root></mxGraphModel></diagram></mxfile>`)
	return b.String()
}

func passFail(ok bool) string {
	if ok {
		return "pass"
	}
	return "fail"
}
