package targetdesign

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
)

// renderDrawio builds a Tasks-topology mxfile: Public network + IBM Cloud nesting,
// dashed security groups, ACL/PGW/FIP distinctions by option.
func renderDrawio(ctx context.Context, option DesignSpec, icons map[string][]byte, remaining int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(option.Subnets) > 0 {
		return renderMultiSubnetDrawio(ctx, option, remaining)
	}
	n := len(option.Workloads)
	if n == 0 {
		n = 1
	}
	sgW, sgH, sgGap := 260, 150, 24
	subnetInnerW := max(780, n*(sgW+sgGap)+40)
	subnetH := 70 + sgH + 40
	zoneH := subnetH + 120
	vpcH := zoneH + 100
	regionH := vpcH + 90
	cloudH := regionH + 80
	pageW := 190 + 40 + subnetInnerW + 80
	pageH := max(cloudH+60, 720)

	var b strings.Builder
	fmt.Fprintf(&b, `<mxfile host="maas-target-design" agent="target-design-agent" version="1.0"><diagram id="%s" name="%s"><mxGraphModel dx="%d" dy="%d" grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="1" pageScale="1" pageWidth="%d" pageHeight="%d"><root>`,
		html.EscapeString(option.ID), html.EscapeString(option.ID), pageW, pageH, pageW, pageH)
	b.WriteString(`<mxCell id="0"/><mxCell id="1" parent="0"/>`)

	writeVertex := func(id, value, style, parent string, x, y, w, h int) {
		fmt.Fprintf(&b, `<mxCell id="%s" value="%s" style="%s" vertex="1" parent="%s"><mxGeometry x="%d" y="%d" width="%d" height="%d" as="geometry"/></mxCell>`,
			html.EscapeString(id), value, style, html.EscapeString(parent), x, y, w, h)
	}
	writeEdge := func(id, value, style, parent, source, target string) {
		fmt.Fprintf(&b, `<mxCell id="%s" value="%s" style="%s" edge="1" parent="%s" source="%s" target="%s"><mxGeometry relative="1" as="geometry"/></mxCell>`,
			html.EscapeString(id), html.EscapeString(value), style, html.EscapeString(parent), html.EscapeString(source), html.EscapeString(target))
	}
	iconURI := func(role string) string {
		data := icons[role]
		if len(data) == 0 {
			return ""
		}
		// Avoid ';' in data URIs — Draw.io treats them as style delimiters.
		return "data:image/svg+xml," + url.PathEscape(string(data))
	}
	writeIcon := func(id, role, parent string, x, y, size int) {
		uri := iconURI(role)
		if uri == "" {
			return
		}
		style := "shape=image;html=1;imageAspect=0;aspect=fixed;image=" + uri
		writeVertex(id, "", style, parent, x, y, size, size)
	}
	ibmBox := func(boxType, stroke, fill string, width int) string {
		return fmt.Sprintf("shape=mxgraph.ibm.box;prType=%s;fontStyle=1;align=left;spacingLeft=36;spacingTop=4;html=1;whiteSpace=wrap;strokeColor=%s;strokeWidth=%d;fillColor=%s;rounded=0;container=1;collapsible=0;expand=0;recursiveResize=0;",
			boxType, stroke, width, fill)
	}

	title := fmt.Sprintf("TARGET DESIGN · %s", html.EscapeString(option.ID))
	writeVertex("title", title, "text;html=1;strokeColor=none;fillColor=none;align=left;fontStyle=1;fontSize=14;", "1", 20, 8, 600, 24)

	// Public network rail
	writeVertex("public-network", "Public network", "swimlane;html=1;rounded=0;strokeColor=#0f62fe;strokeWidth=2;fillColor=#ffffff;fontStyle=1;align=left;fontSize=13;", "1", 20, 40, 160, cloudH)
	writeVertex("client", "Client", "ellipse;html=1;strokeColor=#161616;fillColor=#161616;fontColor=#ffffff;fontStyle=1;fontSize=11;", "public-network", 42, 180, 70, 70)
	writeIcon("internet-icon", "internet", "public-network", 55, 290, 40)
	writeVertex("internet", "Internet", "rounded=1;html=1;strokeColor=#0f62fe;fillColor=#ffffff;fontStyle=1;fontSize=11;", "public-network", 35, 340, 90, 40)
	writeEdge("client-internet", "", "edgeStyle=orthogonalEdgeStyle;html=1;strokeColor=#161616;strokeWidth=2;endArrow=block;endFill=1;", "public-network", "client", "internet")

	cloudW := subnetInnerW + 100
	writeVertex("cloud", "IBM Cloud", ibmBox("cloud", "#0f62fe", "#ffffff", 3)+"fontSize=16;", "1", 200, 40, cloudW, cloudH)
	writeIcon("cloud-icon", "cloud", "cloud", 8, 6, 26)

	regionLabel := "Region: " + html.EscapeString(option.Placement.Region)
	writeVertex("region", regionLabel, ibmBox("region", "#24a148", "#f4f4f4", 2)+"fontSize=14;", "cloud", 30, 50, cloudW-60, regionH)
	writeIcon("region-icon", "region", "region", 8, 6, 26)

	vpcLabel := "VPC: " + html.EscapeString(option.Name) + " · " + html.EscapeString(option.AddressPrefix)
	writeVertex("vpc", vpcLabel, ibmBox("vpc", "#4376bb", "#ffffff", 2)+"fontSize=13;", "region", 30, 50, cloudW-120, vpcH)
	writeIcon("vpc-icon", "vpc", "vpc", 8, 6, 26)

	zoneLabel := "Zone: " + html.EscapeString(option.Placement.Zone)
	writeVertex("zone", zoneLabel, "swimlane;html=1;rounded=0;dashed=1;dashPattern=2 2;strokeColor=#878d96;strokeWidth=2;fillColor=#ffffff;fontStyle=1;align=left;spacingLeft=36;fontSize=12;container=1;collapsible=0;", "vpc", 30, 50, cloudW-180, zoneH)
	writeIcon("zone-icon", "zone", "zone", 8, 6, 26)

	if option.PublicGateway {
		writeIcon("pgw-icon", "pgw", "zone", cloudW-260, 12, 28)
		writeVertex("pgw-label", "Public gateway", "text;html=1;strokeColor=none;fillColor=none;align=left;fontSize=11;fontStyle=1;", "zone", cloudW-228, 16, 120, 20)
		writeEdge("pgw-internet", "Outbound internet access", "edgeStyle=orthogonalEdgeStyle;html=1;strokeColor=#0f62fe;strokeWidth=2;endArrow=block;endFill=1;fontSize=10;exitX=1;exitY=0.25;entryX=1;entryY=0.5;", "1", "pgw-icon", "internet")
		writeEdge("pgw-subnet", "subnet attachment", "edgeStyle=orthogonalEdgeStyle;html=1;strokeColor=#525252;strokeWidth=1;endArrow=block;endFill=1;fontSize=9;exitX=0.5;exitY=1;entryX=0.9;entryY=0;", "zone", "pgw-icon", "subnet")
	}

	subnetLabel := "Subnet: " + html.EscapeString(option.SubnetCIDR)
	if option.Controls == ControlsSGAndACL {
		subnetLabel += "&#xa;Network ACL: " + html.EscapeString(option.NetworkACL)
		if len(option.ACL) > 0 {
			subnetLabel += fmt.Sprintf(" (%d rules)", len(option.ACL))
		}
	} else {
		subnetLabel += "&#xa;SG-only · default ACL"
	}
	writeVertex("subnet", subnetLabel, "swimlane;html=1;rounded=0;strokeColor=#24a148;strokeWidth=2;fillColor=#defbe6;fontStyle=1;align=left;spacingLeft=36;fontSize=12;container=1;collapsible=0;whiteSpace=wrap;", "zone", 30, 55, subnetInnerW, subnetH)
	writeIcon("subnet-icon", "subnet", "subnet", 8, 6, 24)
	if option.Controls == ControlsSGAndACL {
		writeIcon("acl-icon", "acl", "subnet", 40, 6, 24)
	}

	for i, w := range option.Workloads {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		sgID := fmt.Sprintf("sg-%d", i)
		vsiID := fmt.Sprintf("vsi-%d", i)
		x := 30 + i*(sgW+sgGap)
		sgLabel := "Security group"
		if w.SecurityGroup != "" {
			sgLabel = "Security group&#xa;" + html.EscapeString(w.SecurityGroup)
		}
		writeVertex(sgID, sgLabel, "swimlane;html=1;rounded=0;dashed=1;dashPattern=6 4;strokeColor=#da1e28;strokeWidth=2;fillColor=#ffffff;fontStyle=1;align=left;spacingLeft=8;fontSize=11;container=1;collapsible=0;whiteSpace=wrap;", "subnet", x, 55, sgW, sgH)
		writeIcon(sgID+"-icon", "sg", sgID, sgW-34, 4, 22)

		vsiLabel := "Virtual Server&#xa;" + html.EscapeString(w.SourceKey)
		if w.Profile != "" {
			vsiLabel += "&#xa;" + html.EscapeString(w.Profile)
		}
		if w.VCPUs > 0 || w.RAMGB > 0 {
			vsiLabel += fmt.Sprintf("&#xa;%d vCPU · %d GiB", w.VCPUs, w.RAMGB)
		}
		if w.TargetIP != "" {
			vsiLabel += "&#xa;Private IP " + html.EscapeString(w.TargetIP)
		}
		writeVertex(vsiID, vsiLabel, "rounded=1;html=1;whiteSpace=wrap;align=left;spacingLeft=52;verticalAlign=top;spacingTop=8;strokeColor=#0f62fe;strokeWidth=2;fillColor=#ffffff;fontSize=11;fontStyle=1;", sgID, 16, 42, sgW-32, 90)
		writeIcon(vsiID+"-icon", "vsi", vsiID, 8, 12, 36)
		writeIcon(vsiID+"-nic", "nic", vsiID, sgW-70, 58, 22)

		if w.FloatingIP {
			writeIcon(vsiID+"-fip", "fip", sgID, sgW-40, 28, 24)
			writeVertex(vsiID+"-fip-label", "Floating IP", "text;html=1;strokeColor=none;fillColor=none;fontSize=10;fontStyle=1;", sgID, sgW-100, 28, 58, 16)
			writeEdge(vsiID+"-ingress", "Public internet access", "edgeStyle=orthogonalEdgeStyle;html=1;strokeColor=#0f62fe;strokeWidth=2;endArrow=block;endFill=1;fontSize=9;exitX=1;exitY=0.55;entryX=0;entryY=0.35;", "1", "internet", vsiID+"-fip")
		}
	}

	if option.Access == AccessInboundOutbound {
		writeVertex("inbound-note", "Public IPs on selected workloads", "text;html=1;strokeColor=none;fillColor=none;fontSize=11;fontStyle=1;fontColor=#0f62fe;", "vpc", 40, 28, 280, 18)
	}

	for i, s := range option.Subnets {
		label := "Subnet: " + html.EscapeString(s.Name) + " · " + html.EscapeString(s.CIDR)
		if option.Controls == ControlsSGAndACL {
			label += "&#xa;Network ACL: " + html.EscapeString(s.NetworkACL) + fmt.Sprintf(" (%d rules)", len(s.ACL))
		}
		label += "&#xa;Workloads: " + html.EscapeString(strings.Join(s.Workloads, ", "))
		writeVertex(fmt.Sprintf("subnet-detail-%d", i), label,
			"rounded=0;html=1;whiteSpace=wrap;strokeColor=#24a148;fillColor=#defbe6;align=left;spacingLeft=8;fontSize=10;",
			"1", 200+i*260, pageH-110, 250, 70)
	}
	for i, g := range option.SecurityGroupSet {
		writeVertex(fmt.Sprintf("sg-detail-%d", i), "Security group: "+html.EscapeString(g.Name)+"&#xa;"+html.EscapeString(strings.Join(g.Workloads, ", ")),
			"rounded=0;html=1;whiteSpace=wrap;dashed=1;strokeColor=#da1e28;fillColor=#ffffff;align=left;spacingLeft=8;fontSize=10;",
			"1", 20, 60+i*50, 170, 44)
	}

	writeVertex("footer", "Proposed architecture — resources not yet created.", "text;html=1;strokeColor=none;fillColor=none;align=left;fontSize=11;fontColor=#525252;", "1", 20, pageH-28, 700, 18)

	b.WriteString(`</root></mxGraphModel></diagram></mxfile>`)
	out := b.String()
	if remaining > 0 && len(out) > remaining {
		return "", ErrLimit
	}
	return out, nil
}
