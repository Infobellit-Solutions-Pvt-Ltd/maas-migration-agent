package profilemapping

import "testing"

func TestExplicitProcessorIdentity(t *testing.T) {
	for _, tt := range []struct{ input, want string }{
		{"Xeon-4210-Cascade-Lake", "XEON4210"},
		{"AMD EPYC 7642 48-Core Processor", "EPYC7642"},
		{"Intel Xeon E5-2690 v4", "XEONE52690V4"},
		{"Xeon-Cascade-Lake", ""}, {"Xeon-CoffeeLake", ""}, {"4210", ""}, {"EPYC", ""}, {"EPYC-Rome", ""},
	} {
		if got := ProcessorIdentity(tt.input); got != tt.want {
			t.Errorf("identity %q got %q want %q", tt.input, got, tt.want)
		}
	}
}

func TestXeonESeriesIdentityAndMapping(t *testing.T) {
	for _, name := range []string{"Intel Xeon E-2174G", "Xeon E-2174G-Quadcore", "XEON-E2174G-QuadCore-CoffeeLake"} {
		if got := ProcessorIdentity(name); got != "XEONE2174G" {
			t.Errorf("identity %q = %q", name, got)
		}
	}
	mapping, err := RecommendBareMetal("XEONE2174G", 1, 4, 32, "equivalent")
	if err != nil || mapping.TargetProfile != "bx3d-8x40" {
		t.Fatalf("known E-series catalog mapping unresolved: %v %+v", err, mapping)
	}
}
