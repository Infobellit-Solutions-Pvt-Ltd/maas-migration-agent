package targetdesign

import (
	"encoding/json"
	"testing"
)

func TestDecodeGenerateResultPreservesDiagramBodies(t *testing.T) {
	in := Result{
		Status: "PASS",
		Options: []DesignSpec{{
			ID:          "outbound_only_sg",
			Diagram:     "<svg>keep-me</svg>",
			Drawio:      `<mxfile><diagram id="x"/></mxfile>`,
			DiagramHash: "hash-svg",
			DrawioHash:  "hash-dio",
		}},
	}
	got, err := decodeGenerateResult(in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Options[0].Diagram != in.Options[0].Diagram || got.Options[0].Drawio != in.Options[0].Drawio {
		t.Fatalf("type-assert path lost diagram bodies: diagram=%q drawio=%q", got.Options[0].Diagram, got.Options[0].Drawio)
	}

	ptr, err := decodeGenerateResult(&in)
	if err != nil {
		t.Fatal(err)
	}
	if ptr.Options[0].Diagram == "" || ptr.Options[0].Drawio == "" {
		t.Fatal("*Result path lost diagram bodies")
	}

	// json:"-" strips bodies on marshal — map-shaped decode must not be the only path.
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var asMap map[string]any
	if err := json.Unmarshal(b, &asMap); err != nil {
		t.Fatal(err)
	}
	stripped, err := decodeGenerateResult(asMap)
	if err != nil {
		t.Fatal(err)
	}
	if stripped.Options[0].Diagram != "" || stripped.Options[0].Drawio != "" {
		t.Fatal("expected JSON path to drop json:\"-\" bodies")
	}
	if stripped.Options[0].DiagramHash != "hash-svg" {
		t.Fatalf("hash should survive JSON path, got %q", stripped.Options[0].DiagramHash)
	}
}
