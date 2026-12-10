package sourcedesign_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/goleak"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio/icons"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func fixture() discovery.Result {
	zeroCPU, memory, cpu := 0, 4096, 8
	fraction, zero := 0.25, 0.0
	resources := []classic.Resource{
		{ID: "9007199254740993", Kind: "vm", AccountID: 77, Name: `app <primary> & "db"`, CPU: &zeroCPU, MemoryMB: &memory, OS: "Linux", OSVersion: "9", DataCenter: "dal10", PrivateIP: "10.0.0.1", VLANIDs: []string{"11", "12"}, Disks: []classic.Disk{{ID: "disk-a", CapacityGB: &fraction, Type: "local"}, {ID: "disk-b"}, {ID: "disk-c", CapacityGB: &zero}}},
		{ID: "2", Kind: "vm", AccountID: 77, Name: "VM with unknown facts"},
		{ID: "3", Kind: "hardware", AccountID: 77, CPU: &cpu, DataCenter: "dal10", VLANIDs: []string{"11"}},
		{ID: "11", Kind: "vlan", AccountID: 77, Network: "PRIVATE", SubnetIDs: []string{"21"}},
		{ID: "12", Kind: "vlan", AccountID: 77, Network: "PUBLIC", DataCenter: "dal10"},
		{ID: "21", Kind: "subnet", AccountID: 77, CIDR: "10.0.0.0/24", VLANIDs: []string{"11"}},
		{ID: "42", Kind: "storage", AccountID: 77, DataCenter: "dal10", CapacityGB: &fraction, Network: "ISCSI"},
	}
	counts := map[string]int{}
	for _, resource := range resources {
		counts[resource.Kind]++
	}
	categories := []classic.Category{}
	for _, kind := range append(classic.InventoryKinds(), "subnet") {
		categories = append(categories, classic.Category{Kind: kind, Count: counts[kind], Complete: kind != "hardware"})
	}
	return discovery.Result{AccountID: 77, Inventory: classic.Inventory{CollectedAt: time.Now(), Resources: resources, Categories: categories}, AnalysisStatus: discovery.AnalysisFailed, RequiresReview: true,
		Findings: []discovery.Finding{{Code: "model_observation", Message: "Variable model text must not reach the diagram"}}}
}

func config() sourcedesign.AgentConfig {
	return sourcedesign.AgentConfig{Timeout: 30 * time.Second, MaxResources: 5000, MaxXMLBytes: 10 << 20}
}

func newAgent(t *testing.T, deps sourcedesign.AgentDependencies, cfg sourcedesign.AgentConfig) *sourcedesign.Agent {
	t.Helper()
	agent, err := sourcedesign.NewAgent(t.Context(), deps, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return agent
}

func defaultDependencies() sourcedesign.AgentDependencies {
	return sourcedesign.AgentDependencies{Builder: sourcedesign.NewBuilder(), Renderer: drawio.NewRenderer()}
}

func TestGenerateScopesDiagramToSelectedVMs(t *testing.T) {
	t.Parallel()
	input := fixture()
	cpu, mem := 2, 4096
	// Second selectable VM on the same private VLAN; rename unknown-facts VM for assertions.
	input.Inventory.Resources = append(input.Inventory.Resources, classic.Resource{
		ID: "222", Kind: "vm", AccountID: 77, Name: "app-b", DataCenter: "dal10",
		CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.0.0.2", VLANIDs: []string{"11"},
	})
	for i := range input.Inventory.Resources {
		if input.Inventory.Resources[i].ID == "2" {
			input.Inventory.Resources[i].Name = "other-vm"
			input.Inventory.Resources[i].PrivateIP = "10.0.0.9"
			input.Inventory.Resources[i].VLANIDs = []string{"12"}
		}
		if input.Inventory.Resources[i].ID == "9007199254740993" {
			input.Inventory.Resources[i].Name = "app-a"
		}
	}
	for i := range input.Inventory.Categories {
		if input.Inventory.Categories[i].Kind == "vm" {
			input.Inventory.Categories[i].Count = 3
		}
	}
	cfg := config()
	cfg.SelectedVMIDs = []string{"9007199254740993", "222"}
	result, err := newAgent(t, defaultDependencies(), cfg).Generate(t.Context(), input)
	if err != nil {
		t.Fatalf("Generate with selected VMs: %v", err)
	}
	if len(result.SelectedVMIDs) != 2 {
		t.Fatalf("selected_vm_ids not on result: %v", result.SelectedVMIDs)
	}
	foundOther := false
	for _, r := range result.Topology.Resources {
		if r.Kind == "vm" && r.ID == "2" {
			foundOther = true
		}
	}
	if !foundOther {
		t.Fatal("Result.Topology must keep unselected VM for handoff")
	}
	xml := result.Artifact.XML
	if !strings.Contains(xml, "app-a") || !strings.Contains(xml, "app-b") {
		t.Fatal("diagram missing selected VMs")
	}
	if strings.Contains(xml, "other-vm") {
		t.Fatal("diagram must not include unselected VM")
	}
	if !strings.Contains(xml, `id="managed-services"`) {
		t.Fatal("managed-services page must still exist")
	}
}

func TestGenerateObservedDraft(t *testing.T) {
	t.Parallel()
	input := fixture()
	before, _ := json.Marshal(input)
	agent := newAgent(t, defaultDependencies(), config())
	result, err := agent.Generate(t.Context(), input)
	if err != nil || !result.RequiresReview || len(result.InputHash) != 64 || len(result.Artifact.SHA256) != 64 || len(result.Artifact.RulesSHA256) != 64 || result.Artifact.RendererVersion == "" {
		t.Fatalf("Generate failed or omitted draft/provenance: %v", err)
	}
	if len(result.Topology.Resources) != 6 || len(result.Topology.Relationships) != 3 {
		t.Fatalf("lost facts: resources=%d relationships=%d", len(result.Topology.Resources), len(result.Topology.Relationships))
	}
	if len(result.Findings) == 0 || len(result.Topology.Findings) == 0 {
		t.Fatal("JSON findings were discarded")
	}
	for _, text := range []string{"Findings and evidence gaps", `id="findings"`, "storage_unassociated", "Workload access has not been tested"} {
		if strings.Contains(result.Artifact.XML, text) {
			t.Fatalf("diagnostic panel text rendered: %s", text)
		}
	}
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("source design modified discovery input")
	}
	for _, expected := range []string{"0.25 GB", "0 GB", "not discovered GB", "0 vCPU | 4 GB", "9007199254740993", "Datacenter unknown", "Awaiting review"} {
		if !strings.Contains(result.Artifact.XML, expected) {
			t.Errorf("artifact missing preserved fact/annotation %q", expected)
		}
	}
	if !strings.Contains(result.Artifact.XML, "&lt;primary&gt;") || !strings.Contains(result.Artifact.XML, "&amp;") || strings.Contains(result.Artifact.XML, input.Findings[0].Message) || strings.Contains(result.Artifact.XML, "<script") {
		t.Fatal("labels not escaped or model prose influenced artifact")
	}
	var parsed struct{ XMLName xml.Name }
	if xml.Unmarshal([]byte(result.Artifact.XML), &parsed) != nil || parsed.XMLName.Local != "mxfile" {
		t.Fatal("not valid Draw.io XML")
	}
	for _, edge := range result.Topology.Relationships {
		if edge.From == "storage:42" || edge.To == "storage:42" {
			t.Fatal("invented network-storage attachment")
		}
	}
}

func TestDeterministicAcrossOrderingAndConcurrentRuns(t *testing.T) {
	t.Parallel()
	agent := newAgent(t, defaultDependencies(), config())
	baseline, err := agent.Generate(t.Context(), fixture())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for seed := range 12 {
		wg.Go(func() {
			input := fixture()
			input.Inventory.CollectedAt = time.Time{}
			input.AnalysisStatus = discovery.AnalysisCompleted
			input.RequiresReview = false
			input.Findings = []discovery.Finding{{Message: "Another model narrative"}}
			random := rand.New(rand.NewSource(int64(seed)))
			random.Shuffle(len(input.Inventory.Resources), func(i, j int) {
				input.Inventory.Resources[i], input.Inventory.Resources[j] = input.Inventory.Resources[j], input.Inventory.Resources[i]
			})
			random.Shuffle(len(input.Inventory.Categories), func(i, j int) {
				input.Inventory.Categories[i], input.Inventory.Categories[j] = input.Inventory.Categories[j], input.Inventory.Categories[i]
			})
			for i := range input.Inventory.Resources {
				r := &input.Inventory.Resources[i]
				random.Shuffle(len(r.VLANIDs), func(i, j int) { r.VLANIDs[i], r.VLANIDs[j] = r.VLANIDs[j], r.VLANIDs[i] })
				random.Shuffle(len(r.Disks), func(i, j int) { r.Disks[i], r.Disks[j] = r.Disks[j], r.Disks[i] })
			}
			result, err := agent.Generate(t.Context(), input)
			if err != nil || result.InputHash != baseline.InputHash || result.Artifact != baseline.Artifact || !reflect.DeepEqual(result.Topology, baseline.Topology) {
				t.Errorf("seed=%d produced different canonical result: %v", seed, err)
			}
		})
	}
	wg.Wait()
}

func TestRulesAndWorkingDirectoryCannotChangeOutput(t *testing.T) {
	agent := newAgent(t, defaultDependencies(), config())
	baseline, err := agent.Generate(t.Context(), fixture())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	path := filepath.Join(t.TempDir(), "rules.md")
	if err := os.WriteFile(path, []byte("Unreviewed replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOURCE_ARCHITECTURE_RULES_PATH", path)
	result, err := agent.Generate(t.Context(), fixture())
	if err != nil || result.Artifact != baseline.Artifact {
		t.Fatal("runtime rules path/CWD affected embedded generation")
	}
}

func TestRejectsInvalidFacts(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"account", "resource conflict", "category conflict", "disk conflict", "negative capacity", "nonfinite capacity", "negative memory", "unknown category", "XML control character", "invalid UTF8"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			input := fixture()
			switch name {
			case "account":
				input.Inventory.Resources[0].AccountID = 88
			case "resource conflict":
				copy := input.Inventory.Resources[0]
				copy.Name = "conflicting identity"
				input.Inventory.Resources = append(input.Inventory.Resources, copy)
			case "category conflict":
				copy := input.Inventory.Categories[0]
				copy.Count++
				input.Inventory.Categories = append(input.Inventory.Categories, copy)
			case "disk conflict":
				copy := input.Inventory.Resources[0].Disks[0]
				copy.Type = "conflicting disk"
				input.Inventory.Resources[0].Disks = append(input.Inventory.Resources[0].Disks, copy)
			case "negative capacity":
				value := -1.0
				input.Inventory.Resources[0].CapacityGB = &value
			case "nonfinite capacity":
				value := math.NaN()
				input.Inventory.Resources[0].CapacityGB = &value
			case "negative memory":
				value := -1
				input.Inventory.Resources[0].MemoryMB = &value
			case "unknown category":
				input.Inventory.Resources[0].Kind = "unsupported"
			case "XML control character":
				input.Inventory.Resources[0].Name = "invalid\x01label"
			case "invalid UTF8":
				input.Inventory.Resources[0].Name = string([]byte{0xff})
			}
			agent := newAgent(t, defaultDependencies(), config())
			result, err := agent.Generate(t.Context(), input)
			if !errors.Is(err, sourcedesign.ErrInvalidInput) || result.Artifact.XML != "" || !result.RequiresReview {
				t.Fatalf("invalid facts=%s error=%v", name, err)
			}
		})
	}
}

func TestMissingReferencesAreVisibleAndNotInferred(t *testing.T) {
	t.Parallel()
	input := fixture()
	input.Inventory.Resources[0].VLANIDs = []string{"absent"}
	input.Inventory.Categories = nil
	agent := newAgent(t, defaultDependencies(), config())
	result, err := agent.Generate(t.Context(), input)
	if err != nil || !hasFinding(result.Findings, "missing_reference") || !hasFinding(result.Findings, "inventory_incomplete") {
		t.Fatalf("missing topology did not produce draft findings: %v", err)
	}
	for _, edge := range result.Topology.Relationships {
		if edge.To == "vlan:absent" {
			t.Fatal("fabricated VLAN target")
		}
	}
	input.Inventory.Resources = nil
	result, err = agent.Generate(t.Context(), input)
	if err != nil || !hasFinding(result.Findings, "no_resources") {
		t.Fatalf("empty partial inventory did not remain visible: %v", err)
	}
}

type builderFunc func(context.Context, classic.Inventory) (sourcedesign.Topology, error)

func (f builderFunc) Build(ctx context.Context, inventory classic.Inventory) (sourcedesign.Topology, error) {
	return f(ctx, inventory)
}

type rendererFunc func(context.Context, sourcedesign.Topology) (sourcedesign.Artifact, error)

func (f rendererFunc) Render(ctx context.Context, topology sourcedesign.Topology) (sourcedesign.Artifact, error) {
	return f(ctx, topology)
}

func TestStageOrderAndFailureIsolation(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"none", "builder", "renderer", "invented topology"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			steps := []string{}
			deps := sourcedesign.AgentDependencies{
				Builder: builderFunc(func(ctx context.Context, input classic.Inventory) (sourcedesign.Topology, error) {
					steps = append(steps, "builder")
					if failure == "builder" {
						input.Resources[0].Name = "should not mutate original"
						return sourcedesign.Topology{}, errors.New("private-provider-body")
					}
					topology, err := sourcedesign.NewBuilder().Build(ctx, input)
					if failure == "invented topology" {
						topology.Resources[0].Name = "model invented value"
					}
					return topology, err
				}),
				Renderer: rendererFunc(func(ctx context.Context, topology sourcedesign.Topology) (sourcedesign.Artifact, error) {
					steps = append(steps, "renderer")
					if failure == "renderer" {
						return sourcedesign.Artifact{}, errors.New("private-renderer-body")
					}
					artifact, err := drawio.NewRenderer().Render(ctx, topology)
					topology.Resources[0].Name = "renderer mutation must stay private"
					return artifact, err
				}),
			}
			input := fixture()
			before, _ := json.Marshal(input)
			agent := newAgent(t, deps, config())
			result, err := agent.Generate(t.Context(), input)
			after, _ := json.Marshal(input)
			if string(before) != string(after) {
				t.Fatal("dependency mutated discovery input")
			}
			if failure == "none" {
				if err != nil || !reflect.DeepEqual(steps, []string{"builder", "renderer"}) || result.Topology.Resources[0].Name == "renderer mutation must stay private" {
					t.Fatalf("wrong orchestration result: %v", err)
				}
				return
			}
			if err == nil || strings.Contains(err.Error(), "private-") || result.Artifact.XML != "" {
				t.Fatal("failure exposed raw details or a successful artifact")
			}
			if (failure == "builder" || failure == "invented topology") && !reflect.DeepEqual(steps, []string{"builder"}) {
				t.Fatal("failed build advanced to renderer")
			}
		})
	}
}

func TestArtifactValidationRejectsBrokenXMLAndReferences(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"malformed", "duplicate ID", "missing parent", "parent cycle", "missing target", "invented resource", "DOCTYPE", "HTML style", "remote image", "unreviewed SVG", "rules hash", "artifact hash"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			deps := defaultDependencies()
			deps.Renderer = rendererFunc(func(ctx context.Context, topology sourcedesign.Topology) (sourcedesign.Artifact, error) {
				artifact, err := drawio.NewRenderer().Render(ctx, topology)
				if err != nil {
					return artifact, err
				}
				switch name {
				case "malformed":
					artifact.XML = "<mxfile"
				case "duplicate ID":
					artifact.XML = strings.Replace(artifact.XML, `id="1"`, `id="0"`, 1)
				case "missing parent":
					artifact.XML = strings.Replace(artifact.XML, `parent="1"`, `parent="absent"`, 1)
				case "parent cycle":
					artifact.XML = strings.Replace(artifact.XML, `id="draft" parent="1"`, `id="draft" parent="draft"`, 1)
				case "missing target":
					artifact.XML = regexp.MustCompile(`target="[^"]+"`).ReplaceAllString(artifact.XML, `target="absent"`)
				case "invented resource":
					artifact.XML = strings.Replace(artifact.XML, `data-resource-key="vm:2"`, `data-resource-key="vm:invented"`, 1)
				case "DOCTYPE":
					artifact.XML = strings.Replace(artifact.XML, "<mxfile", "<!DOCTYPE mxfile SYSTEM 'https://example.invalid/secret'><mxfile", 1)
				case "HTML style":
					artifact.XML = strings.Replace(artifact.XML, "html=0", "html=1", 1)
				case "remote image":
					artifact.XML = regexp.MustCompile(`image=data:image/svg\+xml,[^;]+;`).ReplaceAllString(artifact.XML, "image=https://example.invalid/icon.svg;")
				case "unreviewed SVG":
					artifact.XML = regexp.MustCompile(`image=data:image/svg\+xml,[^;]+;`).ReplaceAllString(artifact.XML, "image=data:image/svg+xml,PHN2Zy8+;")
				case "rules hash":
					artifact.RulesSHA256 = strings.Repeat("0", 64)
				case "artifact hash":
					artifact.SHA256 = strings.Repeat("0", 64)
				}
				if name != "artifact hash" {
					hash := sha256.Sum256([]byte(artifact.XML))
					artifact.SHA256 = hex.EncodeToString(hash[:])
				}
				return artifact, nil
			})
			agent := newAgent(t, deps, config())
			result, err := agent.Generate(t.Context(), fixture())
			if !errors.Is(err, sourcedesign.ErrInvalidArtifact) || result.Artifact.XML != "" {
				t.Fatalf("invalid artifact=%s error=%v", name, err)
			}
		})
	}
}

func TestLimitsAndConfiguration(t *testing.T) {
	t.Parallel()
	for _, cfg := range []sourcedesign.AgentConfig{{}, {Timeout: time.Second, MaxResources: 1}, {MaxResources: 1, MaxXMLBytes: 1}} {
		if _, err := sourcedesign.NewAgent(t.Context(), defaultDependencies(), cfg); !errors.Is(err, sourcedesign.ErrInvalidInput) {
			t.Fatal("accepted unbounded config")
		}
	}
	for _, name := range []string{"resources", "XML bytes"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := config()
			if name == "resources" {
				cfg.MaxResources = 1
			} else {
				cfg.MaxXMLBytes = 1
			}
			result, err := newAgent(t, defaultDependencies(), cfg).Generate(t.Context(), fixture())
			if !errors.Is(err, sourcedesign.ErrLimit) || result.Artifact.XML != "" {
				t.Fatalf("limit=%s error=%v", name, err)
			}
		})
	}
}

func TestCancellationAndTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deps := defaultDependencies()
		deps.Builder = builderFunc(func(ctx context.Context, _ classic.Inventory) (sourcedesign.Topology, error) {
			<-ctx.Done()
			return sourcedesign.Topology{}, ctx.Err()
		})
		deps.Renderer = rendererFunc(func(context.Context, sourcedesign.Topology) (sourcedesign.Artifact, error) {
			t.Error("canceled build advanced to renderer")
			return sourcedesign.Artifact{}, nil
		})
		cfg := config()
		cfg.Timeout = time.Second
		agent := newAgent(t, deps, cfg)
		result, err := agent.Generate(t.Context(), fixture())
		if !errors.Is(err, context.DeadlineExceeded) || result.Artifact.XML != "" {
			t.Fatalf("timeout result=%v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := agent.Generate(ctx, fixture()); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation result=%v", err)
		}
		if _, err := drawio.NewRenderer().Render(ctx, sourcedesign.Topology{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("renderer cancellation=%v", err)
		}
	})
}

func TestResourceCardsUseEmbeddedArchitectureIcons(t *testing.T) {
	t.Parallel()
	input := fixture()
	result, err := newAgent(t, defaultDependencies(), config()).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	type diagramCell struct {
		ID       string `xml:"id,attr"`
		Parent   string `xml:"parent,attr"`
		Resource string `xml:"data-resource-key,attr"`
		Style    string `xml:"style,attr"`
	}
	var document struct {
		Cells []diagramCell `xml:"diagram>mxGraphModel>root>mxCell"`
	}
	if err := xml.Unmarshal([]byte(result.Artifact.XML), &document); err != nil {
		t.Fatal(err)
	}
	resources := map[string]string{}
	for _, cell := range document.Cells {
		if cell.Resource != "" {
			resources[cell.ID] = cell.Resource
		}
	}
	seen := map[string]bool{}
	for _, cell := range document.Cells {
		if !strings.Contains(cell.Style, "shape=image;") {
			continue
		}
		key, exists := resources[cell.Parent]
		if !exists {
			// Decorative Block Storage plates are icon+label siblings without a resource key.
			continue
		}
		if seen[cell.Parent] {
			t.Fatal("icon must belong to exactly one resource card")
		}
		kind, _, _ := strings.Cut(key, ":")
		if !strings.Contains(cell.Style, "image="+icons.ForResource(kind)+";") {
			t.Fatal("incorrect category icon")
		}
		seen[cell.Parent] = true
	}
	views, err := sourcedesign.ResourceViews(t.Context(), result.Topology)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(views) {
		t.Fatal("missing resource icons")
	}
	if result.Artifact.RendererVersion != "source-design-drawio-v11" {
		t.Fatal("renderer version not updated")
	}
}

func hasFinding(findings []sourcedesign.Finding, code string) bool {
	for _, finding := range findings {
		if finding.Code == code {
			return true
		}
	}
	return false
}
