package targetdesign

import (
	"context"
	"fmt"
	"html"
	"strings"
)

func workloadsForSubnet(option DesignSpec, sn SubnetDesign) []Workload {
	want := map[string]bool{}
	for _, w := range sn.Workloads {
		want[w] = true
	}
	out := []Workload{}
	for _, vm := range option.Workloads {
		if vm.SubnetID == sn.ID || want[vm.SourceKey] || want[vm.ID] {
			out = append(out, vm)
		}
	}
	return out
}

func renderMultiSubnetSVG(ctx context.Context, option DesignSpec, icons map[string][]byte, limit int) (string, error) {
	subnetH := 0
	for _, sn := range option.Subnets {
		n := len(workloadsForSubnet(option, sn))
		rows := (n + 2) / 3
		if rows < 1 {
			rows = 1
		}
		subnetH += rows*175 + 110
	}
	height := 360 + subnetH
	s := svgWriter{icons: icons}
	fmt.Fprintf(&s.Builder, `<svg xmlns="http://www.w3.org/2000/svg" width="1240" height="%d" viewBox="0 0 1240 %d" role="img" aria-labelledby="title description"><title id="title">Target Design %s</title><desc id="description">Proposed multi-subnet architecture. Each subnet contains its workloads, security groups, and Network ACL.</desc><defs><marker id="arrow" markerWidth="8" markerHeight="8" refX="7" refY="3" orient="auto"><path d="M0 0 L0 6 L8 3 Z" fill="#0f62fe"/></marker></defs><rect width="1240" height="%d" fill="#fff"/>`, height, height, escaped(option.ID), height)
	s.text(24, 26, "TARGET DESIGN · "+option.ID)
	cloudX, cloudY := 24, 48
	s.container("cloud", "IBM Cloud", cloudX, cloudY, 1190, height-90, "#e5f6ff")
	s.container("vpc", "VPC: "+option.Name+" · "+option.AddressPrefix, cloudX+20, cloudY+48, 1150, height-160, "#fff")
	y := cloudY + 100
	for _, sn := range option.Subnets {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		vms := workloadsForSubnet(option, sn)
		rows := (len(vms) + 2) / 3
		if rows < 1 {
			rows = 1
		}
		h := rows*175 + 90
		label := "Subnet: " + sn.Name + " · " + sn.CIDR
		if option.Controls == ControlsSGAndACL {
			label += " · Network ACL " + sn.NetworkACL
		} else {
			label += " · SG-only · default ACL"
		}
		s.container("subnet", label, cloudX+40, y, 1110, h, "#defbe6")
		if option.Controls == ControlsSGAndACL {
			s.icon("acl", cloudX+52, y+40)
			s.textSmall(cloudX+86, y+56, "NACL "+sn.NetworkACL, "#525252")
		}
		for i, vm := range vms {
			x, vy := cloudX+70+(i%3)*340, y+80+(i/3)*175
			s.dashedContainer(x-8, vy-8, 300, 150, "#da1e28")
			sg := vm.SecurityGroup
			if sg == "" {
				sg = "Security group"
			}
			s.text(x+8, vy+14, sg)
			s.iconSized("vsi", x+8, vy+28, 28)
			s.text(x+44, vy+48, "VSI ← "+vm.SourceKey)
			s.text(x+12, vy+74, vm.Profile)
			s.text(x+12, vy+94, fmt.Sprintf("%d vCPU · %d GiB", vm.VCPUs, vm.RAMGB))
			if vm.TargetIP != "" {
				s.textSmall(x+12, vy+112, "Private IP "+vm.TargetIP, "#525252")
			}
		}
		y += h + 16
		if s.Len() > limit {
			return "", ErrLimit
		}
	}
	s.text(24, height-18, "Proposed architecture — resources not yet created.")
	s.WriteString("</svg>\n")
	if s.Len() > limit {
		return "", ErrLimit
	}
	return s.String(), nil
}

func renderMultiSubnetDrawio(ctx context.Context, option DesignSpec, remaining int) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, `<mxfile host="maas-target-design" agent="target-design-agent" version="1.0"><diagram id="%s" name="%s"><mxGraphModel><root>`, html.EscapeString(option.ID), html.EscapeString(option.ID))
	b.WriteString(`<mxCell id="0"/><mxCell id="1" parent="0"/>`)
	fmt.Fprintf(&b, `<mxCell id="title" value="%s" style="text;html=1;fontStyle=1;" vertex="1" parent="1"><mxGeometry x="20" y="8" width="700" height="24" as="geometry"/></mxCell>`, html.EscapeString("TARGET DESIGN · "+option.ID))
	fmt.Fprintf(&b, `<mxCell id="vpc" value="%s" style="swimlane;html=1;rounded=0;strokeColor=#4376bb;fillColor=#ffffff;" vertex="1" parent="1"><mxGeometry x="20" y="40" width="1100" height="%d" as="geometry"/></mxCell>`, html.EscapeString("VPC: "+option.Name+" · "+option.AddressPrefix), 80+len(option.Subnets)*220)
	y := 40
	for i, sn := range option.Subnets {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		id := fmt.Sprintf("subnet-%d", i)
		label := "Subnet: " + sn.Name + " · " + sn.CIDR
		if option.Controls == ControlsSGAndACL {
			label += " · Network ACL " + sn.NetworkACL
		}
		fmt.Fprintf(&b, `<mxCell id="%s" value="%s" style="swimlane;html=1;rounded=0;strokeColor=#24a148;fillColor=#defbe6;" vertex="1" parent="vpc"><mxGeometry x="20" y="%d" width="1060" height="200" as="geometry"/></mxCell>`, id, html.EscapeString(label), y)
		x := 20
		for j, vm := range workloadsForSubnet(option, sn) {
			sg := vm.SecurityGroup
			if sg == "" {
				sg = "Security group"
			}
			fmt.Fprintf(&b, `<mxCell id="%s-vm-%d" value="%s" style="rounded=1;dashed=1;whiteSpace=wrap;html=1;align=left;spacingLeft=8;" vertex="1" parent="%s"><mxGeometry x="%d" y="40" width="200" height="140" as="geometry"/></mxCell>`, id, j, html.EscapeString(sg+"\nVSI ← "+vm.SourceKey+"\n"+vm.TargetIP), id, x)
			x += 220
		}
		y += 210
	}
	b.WriteString(`</root></mxGraphModel></diagram></mxfile>`)
	out := b.String()
	if remaining > 0 && len(out) > remaining {
		return "", ErrLimit
	}
	return out, nil
}
