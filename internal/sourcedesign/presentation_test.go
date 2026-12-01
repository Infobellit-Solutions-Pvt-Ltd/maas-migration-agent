package sourcedesign_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
)

type presentationCell struct {
	ID           string `xml:"id,attr"`
	Parent       string `xml:"parent,attr"`
	Resource     string `xml:"data-resource-key,attr"`
	View         string `xml:"data-view-key,attr"`
	VLAN         string `xml:"data-vlan-id,attr"`
	Relationship string `xml:"data-relationship-kind,attr"`
	Source       string `xml:"source,attr"`
	Target       string `xml:"target,attr"`
	Style        string `xml:"style,attr"`
	Value        string `xml:"value,attr"`
}
type presentationPage struct {
	ID    string             `xml:"id,attr"`
	Name  string             `xml:"name,attr"`
	Cells []presentationCell `xml:"mxGraphModel>root>mxCell"`
}
type presentationDocument struct {
	Pages []presentationPage `xml:"diagram"`
}

func presentationFixture() discovery.Result {
	input := fixture()
	input.Inventory.Resources = append(input.Inventory.Resources, classic.Resource{Kind: "managed_service", ID: "service", Name: "database", ManagedService: &classic.ManagedService{CloudAccountID: "account", Region: "us-south", CRN: "crn-service", ServiceID: "database", Type: "service_instance"}})
	for i := range input.Inventory.Categories {
		if input.Inventory.Categories[i].Kind == "managed_service" {
			input.Inventory.Categories[i].Count = 1
		}
	}
	return input
}

func TestPresentationPagesViewsAndMembershipEndpoints(t *testing.T) {
	input := presentationFixture()
	result, err := newAgent(t, defaultDependencies(), config()).Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	var document presentationDocument
	if xml.Unmarshal([]byte(result.Artifact.XML), &document) != nil || len(document.Pages) != 2 {
		t.Fatal("expected two pages")
	}
	if document.Pages[0].Name != "Classic Architecture" || document.Pages[1].Name != "Managed Services" {
		t.Fatal("wrong page names")
	}
	views := map[string]int{}
	memberships := 0
	for index, page := range document.Pages {
		cells := map[string]presentationCell{}
		for _, cell := range page.Cells {
			cells[cell.ID] = cell
		}
		for _, cell := range page.Cells {
			if cell.Resource != "" {
				managed := strings.HasPrefix(cell.Resource, "managed_service:")
				if managed != (index == 1) {
					t.Fatal("resource is on the wrong page")
				}
				views[cell.Resource]++
				if strings.HasPrefix(cell.View, "vlan:") && cells[cell.Parent].VLAN != strings.TrimPrefix(cell.View, "vlan:") {
					t.Fatal("view is outside its VLAN context")
				}
			}
			if cell.Relationship == "vlan_membership" && strings.HasPrefix(cells[cell.Source].Resource, "vm:") {
				if cells[cell.Source].View != cells[cell.Target].Resource {
					t.Fatal("membership edge uses the wrong view")
				}
				memberships++
			}
		}
	}
	if views["vm:9007199254740993"] != 2 || views["managed_service:service"] != 1 || memberships != 2 {
		t.Fatal("wrong presentation multiplicity")
	}
	if len(result.Topology.Resources) != 7 {
		t.Fatal("views changed canonical resource count")
	}
	for _, text := range []string{"IBM Public Network / Internet — context", "IBM Private Network / Backbone — context", "Same resource", "#1192e8", "#198038", "Datacenter unknown"} {
		if !strings.Contains(result.Artifact.XML, text) {
			t.Fatalf("missing presentation feature %s", text)
		}
	}
}

func TestPresentationValidatorRejectsInventedOrMissingViews(t *testing.T) {
	cases := []string{"invented view", "missing view metadata", "wrong VLAN context", "wrong page", "missing page", "duplicate relationship", "wrong endpoint view"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			deps := defaultDependencies()
			deps.Renderer = rendererFunc(func(ctx context.Context, topology sourcedesign.Topology) (sourcedesign.Artifact, error) {
				artifact, err := drawio.NewRenderer().Render(ctx, topology)
				if err != nil {
					return artifact, err
				}
				var document presentationDocument
				if xml.Unmarshal([]byte(artifact.XML), &document) != nil {
					t.Fatal("parse failed")
				}
				switch name {
				case "invented view":
					artifact.XML = strings.Replace(artifact.XML, `data-view-key="vlan:11"`, `data-view-key="vlan:invented"`, 1)
				case "missing view metadata":
					artifact.XML = strings.Replace(artifact.XML, `data-view-key="vlan:11"`, ``, 1)
				case "wrong VLAN context":
					artifact.XML = strings.Replace(artifact.XML, `data-vlan-id="11"`, `data-vlan-id="12"`, 1)
				case "wrong page":
					artifact.XML = strings.Replace(artifact.XML, `id="classic-source"`, `id="managed-services"`, 1)
				case "missing page":
					start := strings.LastIndex(artifact.XML, "<diagram ")
					artifact.XML = artifact.XML[:start] + "</mxfile>"
				case "duplicate relationship":
					start := strings.Index(artifact.XML, `<mxCell id="edge-`)
					end := start + strings.Index(artifact.XML[start:], "</mxCell>") + len("</mxCell>")
					duplicate := strings.Replace(artifact.XML[start:end], `id="edge-`, `id="edge-duplicate-`, 1)
					artifact.XML = artifact.XML[:end] + duplicate + artifact.XML[end:]
				case "wrong endpoint view":
					ids := map[string]string{}
					for _, cell := range document.Pages[0].Cells {
						if cell.Resource == "vm:9007199254740993" {
							ids[cell.View] = cell.ID
						}
					}
					artifact.XML = strings.ReplaceAll(artifact.XML, `source="`+ids["vlan:11"]+`"`, `source="`+ids["vlan:12"]+`"`)
				}
				sum := sha256.Sum256([]byte(artifact.XML))
				artifact.SHA256 = hex.EncodeToString(sum[:])
				return artifact, nil
			})
			result, err := newAgent(t, deps, config()).Generate(t.Context(), fixture())
			if !errors.Is(err, sourcedesign.ErrInvalidArtifact) || result.Artifact.XML != "" {
				t.Fatalf("mutation %s accepted: %v", name, err)
			}
		})
	}
}

func TestCrossPageEdgeRejected(t *testing.T) {
	deps := defaultDependencies()
	deps.Renderer = rendererFunc(func(ctx context.Context, topology sourcedesign.Topology) (sourcedesign.Artifact, error) {
		artifact, err := drawio.NewRenderer().Render(ctx, topology)
		if err != nil {
			return artifact, err
		}
		var document presentationDocument
		if xml.Unmarshal([]byte(artifact.XML), &document) != nil {
			t.Fatal("parse failed")
		}
		target := ""
		for _, cell := range document.Pages[1].Cells {
			if cell.Resource != "" {
				target = cell.ID
				break
			}
		}
		for _, cell := range document.Pages[0].Cells {
			if cell.Relationship != "" {
				artifact.XML = strings.Replace(artifact.XML, `target="`+cell.Target+`"`, `target="`+target+`"`, 1)
				break
			}
		}
		sum := sha256.Sum256([]byte(artifact.XML))
		artifact.SHA256 = hex.EncodeToString(sum[:])
		return artifact, nil
	})
	result, err := newAgent(t, deps, config()).Generate(t.Context(), presentationFixture())
	if !errors.Is(err, sourcedesign.ErrInvalidArtifact) || result.Artifact.XML != "" {
		t.Fatal("cross-page edge accepted")
	}
}

func TestViewExpansionLimitAndCancellation(t *testing.T) {
	topology := sourcedesign.Topology{}
	ids := []string{}
	for i := 0; i < 201; i++ {
		id := strconv.Itoa(i + 1)
		ids = append(ids, id)
		topology.Resources = append(topology.Resources, classic.Resource{Kind: "vlan", ID: id})
	}
	for i := 0; i < 100; i++ {
		topology.Resources = append(topology.Resources, classic.Resource{Kind: "vm", ID: strconv.Itoa(i + 1), VLANIDs: ids})
	}
	if _, err := sourcedesign.ResourceViews(t.Context(), topology); !errors.Is(err, sourcedesign.ErrLimit) {
		t.Fatal("unbounded view expansion")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := sourcedesign.ResourceViews(ctx, topology); !errors.Is(err, context.Canceled) {
		t.Fatal("view expansion ignored cancellation")
	}
}
