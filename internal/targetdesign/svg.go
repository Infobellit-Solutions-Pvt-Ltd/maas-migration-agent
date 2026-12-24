package targetdesign

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strings"
)

func escaped(text string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(text))
	return b.String()
}

type svgWriter struct {
	strings.Builder
	icons map[string][]byte
}

func (s *svgWriter) text(x, y int, text string) {
	fmt.Fprintf(&s.Builder, `<text x="%d" y="%d" font-family="sans-serif" font-size="13" fill="#161616">%s</text>`, x, y, escaped(text))
}
func (s *svgWriter) textSmall(x, y int, text, fill string) {
	fmt.Fprintf(&s.Builder, `<text x="%d" y="%d" font-family="sans-serif" font-size="11" fill="%s">%s</text>`, x, y, fill, escaped(text))
}
func (s *svgWriter) icon(name string, x, y int) {
	s.iconSized(name, x, y, 26)
}
func (s *svgWriter) iconSized(name string, x, y, size int) {
	if data := s.icons[name]; len(data) > 0 {
		fmt.Fprintf(&s.Builder, `<image x="%d" y="%d" width="%d" height="%d" href="data:image/svg+xml;base64,%s"/>`, x, y, size, size, base64.StdEncoding.EncodeToString(data))
	} else {
		fmt.Fprintf(&s.Builder, `<rect x="%d" y="%d" width="%d" height="%d" fill="#fff" stroke="#525252"/>`, x, y, size, size)
		s.text(x+3, y+17, strings.ToUpper(name[:min(2, len(name))]))
	}
}
func (s *svgWriter) container(kind, label string, x, y, w, h int, fill string) {
	fmt.Fprintf(&s.Builder, `<rect x="%d" y="%d" width="%d" height="%d" fill="%s" stroke="#0072c3"/><rect x="%d" y="%d" width="5" height="%d" fill="#0072c3"/>`, x, y, w, h, fill, x, y, h)
	s.icon(kind, x+12, y+10)
	s.text(x+46, y+29, label)
}
func (s *svgWriter) dashedContainer(x, y, w, h int, stroke string) {
	fmt.Fprintf(&s.Builder, `<rect x="%d" y="%d" width="%d" height="%d" fill="none" stroke="%s" stroke-dasharray="6 4"/>`, x, y, w, h, stroke)
}
func (s *svgWriter) line(x1, y1, x2, y2 int, label string) {
	fmt.Fprintf(&s.Builder, `<path d="M%d %d L%d %d" stroke="#0f62fe" fill="none" marker-end="url(#arrow)"/>`, x1, y1, x2, y2)
	labelX := (x1+x2)/2 + 4
	if labelX > 850 {
		labelX -= 260
	}
	s.text(labelX, (y1+y2)/2-5, label)
}

func renderSVG(ctx context.Context, option DesignSpec, icons map[string][]byte, limit int) (string, error) {
	if len(option.Subnets) > 0 {
		return renderMultiSubnetSVG(ctx, option, icons, limit)
	}
	rows := (len(option.Workloads) + 2) / 3
	if rows < 1 {
		rows = 1
	}
	height := 640 + rows*175
	s := svgWriter{icons: icons}
	fmt.Fprintf(&s.Builder, `<svg xmlns="http://www.w3.org/2000/svg" width="1240" height="%d" viewBox="0 0 1240 %d" role="img" aria-labelledby="title description"><title id="title">Target Design %s</title><desc id="description">Proposed architecture. Containers show placement. Dashed overlays show security groups. Arrows show proposed internet connectivity. Security-group policy is authored default-deny from firewall and communication evidence.</desc><defs><marker id="arrow" markerWidth="8" markerHeight="8" refX="7" refY="3" orient="auto"><path d="M0 0 L0 6 L8 3 Z" fill="#0f62fe"/></marker></defs><rect width="1240" height="%d" fill="#fff"/>`, height, height, escaped(option.ID), height)
	s.text(24, 26, "TARGET DESIGN · "+option.ID)

	// Public network rail (left)
	fmt.Fprintf(&s.Builder, `<rect x="16" y="48" width="140" height="%d" fill="#fff" stroke="#0f62fe" stroke-width="2"/>`, height-90)
	s.textSmall(28, 70, "Public network", "#0f62fe")
	fmt.Fprintf(&s.Builder, `<circle cx="86" cy="200" r="28" fill="#161616"/>`)
	s.textSmall(68, 205, "Client", "#ffffff")
	s.icon("internet", 73, 250)
	s.text(58, 300, "Internet")
	fmt.Fprintf(&s.Builder, `<path d="M86 228 V250" stroke="#161616" fill="none" marker-end="url(#arrow)"/>`)

	cloudX, cloudY := 170, 48
	cloudW, cloudH := 1050, height-90
	s.container("cloud", "IBM Cloud", cloudX, cloudY, cloudW, cloudH, "#e5f6ff")
	s.container("region", "Region: "+option.Placement.Region, cloudX+20, cloudY+48, cloudW-40, cloudH-70, "#fff")
	s.container("vpc", "VPC: "+option.Name+" · "+option.AddressPrefix, cloudX+40, cloudY+96, cloudW-80, cloudH-140, "#e5f6ff")
	fmt.Fprintf(&s.Builder, `<rect x="%d" y="%d" width="%d" height="%d" fill="#fff" stroke="#878d96" stroke-dasharray="2 2"/>`, cloudX+60, cloudY+144, cloudW-120, cloudH-210)
	s.icon("zone", cloudX+72, cloudY+154)
	s.text(cloudX+106, cloudY+173, "Zone: "+option.Placement.Zone)

	if option.PublicGateway {
		s.icon("pgw", cloudX+90, cloudY+200)
		s.text(cloudX+124, cloudY+220, "Public gateway")
		s.line(cloudX+103, cloudY+200, 100, 270, "Outbound internet access")
		s.WriteString(fmt.Sprintf(`<path d="M%d %d V%d" stroke="#525252" fill="none"/>`, cloudX+103, cloudY+228, cloudY+260))
		s.textSmall(cloudX+110, cloudY+250, "subnet attachment", "#525252")
	}
	if option.Access == AccessInboundOutbound {
		s.textSmall(cloudX+320, cloudY+210, "Public IPs on selected workloads", "#0f62fe")
	}

	subnetY := cloudY + 270
	subnetH := rows*175 + 90
	subnetLabel := "Subnet: " + option.SubnetCIDR
	if option.Controls == ControlsSGAndACL {
		subnetLabel += " · Network ACL"
	} else {
		subnetLabel += " · SG-only · default ACL"
	}
	s.container("subnet", subnetLabel, cloudX+80, subnetY, cloudW-160, subnetH, "#defbe6")
	if option.Controls == ControlsSGAndACL {
		s.icon("acl", cloudX+90, subnetY+40)
		s.text(cloudX+126, subnetY+59, "Network ACL")
		if option.NetworkACL != "" {
			s.textSmall(cloudX+126, subnetY+76, option.NetworkACL, "#525252")
		}
	}

	for i, vm := range option.Workloads {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		x, y := cloudX+145+(i%3)*315, subnetY+90+(i/3)*175
		fmt.Fprintf(&s.Builder, `<g id="%s">`, escaped(vm.ID))
		s.dashedContainer(x-10, y-10, 288, 145, "#da1e28")
		fmt.Fprintf(&s.Builder, `<rect x="%d" y="%d" width="260" height="98" fill="#fff" stroke="#0072c3"/>`, x, y+12)
		s.icon("sg", x, y-8)
		s.text(x+34, y+9, "Security group")
		s.iconSized("vsi", x+8, y+22, 28)
		s.text(x+44, y+41, "VSI ← "+vm.SourceKey)
		s.text(x+12, y+66, vm.Profile)
		s.text(x+12, y+86, fmt.Sprintf("%d vCPU · %d GiB", vm.VCPUs, vm.RAMGB))
		if vm.TargetIP != "" {
			s.textSmall(x+12, y+104, "Private IP "+vm.TargetIP, "#525252")
		}
		s.icon("nic", x+220, y+70)
		if vm.FloatingIP {
			s.icon("fip", x+6, y+112)
			s.text(x+40, y+130, "Floating IP")
			fmt.Fprintf(&s.Builder, `<path d="M%d %d H%d V%d" stroke="#525252" fill="none"/>`, x+19, y+138, x+233, y+96)
			s.line(100, 270, x+19, y+112, "Public internet access")
		}
		s.WriteString("</g>")
		if s.Len() > limit {
			return "", ErrLimit
		}
	}
	for i, sn := range option.Subnets {
		label := "Subnet: " + sn.Name + " · " + sn.CIDR
		if option.Controls == ControlsSGAndACL {
			label += " · Network ACL " + sn.NetworkACL
		}
		s.textSmall(180+i*260, height-40, label, "#198038")
	}
	s.text(24, height-18, "Proposed architecture — resources not yet created.")
	s.WriteString("</svg>\n")
	if s.Len() > limit {
		return "", ErrLimit
	}
	return s.String(), nil
}
