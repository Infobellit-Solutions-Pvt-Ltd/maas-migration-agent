package targetdesign

import (
	"strings"
	"testing"
)

func TestRenderDrawioTasksTopology(t *testing.T) {
	refs, err := loadReferences(config())
	if err != nil {
		t.Fatal(err)
	}
	result, err := agent(t, config()).Generate(t.Context(), fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Options) == 0 {
		t.Fatal("no options")
	}
	for _, opt := range result.Options {
		if opt.Drawio == "" || opt.DrawioHash == "" {
			t.Fatalf("%s missing drawio", opt.ID)
		}
		if !strings.Contains(opt.Drawio, "<mxfile") || !strings.Contains(opt.Drawio, "<mxCell") {
			t.Fatalf("%s drawio missing mxfile cells", opt.ID)
		}
		if !strings.Contains(opt.Drawio, `name="`+opt.ID+`"`) {
			t.Fatalf("%s drawio missing option id in diagram name", opt.ID)
		}
		if !strings.Contains(opt.Drawio, opt.SubnetCIDR) {
			t.Fatalf("%s drawio missing subnet", opt.ID)
		}
		if !strings.Contains(opt.Drawio, "Public network") || !strings.Contains(opt.Drawio, "swimlane") {
			t.Fatalf("%s drawio missing public network / swimlane layout", opt.ID)
		}
		if !strings.Contains(opt.Drawio, "dashed=1") || !strings.Contains(opt.Drawio, "#da1e28") {
			t.Fatalf("%s drawio missing dashed security group", opt.ID)
		}
		if !strings.Contains(opt.Drawio, "Proposed architecture") {
			t.Fatalf("%s drawio missing draft footer", opt.ID)
		}
		if opt.Controls == ControlsSGAndACL {
			if !strings.Contains(opt.Drawio, "Network ACL") {
				t.Fatalf("%s drawio missing ACL callout", opt.ID)
			}
		} else if strings.Contains(opt.Drawio, "Network ACL:") {
			t.Fatalf("%s SG_ONLY should not label Network ACL id", opt.ID)
		}
		if opt.PublicGateway {
			if !strings.Contains(opt.Drawio, "Public gateway") || !strings.Contains(opt.Drawio, "Outbound internet access") {
				t.Fatalf("%s drawio missing public gateway visuals", opt.ID)
			}
		}
		for _, w := range opt.Workloads {
			if w.FloatingIP && !strings.Contains(opt.Drawio, "Floating IP") {
				t.Fatalf("%s drawio missing floating IP", opt.ID)
			}
			if w.TargetIP != "" && !strings.Contains(opt.Drawio, w.TargetIP) {
				t.Fatalf("%s drawio missing private IP %s", opt.ID, w.TargetIP)
			}
		}
		if opt.Access == AccessInboundOutbound && !strings.Contains(opt.Drawio, "Public IPs on selected workloads") {
			t.Fatalf("%s drawio missing inbound note", opt.ID)
		}
		_ = refs
	}
}
