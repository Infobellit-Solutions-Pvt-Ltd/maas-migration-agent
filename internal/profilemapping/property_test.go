package profilemapping

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"pgregory.net/rapid"
)

func TestScoreReadinessProperties(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		osName := rapid.SampledFrom([]string{"Ubuntu", "Red Hat Enterprise Linux", "ObscureOS", ""}).Draw(rt, "os")
		osVer := rapid.SampledFrom([]string{"22.04", "9.4", ""}).Draw(rt, "osVer")
		hasDisk := rapid.Bool().Draw(rt, "hasDisk")
		hasBootFact := rapid.Bool().Draw(rt, "hasBootFact")
		bootMode := rapid.SampledFrom([]string{"bios", "uefi", ""}).Draw(rt, "bootMode")
		hasSubnet := rapid.Bool().Draw(rt, "hasSubnet")

		gb := 100.0
		res := classic.Resource{
			Kind:      "vm",
			ID:        "vm-1",
			OS:        osName,
			OSVersion: osVer,
			PrivateIP: "10.0.0.10",
			VLANIDs:   []string{"100"},
		}
		if hasSubnet {
			res.SubnetIDs = []string{"sub-1"}
		}
		if hasDisk {
			res.Disks = []classic.Disk{{ID: "disk-1", CapacityGB: &gb}}
		}
		var facts []WorkloadFacts
		if hasBootFact {
			facts = []WorkloadFacts{{ResourceKind: "vm", ResourceID: "vm-1", BootDiskID: "disk-1", BootMode: bootMode}}
		}

		got, hash, err := ScoreReadiness([]classic.Resource{res}, facts, []string{"vm-1"})
		if err != nil {
			rt.Fatalf("unexpected error: %v", err)
		}
		if hash == "" || len(got) != 1 {
			rt.Fatalf("invalid result: hash=%q len=%d", hash, len(got))
		}
		r := got[0]
		if r.Score < 0 || r.Score > 100 {
			rt.Fatalf("score out of bounds [0,100]: %d", r.Score)
		}

		hasFail, hasWarn := false, false
		for _, c := range r.Checks {
			if c.Status == CheckFAIL {
				hasFail = true
			}
			if c.Status == CheckWARN {
				hasWarn = true
			}
		}
		switch {
		case hasFail && r.Status != ReadinessNotReady:
			rt.Fatalf("FAIL check must produce NOT_READY, got %s", r.Status)
		case !hasFail && hasWarn && r.Status != ReadinessReadyWithWarn:
			rt.Fatalf("WARN-only checks must produce READY_WITH_WARNINGS, got %s", r.Status)
		case !hasFail && !hasWarn && r.Status != ReadinessReady:
			rt.Fatalf("all-PASS checks must produce READY, got %s", r.Status)
		}
	})
}
