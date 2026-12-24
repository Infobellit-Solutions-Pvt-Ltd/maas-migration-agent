package targetdesign

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/compose"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }
func config() AgentConfig {
	return AgentConfig{Timeout: 30 * time.Second, MaxResources: 5000, MaxInputBytes: 64 << 20, MaxOutputBytes: 10 << 20, MaxRules: 200}
}
func ptr[T any](v T) *T { return &v }
func fixture(t *testing.T, changes ...func([]classic.Resource)) Input {
	t.Helper()
	resources := []classic.Resource{
		{Kind: "vm", ID: "1", Name: "one", AccountID: 77, CPU: ptr(4), MemoryMB: ptr(16384), DataCenter: "test-dc", OS: "Linux", OSVersion: "9", VLANIDs: []string{"10"}, PrivateIP: "10.1.1.11"},
		{Kind: "vm", ID: "2", Name: "two", AccountID: 77, CPU: ptr(4), MemoryMB: ptr(16384), DataCenter: "test-dc", OS: "Linux", OSVersion: "9", VLANIDs: []string{"10"}, PrivateIP: "10.1.1.12"},
		{Kind: "vlan", ID: "10", AccountID: 77, DataCenter: "test-dc", Network: "PRIVATE"},
	}
	for _, change := range changes {
		change(resources)
	}
	categories := []classic.Category{}
	for _, kind := range classic.InventoryKinds() {
		count := 0
		for _, r := range resources {
			if r.Kind == kind {
				count++
			}
		}
		categories = append(categories, classic.Category{Kind: kind, Count: count, Complete: true})
	}
	sourceAgent, err := sourcedesign.NewAgent(t.Context(), sourcedesign.AgentDependencies{Builder: sourcedesign.NewBuilder(), Renderer: drawio.NewRenderer()}, sourcedesign.AgentConfig{Mode: evidence.Assisted, Timeout: 30 * time.Second, MaxResources: 5000, MaxXMLBytes: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	source, err := sourceAgent.Generate(t.Context(), discovery.Result{AccountID: 77, Inventory: classic.Inventory{Resources: resources, Categories: categories}})
	if err != nil {
		t.Fatal(err)
	}
	input := Input{SourceDesign: source}
	for _, r := range resources {
		switch r.Kind {
		case "vm":
			input.ProfileMapping.Facts = append(input.ProfileMapping.Facts, profilemapping.WorkloadFacts{ResourceKind: r.Kind, ResourceID: r.ID, ClassicProfile: "B1.4x16x100"})
		case "hardware":
			input.ProfileMapping.Facts = append(input.ProfileMapping.Facts, profilemapping.WorkloadFacts{ResourceKind: r.Kind, ResourceID: r.ID, Processor: "EPYC-7642-2.3GHz", ProcessorCount: 2})
		}
	}
	remap(t, &input)
	input.Requirements = Requirements{AccountID: 77, Name: "migration", Selected: []string{"vm:1", "vm:2"}, Access: "outbound_only", Controls: ControlsSGOnly, Placement: Placement{ClassicDatacenter: "test-dc", Region: "test-region", Zone: "test-region-1"}, AddressPrefix: "10.100.0.0/16", SubnetCIDR: "10.100.1.0/24", ClassicCIDRs: []string{"10.1.0.0/16"}, OnPremCIDRs: []string{}, RangesReviewed: true,
		PublicWorkloads: []string{"vm:1"}}
	input.CommunicationRequirements = []stageagent.CommunicationRequirement{
		{From: "vm-1", To: "vm-2", Protocol: "tcp", Port: 8080, Purpose: "app-api", EvidenceRef: "ev-1"},
	}
	return input
}
func remap(t *testing.T, input *Input) {
	t.Helper()
	a, err := profilemapping.NewAgent(t.Context(), profilemapping.AgentConfig{Timeout: 30 * time.Second, MaxResources: 5000, MaxInputBytes: 64 << 20, MaxOutputBytes: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := a.Generate(t.Context(), profilemapping.Input{AccountID: 77, SourceDesign: input.SourceDesign, Facts: input.ProfileMapping.Facts})
	if err != nil {
		t.Fatal(err)
	}
	input.ProfileMapping = mapped
}
func agent(t *testing.T, cfg AgentConfig) *Agent {
	t.Helper()
	a, err := NewAgent(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func clone(input Input) Input {
	data, _ := json.Marshal(input)
	var out Input
	_ = json.Unmarshal(data, &out)
	return out
}
func ruleStatus(result Result, id string) string {
	for _, rule := range result.Rules {
		if rule.ID == id {
			return rule.Status
		}
	}
	return ""
}

func TestGenerateBothOptions(t *testing.T) {
	input := fixture(t)
	before := clone(input)
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "PASS" || !result.RequiresReview || result.RecommendedOption != "outbound_only_sg" || len(result.Options) != 4 {
		t.Fatalf("unexpected decision: %s recommended=%s options=%d", result.Status, result.RecommendedOption, len(result.Options))
	}
	if len(result.IPMappings) != 2 || result.SecurityGroupPolicy == nil || result.SecurityGroupPolicy.DefaultAction != "deny" {
		t.Fatal("missing ip mappings or sg policy")
	}
	byID := map[string]DesignSpec{}
	for _, o := range result.Options {
		byID[o.ID] = o
	}
	one, two := byID["outbound_only_sg"], byID["inbound_outbound_sg"]
	if !one.PublicGateway || one.Workloads[0].FloatingIP || !two.Workloads[0].FloatingIP || two.Workloads[1].FloatingIP {
		t.Fatal("invalid planned exposure")
	}
	if !reflect.DeepEqual(before, input) {
		t.Fatal("input mutated")
	}
	for _, option := range result.Options {
		if option.DiagramHash != digest([]byte(option.Diagram)) {
			t.Fatal("diagram hash")
		}
		decoder := xml.NewDecoder(strings.NewReader(option.Diagram))
		for {
			_, err := decoder.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if !strings.Contains(option.Diagram, "stroke-dasharray") || !strings.Contains(option.Diagram, "Public network") {
			t.Fatal("missing visual semantics")
		}
		if option.Controls == ControlsSGAndACL && !strings.Contains(option.Diagram, "Network ACL") {
			t.Fatal("SG_AND_ACL missing Network ACL label")
		}
		if option.Controls == ControlsSGOnly && strings.Contains(option.Diagram, "Network ACL") {
			t.Fatal("SG_ONLY should not emphasize Network ACL")
		}
		if option.Access == AccessInboundOutbound && !strings.Contains(option.Diagram, "Public IPs on selected workloads") {
			t.Fatal("inbound option missing public IP note")
		}
	}
	input.Requirements.Access = "inbound_outbound"
	result, err = agent(t, config()).Generate(t.Context(), input)
	if err != nil || result.RecommendedOption != "inbound_outbound_sg" {
		t.Fatal("access recommendation", err, result.RecommendedOption)
	}
}

func TestRequirementsRules(t *testing.T) {
	base := fixture(t)
	tests := []struct {
		name, id, status string
		change           func(*Input)
	}{
		{"selection", "D8", "NEEDS_INPUT", func(i *Input) { i.Requirements.Selected = nil }},
		{"duplicate", "D8", "BLOCK", func(i *Input) { i.Requirements.Selected = append(i.Requirements.Selected, "vm:1") }},
		{"unknown selection", "D8", "BLOCK", func(i *Input) { i.Requirements.Selected = []string{"vm:missing"} }},
		{"account missing", "D8", "NEEDS_INPUT", func(i *Input) { i.Requirements.AccountID = 0 }},
		{"account", "D8", "BLOCK", func(i *Input) { i.Requirements.AccountID = 99 }},
		{"placement", "D1", "BLOCK", func(i *Input) { i.Requirements.Placement.ClassicDatacenter = "other" }},
		{"zone missing", "D8", "NEEDS_INPUT", func(i *Input) { i.Requirements.Placement.Zone = "" }},
		{"zone invalid", "D8", "BLOCK", func(i *Input) { i.Requirements.Placement.Zone = "other-zone" }},
		{"overlap", "D2", "BLOCK", func(i *Input) { i.Requirements.OnPremCIDRs = []string{"10.100.0.0/20"} }},
		{"outside prefix", "D2", "BLOCK", func(i *Input) { i.Requirements.SubnetCIDR = "192.168.1.0/24" }},
		{"noncanonical", "D2", "BLOCK", func(i *Input) { i.Requirements.SubnetCIDR = "10.100.1.1/24" }},
		{"capacity", "D3", "BLOCK", func(i *Input) { i.Requirements.SubnetCIDR = "10.100.1.0/30" }},
		{"ranges", "D2", "NEEDS_INPUT", func(i *Input) { i.Requirements.RangesReviewed = false }},
		{"public missing inbound", "D7", "NEEDS_INPUT", func(i *Input) {
			i.Requirements.Access = AccessInboundOutbound
			i.Requirements.PublicWorkloads = nil
		}},
		{"public empty inbound", "D7", "NEEDS_INPUT", func(i *Input) {
			i.Requirements.Access = AccessInboundOutbound
			i.Requirements.PublicWorkloads = []string{}
		}},
		{"public duplicate", "D7", "BLOCK", func(i *Input) { i.Requirements.PublicWorkloads = []string{"vm:1", "vm:1"} }},
		{"public unknown", "D7", "BLOCK", func(i *Input) { i.Requirements.PublicWorkloads = []string{"vm:3"} }},
		{"public unselected", "D7", "BLOCK", func(i *Input) { i.Requirements.Selected = []string{"vm:2"} }},
	}
	a := agent(t, config())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := clone(base)
			tt.change(&input)
			result, err := a.Generate(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if ruleStatus(result, tt.id) != tt.status || len(result.Options) != 0 || result.RecommendedOption != "" {
				t.Fatalf("unexpected result: %s %v", result.Status, result.Rules)
			}
		})
	}
}

func TestTamperedMappingsAndSources(t *testing.T) {
	base := fixture(t)
	for _, change := range []func(*Input){
		func(i *Input) { i.ProfileMapping.Mappings[0].Recommendation.Profile = "invented" },
		func(i *Input) { i.ProfileMapping.CatalogHash = "tampered" },
		func(i *Input) { i.SourceDesign.Artifact.XML += "tampered" },
		func(i *Input) { i.SourceDesign.Topology.Resources[0].AccountID = 99 },
	} {
		input := clone(base)
		change(&input)
		_, err := agent(t, config()).Generate(t.Context(), input)
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("tampering accepted: %v", err)
		}
	}
}

func TestDeterminismConcurrencyAndCancellation(t *testing.T) {
	input := fixture(t)
	input.Requirements.PublicWorkloads = []string{"vm:1", "vm:2"}
	input.Requirements.ClassicCIDRs = append(input.Requirements.ClassicCIDRs, "172.16.0.0/16")
	input.Requirements.OnPremCIDRs = []string{"192.168.0.0/24", "192.168.1.0/24"}
	a := agent(t, config())
	want, err := a.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	reordered := clone(input)
	slices.Reverse(reordered.Requirements.Selected)
	slices.Reverse(reordered.Requirements.PublicWorkloads)
	slices.Reverse(reordered.Requirements.ClassicCIDRs)
	slices.Reverse(reordered.Requirements.OnPremCIDRs)
	slices.Reverse(reordered.SourceDesign.Topology.Resources)
	slices.Reverse(reordered.ProfileMapping.Mappings)
	slices.Reverse(reordered.ProfileMapping.Facts)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			got, err := a.Generate(t.Context(), reordered)
			if err != nil {
				t.Error(err)
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Error("nondeterministic design")
			}
		})
	}
	wg.Wait()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.Generate(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cfg := config()
	cfg.Timeout = time.Nanosecond
	if _, err := agent(t, cfg).Generate(t.Context(), input); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestLimits(t *testing.T) {
	input := fixture(t)
	for _, change := range []func(*AgentConfig){func(c *AgentConfig) { c.MaxResources = 1 }, func(c *AgentConfig) { c.MaxInputBytes = 64 }, func(c *AgentConfig) { c.MaxOutputBytes = 64 }} {
		cfg := config()
		change(&cfg)
		_, err := agent(t, cfg).Generate(t.Context(), input)
		if !errors.Is(err, ErrLimit) {
			t.Fatalf("expected limit, got %v", err)
		}
	}
	cfg := config()
	cfg.MaxResources = 0
	if _, err := NewAgent(t.Context(), cfg); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
	cfg = config()
	cfg.AppDir = t.TempDir() // empty override falls back to embedded package rules
	if _, err := NewAgent(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
}

func TestOptionPolicyRejectsUnexpectedRules(t *testing.T) {
	cfg := config()
	refs, err := loadReferences(cfg)
	if err != nil {
		t.Fatal(err)
	}
	work, err := prepareInput(t.Context(), fixture(t), cfg, refs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = validateRequirements(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	if _, err = authorSecurity(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	if _, err = buildBothOptions(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	original := work.result.Options[0]
	tests := []func(*DesignSpec){
		func(o *DesignSpec) { o.PublicGateway = false },
		func(o *DesignSpec) { o.Workloads = slices.Clone(o.Workloads); o.Workloads[0].FloatingIP = true },
		func(o *DesignSpec) { o.NetworkACL = "" },
		func(o *DesignSpec) { o.SecurityPolicyStatus = "configured" },
		func(o *DesignSpec) { o.ACL = []ACLRule{{Direction: "inbound"}} },
		func(o *DesignSpec) { o.DefaultSGAction = "" },
	}
	for _, change := range tests {
		work.result.Options[0] = original
		change(&work.result.Options[0])
		if _, err := validateOptions(t.Context(), work); err == nil {
			t.Fatal("invalid option accepted")
		}
	}
}

func TestSafeSVGAndIcons(t *testing.T) {
	good := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M0 0 L24 24" fill="#fff"/></svg>`)
	if !safeSVG(good) {
		t.Fatal("safe SVG rejected")
	}
	for _, bad := range []string{`<svg><script/></svg>`, `<!DOCTYPE svg><svg/>`, `<svg><image href="https://example.com/a"/></svg>`, `<svg onload="alert(1)"/>`, `<svg><path fill="url(https://example.com/a)"/></svg>`, `<svg><foreignObject/></svg>`, `<svg/><svg/>`, `<svg><g style="fill:red"/></svg>`, `<svg><use id="a" href="#a"/></svg>`, `<svg><use href="#missing"/></svg>`, `<svg><g id="a"/><g id="a"/><use href="#a"/></svg>`} {
		if safeSVG([]byte(bad)) {
			t.Fatal("unsafe SVG accepted")
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vsi.svg"), good, 0600); err != nil {
		t.Fatal(err)
	}
	manifest := iconManifest{Source: "https://github.com/IBM-Cloud/architecture-icons", Revision: "fixture-v1", Icons: map[string]iconAsset{"vsi": {Path: "vsi.svg", SHA256: digest(good)}}}
	data, _ := json.Marshal(manifest)
	icons, _, err := loadIcons(dir, data)
	if err != nil || len(icons) != 1 {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "vsi.svg"), filepath.Join(dir, "alias.svg")); err != nil {
		t.Skip("symlink not permitted:", err)
	}
	for _, path := range []string{"../vsi.svg", "/tmp/vsi.svg", "escape.svg"} {
		if path == "escape.svg" {
			if err := os.Symlink(filepath.Join(t.TempDir(), "vsi.svg"), filepath.Join(dir, path)); err != nil {
				t.Skip("symlink not permitted:", err)
			}
		}
		manifest.Icons["vsi"] = iconAsset{Path: path, SHA256: digest(good)}
		data, _ = json.Marshal(manifest)
		icons, _, err = loadIcons(dir, data)
		if err != nil || len(icons) != 0 {
			t.Fatal("unsafe path accepted", err)
		}
	}
	option := DesignSpec{ID: "option1", Name: `a<&"`, Placement: Placement{Region: "test-region", Zone: "test-region-1"}, SubnetCIDR: "10.0.0.0/24", Workloads: []Workload{{ID: "planned-test", SourceKey: "vm:1", Profile: `test<&"`}}}
	svg, err := renderSVG(t.Context(), option, icons, 1<<20)
	if err != nil || strings.Contains(svg, `test<&`) {
		t.Fatal("escaping", err)
	}
}

func TestFixedGraphBranches(t *testing.T) {
	input := fixture(t)
	a := agent(t, config())
	for _, blocked := range []bool{false, true} {
		request := clone(input)
		if blocked {
			request.Requirements.RangesReviewed = false
		}
		var nodes []string
		handler := callbacks.NewHandlerBuilder().OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
			if slices.Contains([]string{"LoadSelection", "ValidateRequirements", "BuildBothOptions", "ValidateOptions", "Recommend", "RenderDiagrams", "Report"}, info.Name) {
				nodes = append(nodes, info.Name)
			}
			return ctx
		}).Build()
		_, err := a.graph.Invoke(t.Context(), request, compose.WithCallbacks(handler))
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"LoadSelection", "ValidateRequirements", "BuildBothOptions", "ValidateOptions", "Recommend", "RenderDiagrams", "Report"}
		if blocked {
			want = []string{"LoadSelection", "ValidateRequirements", "Report"}
		}
		if !reflect.DeepEqual(nodes, want) {
			t.Fatalf("unexpected stage execution: %v", nodes)
		}
	}
}
func TestUnknownAndConflictingDatacenters(t *testing.T) {
	cfg := config()
	refs, err := loadReferences(cfg)
	if err != nil {
		t.Fatal(err)
	}
	base := fixture(t)
	for _, dc := range []string{"", "another-dc"} {
		work, err := prepareInput(t.Context(), base, cfg, refs)
		if err != nil {
			t.Fatal(err)
		}
		work.selected[0].DataCenter = dc
		_, err = validateRequirements(t.Context(), work)
		if err != nil {
			t.Fatal(err)
		}
		want := "BLOCK"
		if dc == "" {
			want = "NEEDS_INPUT"
		}
		if ruleStatus(work.result, "D1") != want {
			t.Fatal("datacenter evidence ignored")
		}
	}
}
func TestAllExposedDoesNotNeedGateway(t *testing.T) {
	input := fixture(t)
	input.Requirements.PublicWorkloads = []string{"vm:1", "vm:2"}
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range result.Options {
		if o.ID == "inbound_outbound_sg" && o.PublicGateway {
			t.Fatal("unexpected gateway")
		}
	}
}
func TestGoldenDiagrams(t *testing.T) {
	result, err := agent(t, config()).Generate(t.Context(), fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range result.Options {
		path := filepath.Join("testdata", option.ID+".svg")
		if os.Getenv("UPDATE_TARGET_GOLDEN") == "1" {
			if err := os.WriteFile(path, []byte(option.Diagram), 0600); err != nil {
				t.Fatal(err)
			}
		}
		expected, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ReplaceAll(string(expected), "\r\n", "\n") != strings.ReplaceAll(option.Diagram, "\r\n", "\n") {
			t.Fatal("diagram golden changed; review renderer/policy version")
		}
	}
}

func TestMissingProfileSelection(t *testing.T) {
	input := fixture(t, func(resources []classic.Resource) { resources[0].CPU = nil })
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil || result.Status != "NEEDS_INPUT" || len(result.Options) != 0 {
		t.Fatal("unresolved selection accepted", err)
	}
}

func TestHardwareSourceToVirtualTarget(t *testing.T) {
	input := fixture(t, func(resources []classic.Resource) {
		resources[0].Kind = "hardware"
		resources[0].CPU = ptr(96)
		resources[0].MemoryMB = ptr(256 * 1024)
	})
	req := &input.Requirements
	req.Selected = []string{"hardware:1", "vm:2"}
	req.PublicWorkloads = []string{"hardware:1"}
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil || result.Status != "PASS" || result.Options[0].Workloads[0].Profile != "cx3d-128x320" {
		t.Fatal("hardware-to-VSI design failed", err)
	}
	input.ProfileMapping.Facts[0].Category = "bare_metal"
	remap(t, &input)
	result, err = agent(t, config()).Generate(t.Context(), input)
	// The reference catalog resolves this request to a virtual upgrade fallback.
	// Requested category alone is not proof of a physical target.
	if err != nil || result.Status != "PASS" || result.Options[0].Workloads[0].Profile != "cx3d-176x440" {
		t.Fatal("resolved VSI fallback rejected", err)
	}

}

func TestReferenceHashBindingAndInvalidMetadata(t *testing.T) {
	input := fixture(t)
	cfg := config()
	base, err := agent(t, cfg).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sources := map[string]string{
		"rules/target_design.yaml":       "rules/target_design.yaml",
		"rules/target_design_icons.json": "rules/target_design_icons.json",
		"skills/vpc-design/SKILL.md":     "rules/SKILL.md",
	}
	for dest, src := range sources {
		data, err := packageRules.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, dest)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if dest == "skills/vpc-design/SKILL.md" {
			data = append(data, []byte("\nReviewed reference amendment.\n")...)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg.AppDir = dir
	changed, err := agent(t, cfg).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if base.InputHash == changed.InputHash || base.SkillHash == changed.SkillHash {
		t.Fatal("references not hash bound")
	}
	if err := os.WriteFile(filepath.Join(dir, "rules/target_design.yaml"), []byte("version: injected\nrules: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewAgent(t.Context(), cfg); !errors.Is(err, ErrReferences) {
		t.Fatal("invalid policy accepted", err)
	}
}

func TestIconReferenceSafety(t *testing.T) {
	safe := []byte(`<svg><defs><path id="a" d="M0 0 L1 1"/></defs><use href="#a"/></svg>`)
	if !safeSVG(safe) {
		t.Fatal("local geometry reference rejected")
	}
	for _, data := range []string{
		`<svg><g id="a"><use href="#b"/></g><g id="b"><use href="#a"/></g></svg>`,
		`<svg><use href="data:image/svg+xml;base64,AAAA"/></svg>`,
		`<svg><use href="file:///tmp/secret"/></svg>`,
	} {
		if safeSVG([]byte(data)) {
			t.Fatal("unsafe reference accepted")
		}
	}
}

func TestSavedReviewFlagsNeverApproveTarget(t *testing.T) {
	input := fixture(t)
	a := agent(t, config())
	expected, err := a.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	input.SourceDesign.RequiresReview = false
	input.ProfileMapping.RequiresReview = false
	actual, err := a.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if !actual.RequiresReview || actual.InputHash != expected.InputHash {
		t.Fatal("saved review metadata changed authorization or facts")
	}
}

func TestBundledIBMIconsAreDefault(t *testing.T) {
	refs, err := loadReferences(config())
	if err != nil {
		t.Fatal(err)
	}
	if len(refs.icons) != len(iconNames) || len(refs.warnings) != 0 {
		t.Fatalf("default icon set is incomplete: loaded=%d expected=%d warnings=%d", len(refs.icons), len(iconNames), len(refs.warnings))
	}
	result, err := agent(t, config()).Generate(t.Context(), fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range result.Options {
		// internet + cloud/region/vpc/zone/subnet + optional ACL/PGW/FIP + per-VSI SG/VSI/NIC
		count := strings.Count(option.Diagram, `<image `)
		expected := 6 + 3*len(option.Workloads)
		if option.Controls == ControlsSGAndACL {
			expected++
		}
		if option.PublicGateway {
			expected++
		}
		for _, vm := range option.Workloads {
			if vm.FloatingIP {
				expected++
			}
		}
		if count != expected {
			t.Fatalf("missing icons in %s: got=%d expected=%d", option.ID, count, expected)
		}
	}
}

func TestExplicitIconDirectoryDoesNotSilentlyUseBundle(t *testing.T) {
	cfg := config()
	cfg.IconDir = t.TempDir()
	refs, err := loadReferences(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs.icons) != 0 || len(refs.warnings) == 0 {
		t.Fatal("explicit missing assets were masked by bundled defaults")
	}
}

func TestBundledIconChecksumsAndPaths(t *testing.T) {
	data, err := packageRules.ReadFile("rules/target_design_icons.json")
	if err != nil {
		t.Fatal(err)
	}
	var original iconManifest
	if json.Unmarshal(data, &original) != nil {
		t.Fatal("invalid icon manifest")
	}
	for _, change := range []func(*iconAsset){
		func(a *iconAsset) { a.SHA256 = strings.Repeat("0", 64) },
		func(a *iconAsset) { a.Path = "svg/missing.svg" },
		func(a *iconAsset) { a.Path = "../rules/target_design_icons.json" },
	} {
		asset := original.Icons["vsi"]
		change(&asset)
		manifest := iconManifest{Source: original.Source, Revision: original.Revision, Icons: map[string]iconAsset{"vsi": asset}}
		data, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		icons, warnings, err := loadIcons("", data)
		if err != nil || len(icons) != 0 || len(warnings) == 0 {
			t.Fatal("invalid bundled asset was accepted", err)
		}
	}
}

func TestArchitectureAuthorsSGFromCommunication(t *testing.T) {
	input := fixture(t)
	input.Requirements.PublicWorkloads = nil
	input.Requirements.Ingress = []Flow{{Workloads: []string{"vm:1"}}}
	input.Requirements.Egress = []Flow{{Protocol: "tcp", Ports: Ports{443, 443}}}
	input.Requirements.InternalFlows = []InternalFlow{{From: "vm:1", To: "vm:2", Protocol: "tcp", Ports: Ports{8443, 8443}}}
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil || result.Status != "PASS" {
		t.Fatal("transport details still required", err)
	}
	if result.SecurityGroupPolicy == nil || result.SecurityGroupPolicy.DefaultAction != "deny" || len(result.SecurityGroupPolicy.Rules) == 0 {
		t.Fatal("missing authored security group policy")
	}
	for _, option := range result.Options {
		if option.DefaultSGAction != "deny" || option.SecurityPolicyStatus != "authored" {
			t.Fatal("option missing authored SG status")
		}
		if option.Controls == ControlsSGAndACL && (option.DefaultACLAction != "deny" || len(option.ACL) == 0) {
			t.Fatal("SG_AND_ACL option missing ACL rules")
		}
	}
	if !strings.Contains(result.Report, "Security group default action") {
		t.Fatal("missing SG policy explanation")
	}
}

func TestPublicWorkloadPrecedenceAndLegacyDeduplication(t *testing.T) {
	a := agent(t, config())
	for _, tt := range []struct {
		name     string
		public   []string
		status   string
		expected []string
	}{
		{"absent uses legacy", nil, "PASS", []string{"vm:2"}},
		{"explicit list wins", []string{"vm:1"}, "PASS", []string{"vm:1"}},
		{"explicit empty outbound ok", []string{}, "PASS", []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := fixture(t)
			input.Requirements.PublicWorkloads = tt.public
			input.Requirements.Ingress = []Flow{{Workloads: []string{"vm:2"}}, {Workloads: []string{"vm:2"}}}
			before := clone(input)
			result, err := a.Generate(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if result.Status != tt.status {
				t.Fatal("unexpected architecture status", result.Status)
			}
			if tt.status == "PASS" {
				if !reflect.DeepEqual(result.Requirements.PublicWorkloads, tt.expected) {
					t.Fatal("wrong public selection", result.Requirements.PublicWorkloads)
				}
				for _, o := range result.Options {
					if o.Access != AccessInboundOutbound {
						continue
					}
					for _, vm := range o.Workloads {
						if vm.FloatingIP != slices.Contains(tt.expected, vm.SourceKey) {
							t.Fatal("public selection ignored")
						}
					}
				}
			}
			if !reflect.DeepEqual(input, before) {
				t.Fatal("legacy input mutated")
			}
		})
	}
}

func TestArchitectureAuthorsPoliciesAndKeepsDraftLabels(t *testing.T) {
	input := fixture(t, func(resources []classic.Resource) { resources[1].PublicIP = "203.0.113.9" })
	cfg := config()
	cfg.MaxRules = 0
	result, err := agent(t, cfg).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	inbound := DesignSpec{}
	for _, o := range result.Options {
		if o.ID == "inbound_outbound_sg" {
			inbound = o
			break
		}
	}
	if !result.RequiresReview || inbound.Workloads[1].FloatingIP {
		t.Fatal("source public IP implied target exposure or approval")
	}
	if ruleStatus(result, "D5") != "PASS" || ruleStatus(result, "D6") != "PASS" {
		t.Fatal("security checks not authored", result.Rules)
	}
	for _, option := range result.Options {
		if option.NetworkACL == "" || option.SecurityPolicyStatus != "authored" {
			t.Fatal("missing architecture controls/status")
		}
		for _, label := range []string{"TCP/UDP", "SNAT", "DNAT", "allow tuples", "rejected custom assets", "Solid containers:"} {
			if strings.Contains(option.Diagram, label) {
				t.Fatal("technical label remains in diagram")
			}
		}
		if !strings.Contains(option.Diagram, "Proposed architecture — resources not yet created.") {
			t.Fatal("missing draft note")
		}
	}
	if result.SecurityGroupPolicy == nil || result.SecurityGroupPolicy.DefaultAction != "deny" {
		t.Fatal("missing default-deny SG policy")
	}
}

func TestPublicSelectionLimit(t *testing.T) {
	input := fixture(t)
	cfg := config()
	cfg.MaxResources = len(input.SourceDesign.Topology.Resources)
	input.Requirements.PublicWorkloads = []string{"vm:1", "vm:1", "vm:1", "vm:1"}
	if _, err := agent(t, cfg).Generate(t.Context(), input); !errors.Is(err, ErrLimit) {
		t.Fatal("unbounded public selection", err)
	}
	input.Requirements.PublicWorkloads = nil
	input.Requirements.Ingress = []Flow{{Workloads: []string{"vm:1", "vm:2", "vm:3", "vm:4"}}}
	if _, err := agent(t, cfg).Generate(t.Context(), input); !errors.Is(err, ErrLimit) {
		t.Fatal("unbounded legacy public selection", err)
	}
}

func TestLegacyRequirementsFile(t *testing.T) {
	input := fixture(t)
	input.Requirements.PublicWorkloads = nil
	input.Requirements.Ingress = []Flow{{Workloads: []string{"vm:1"}, Protocol: "tcp", Ports: Ports{443, 443}, ClientPorts: Ports{49152, 65535}, CIDRs: []string{"203.0.113.0/24"}}}
	input.Requirements.Egress = []Flow{{Workloads: []string{"vm:1", "vm:2"}, Protocol: "tcp", Ports: Ports{443, 443}, ClientPorts: Ports{49152, 65535}, CIDRs: []string{"0.0.0.0/0"}}}
	data, err := json.Marshal(input.Requirements)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal(data, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy, "public_workloads")
	data, err = json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "requirements.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var loaded Requirements
	if err := commandio.ReadJSON(path, 1<<20, &loaded); err != nil {
		t.Fatal("legacy JSON no longer readable", err)
	}
	input.Requirements = loaded
	result, err := agent(t, config()).Generate(t.Context(), input)
	if err != nil || result.Status != "PASS" {
		t.Fatal("legacy draft failed", err)
	}
	inbound := DesignSpec{}
	for _, o := range result.Options {
		if o.ID == "inbound_outbound_sg" {
			inbound = o
			break
		}
	}
	if !reflect.DeepEqual(result.Requirements.PublicWorkloads, []string{"vm:1"}) || !inbound.Workloads[0].FloatingIP || inbound.Workloads[1].FloatingIP {
		t.Fatal("legacy exposure changed")
	}
	if !strings.Contains(result.Report, "Legacy transport settings are not applied") {
		t.Fatal("legacy firewall policy was silently discarded")
	}
	if result.SecurityGroupPolicy == nil || result.SecurityGroupPolicy.DefaultAction != "deny" {
		t.Fatal("expected authored SG from communication requirements")
	}
}
