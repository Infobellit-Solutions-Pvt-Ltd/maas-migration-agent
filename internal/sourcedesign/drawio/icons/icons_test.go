package icons

import (
	"encoding/base64"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func TestEmbeddedResourceIcons(t *testing.T) {
	for _, kind := range []string{"vm", "hardware", "vlan", "subnet", "storage", "router", "gateway", "adc", "load_balancer", "firewall", "managed_service"} {
		t.Run(kind, func(t *testing.T) {
			image := ForResource(kind)
			if !IsReviewed(image) {
				t.Fatal("resource has no reviewed icon")
			}
			encoded, ok := strings.CutPrefix(image, "data:image/svg+xml,")
			if !ok {
				t.Fatal("not a Draw.io embedded SVG")
			}
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			decoder := xml.NewDecoder(strings.NewReader(string(data)))
			rootSeen := false
			for {
				token, err := decoder.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				switch token := token.(type) {
				case xml.StartElement:
					if !rootSeen {
						if token.Name.Local != "svg" {
							t.Fatal("not SVG")
						}
						rootSeen = true
					}
					switch token.Name.Local {
					case "script", "foreignObject", "image", "use", "style":
						t.Fatalf("unreviewed active element %s", token.Name.Local)
					}
					for _, attr := range token.Attr {
						if strings.HasPrefix(strings.ToLower(attr.Name.Local), "on") || attr.Name.Local == "href" || strings.Contains(strings.ToLower(attr.Value), "url(") {
							t.Fatal("external or active SVG content")
						}
					}
				case xml.Directive:
					t.Fatal("unexpected XML directive")
				}
			}
			if !rootSeen {
				t.Fatal("empty icon")
			}
		})
	}
	if ForResource("vm") == ForResource("hardware") || ForResource("storage") == ForResource("vlan") {
		t.Fatal("incorrect category mapping")
	}
	if ForResource("unsupported") != "" {
		t.Fatal("inferred unsupported role")
	}
	for _, image := range []string{"", "https://example.invalid/icon.svg", "data:image/svg+xml," + base64.StdEncoding.EncodeToString([]byte(`<svg/>`)), ForResource("vm") + "x"} {
		if IsReviewed(image) {
			t.Fatal("accepted unreviewed image")
		}
	}
}
