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
func (s *svgWriter) icon(name string, x, y int) {
	if data := s.icons[name]; len(data) > 0 {
		fmt.Fprintf(&s.Builder, `<image x="%d" y="%d" width="26" height="26" href="data:image/svg+xml;base64,%s"/>`, x, y, base64.StdEncoding.EncodeToString(data))
	} else {
		fmt.Fprintf(&s.Builder, `<rect x="%d" y="%d" width="26" height="26" fill="#fff" stroke="#525252"/>`, x, y)
		s.text(x+3, y+17, strings.ToUpper(name[:min(2, len(name))]))
	}
}
func (s *svgWriter) container(kind, label string, x, y, w, h int, fill string) {
	fmt.Fprintf(&s.Builder, `<rect x="%d" y="%d" width="%d" height="%d" fill="%s" stroke="#0072c3"/><rect x="%d" y="%d" width="5" height="%d" fill="#0072c3"/>`, x, y, w, h, fill, x, y, h)
	s.icon(kind, x+12, y+10)
	s.text(x+46, y+29, label)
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
	rows := (len(option.Workloads) + 2) / 3
	height := 595 + rows*175
	s := svgWriter{icons: icons}
	fmt.Fprintf(&s.Builder, `<svg xmlns="http://www.w3.org/2000/svg" width="1240" height="%d" viewBox="0 0 1240 %d" role="img" aria-labelledby="title description"><title id="title">Target Design %s</title><desc id="description">Proposed architecture. Containers show placement. Dashed overlays show security groups. Arrows show proposed internet connectivity. Firewall policies are deferred.</desc><defs><marker id="arrow" markerWidth="8" markerHeight="8" refX="7" refY="3" orient="auto"><path d="M0 0 L0 6 L8 3 Z" fill="#0f62fe"/></marker></defs><rect width="1240" height="%d" fill="#fff"/>`, height, height, option.ID, height)
	s.text(24, 26, "TARGET DESIGN · "+strings.Replace(option.ID, "option", "Option ", 1))
	s.icon("internet", 1050, 48)
	s.text(1085, 66, "Internet")
	s.container("cloud", "IBM Cloud", 20, 105, 1200, height-155, "#e5f6ff")
	s.container("region", "Region: "+option.Placement.Region, 40, 153, 1160, height-223, "#fff")
	s.container("vpc", "VPC: "+option.Name+" · "+option.AddressPrefix, 60, 201, 1120, height-291, "#e5f6ff")
	s.container("zone", "Zone: "+option.Placement.Zone, 80, 249, 1080, height-359, "#fff")
	if option.PublicGateway {
		s.icon("pgw", 150, 310)
		s.text(184, 330, "Public gateway")
		s.line(175, 310, 1045, 80, "Outbound internet access")
		s.WriteString(`<path d="M162 338 V380" stroke="#525252" fill="none"/>`)
		s.text(170, 365, "subnet attachment")
	}
	s.container("subnet", "Subnet: "+option.SubnetCIDR, 100, 380, 1040, rows*175+85, "#e5f6ff")
	s.icon("acl", 110, 420)
	s.text(146, 439, "Network ACL")
	for i, vm := range option.Workloads {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		x, y := 165+(i%3)*315, 470+(i/3)*175
		fmt.Fprintf(&s.Builder, `<g id="%s"><rect x="%d" y="%d" width="288" height="145" fill="none" stroke="#6929c4" stroke-dasharray="6 4"/><rect x="%d" y="%d" width="260" height="98" fill="#fff" stroke="#0072c3"/>`, vm.ID, x-10, y-10, x, y+12)
		s.icon("sg", x, y-8)
		s.text(x+34, y+9, "Security group")
		s.icon("vsi", x+8, y+22)
		s.text(x+44, y+41, "VSI ← "+vm.SourceKey)
		s.text(x+12, y+66, vm.Profile)
		s.text(x+12, y+86, fmt.Sprintf("%d vCPU · %d GiB", vm.VCPUs, vm.RAMGB))
		s.icon("nic", x+220, y+70)
		if vm.FloatingIP {
			s.icon("fip", x+6, y+112)
			s.text(x+40, y+130, "Floating IP")
			fmt.Fprintf(&s.Builder, `<path d="M%d %d H%d V%d" stroke="#525252" fill="none"/>`, x+19, y+138, x+233, y+96)
		}
		s.WriteString("</g>")
		if s.Len() > limit {
			return "", ErrLimit
		}
	}
	if option.ID == "option2" {
		s.text(455, 330, "Public IPs on selected VMs")
		// One labeled trunk represents the requested access class; FIP labels identify endpoints.
		s.line(1100, 82, 1100, 370, "Public internet access")
	}
	s.text(24, height-18, "Proposed architecture — resources not yet created.")
	s.WriteString("</svg>\n")
	if s.Len() > limit {
		return "", ErrLimit
	}
	return s.String(), nil
}
