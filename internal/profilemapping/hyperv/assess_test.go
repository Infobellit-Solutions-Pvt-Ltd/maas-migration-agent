package hyperv

import (
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func ptr[T any](v T) *T { return &v }

func readyVM(id string) sdvmware.Entity {
	return sdvmware.Entity{
		ID: id, Kind: sdvmware.KindVM, Name: id,
		CPU: ptr(4), MemoryMiB: ptr(8192),
		GuestOS: "Microsoft Windows Server 2019", Firmware: "efi",
		Architecture: "x86_64", SecureBoot: ptr(true), SecureBootKnown: true,
		SnapshotCount: ptr(0), PassthroughDevices: ptr(0), VMwareFactsKnown: true,
		Disks: []inventory.Disk{{
			ID: "disk0", CapacityGB: ptr(80.0), Controller: "scsi", Boot: true,
		}},
		NICs: []inventory.NIC{{
			ID: "nic0", Network: "VM Network", AdapterType: "vmxnet3", Connected: true,
			Addresses: []string{"10.0.0.10"}, VLANID: ptr(10),
		}},
	}
}

func checkOf(t *testing.T, r stageagent.ReadinessRowDTO, category string) stageagent.ReadinessCheckDTO {
	t.Helper()
	for _, c := range r.Checks {
		if c.Category == category {
			return c
		}
	}
	t.Fatalf("missing category %s", category)
	return stageagent.ReadinessCheckDTO{}
}

func gapCodes(res Result) map[string]bool {
	out := map[string]bool{}
	for _, g := range res.Gaps {
		out[g.Code] = true
	}
	return out
}

func TestLoadCatalog(t *testing.T) {
	cat, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cat.CatalogHash == "" || cat.RulesHash == "" {
		t.Fatal("catalog hashes missing")
	}
	for _, id := range []string{"hyperv-gen1-windows", "hyperv-gen2-windows", "hyperv-gen1-linux", "hyperv-gen2-linux"} {
		found := false
		for _, p := range cat.Profiles {
			if p.ID == id {
				found = true
			}
		}
		if !found {
			t.Fatalf("profile %s missing", id)
		}
	}
	for _, catName := range []string{"OS", "DISK", "BOOT", "NETWORK", "WORKLOAD"} {
		if cat.Weights[catName] == 0 {
			t.Fatalf("weight %s missing", catName)
		}
	}
}

func TestAssessReadyUEFIWindows(t *testing.T) {
	res, err := Assess(Input{Entities: []sdvmware.Entity{readyVM("a")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mappings) != 1 || len(res.Readiness) != 1 {
		t.Fatalf("mappings=%d readiness=%d", len(res.Mappings), len(res.Readiness))
	}
	row := res.Mappings[0]
	if row.HyperVTarget == nil || row.HyperVTarget.ProfileID != "hyperv-gen2-windows" {
		t.Fatalf("target=%+v gaps=%+v", row.HyperVTarget, res.Gaps)
	}
	if row.VSITarget != nil {
		t.Fatal("hyper-v row carries vsi target")
	}
	if row.HyperVTarget.Generation != 2 || !row.HyperVTarget.SecureBoot {
		t.Fatalf("generation/secure boot = %+v", row.HyperVTarget)
	}
	if row.HyperVTarget.VCPUs != 4 || row.HyperVTarget.MemoryMiB != 8192 {
		t.Fatalf("shape not preserved: %+v", row.HyperVTarget)
	}
	if row.HyperVTarget.Disks[0].Format != "vhdx" || row.HyperVTarget.Disks[0].Conversion != "vmdk_to_vhdx" {
		t.Fatalf("disk mapping = %+v", row.HyperVTarget.Disks[0])
	}
	if row.HyperVTarget.NICs[0].SwitchRequirement == "" {
		t.Fatal("switch requirement missing")
	}
	if res.Readiness[0].Status != Ready {
		t.Fatalf("status=%s gaps=%+v", res.Readiness[0].Status, res.Gaps)
	}
	if len(res.Readiness[0].Checks) != 5 {
		t.Fatalf("checks=%d", len(res.Readiness[0].Checks))
	}
}

func TestAssessCategories(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(*sdvmware.Entity)
		category string
		status   string
		code     string
	}{
		{"unknown os", func(e *sdvmware.Entity) { e.GuestOS = "" }, "OS", CheckFAIL, "os_unknown"},
		{"unsupported os", func(e *sdvmware.Entity) { e.GuestOS = "Solaris 11" }, "OS", CheckFAIL, "os_unsupported"},
		{"eol os", func(e *sdvmware.Entity) { e.GuestOS = "Windows Server 2012 R2" }, "OS", CheckWARN, "os_eol"},
		{"tools", func(e *sdvmware.Entity) { e.ToolsStatus = "toolsOk" }, "OS", CheckWARN, "vmware_tools_present"},
		{"arm", func(e *sdvmware.Entity) { e.Architecture = "arm64" }, "OS", CheckFAIL, "architecture_unsupported"},
		{"unknown boot disk", func(e *sdvmware.Entity) { e.Disks[0].Boot = false }, "BOOT", CheckFAIL, "boot_disk_unknown"},
		{"unknown firmware", func(e *sdvmware.Entity) { e.Firmware = "" }, "BOOT", CheckFAIL, "firmware_unknown"},
		{"rdm", func(e *sdvmware.Entity) { e.Disks[0].RDM = true }, "DISK", CheckWARN, "disk_rdm"},
		{"shared", func(e *sdvmware.Entity) { e.Disks[0].Sharing = "sharingMultiWriter" }, "DISK", CheckWARN, "disk_shared"},
		{"snapshots", func(e *sdvmware.Entity) { e.SnapshotCount = ptr(2) }, "DISK", CheckWARN, "snapshots_present"},
		{"trunk", func(e *sdvmware.Entity) { e.NICs[0].Trunk = true }, "NETWORK", CheckWARN, "nic_trunk"},
		{"passthrough", func(e *sdvmware.Entity) { e.PassthroughDevices = ptr(1) }, "WORKLOAD", CheckFAIL, "passthrough_devices"},
		{"cpu limit", func(e *sdvmware.Entity) { e.CPU = ptr(512) }, "WORKLOAD", CheckFAIL, "cpu_exceeds_limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vm := readyVM("vm")
			tc.mutate(&vm)
			res, err := Assess(Input{Entities: []sdvmware.Entity{vm}})
			if err != nil {
				t.Fatal(err)
			}
			got := checkOf(t, res.Readiness[0], tc.category)
			if got.Status != tc.status || got.Code != tc.code {
				t.Fatalf("%s = %s/%s gaps=%+v", tc.category, got.Status, got.Code, res.Gaps)
			}
			if tc.status == CheckFAIL && res.Readiness[0].Status != NotReady {
				t.Fatalf("failed check status=%s", res.Readiness[0].Status)
			}
			if !gapCodes(res)[tc.code] {
				t.Fatalf("gap %s missing", tc.code)
			}
		})
	}
}

func TestBootDiskIdentity(t *testing.T) {
	vm := readyVM("vm")
	vm.Disks[0].Boot = false
	res, err := Assess(Input{Entities: []sdvmware.Entity{vm}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Mappings[0].HyperVTarget != nil && res.Mappings[0].HyperVTarget.BootDiskID != "" {
		t.Fatal("boot disk was inferred")
	}
	if checkOf(t, res.Readiness[0], "DISK").Code != "boot_disk_unknown" {
		t.Fatal("disk category did not flag unknown boot disk")
	}

	res, err = Assess(Input{
		Entities: []sdvmware.Entity{vm},
		Facts:    []Fact{{ResourceKind: "vm", ResourceID: "vm", BootDiskID: "disk0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t0 := res.Mappings[0].HyperVTarget
	if t0 == nil || t0.BootDiskID != "disk0" || t0.BootDiskSource != "operator" {
		t.Fatalf("operator boot disk = %+v", t0)
	}

	vm = readyVM("vm")
	vm.BootDiskSource = "operator"
	res, err = Assess(Input{Entities: []sdvmware.Entity{vm}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Mappings[0].HyperVTarget.BootDiskSource != "operator" {
		t.Fatal("overlay boot disk was not operator-provided")
	}
}

func TestGenerationSelectionAndAlternatives(t *testing.T) {
	vm := readyVM("vm")
	vm.Firmware = "bios"
	vm.SecureBoot = ptr(false)
	res, err := Assess(Input{Entities: []sdvmware.Entity{vm}})
	if err != nil {
		t.Fatal(err)
	}
	row := res.Mappings[0]
	if row.HyperVTarget.Generation != 1 || row.HyperVTarget.ProfileID != "hyperv-gen1-windows" {
		t.Fatalf("bios target=%+v", row.HyperVTarget)
	}
	if row.HyperVTarget.Disks[0].Controller != "ide" {
		t.Fatalf("gen1 boot controller=%s", row.HyperVTarget.Disks[0].Controller)
	}
	alt := false
	for _, o := range row.HyperVOptions {
		if o.Intent == IntentConvertToGen2 {
			alt = true
			if !o.RequiresDecision || o.Generation != 2 {
				t.Fatalf("convert option=%+v", o)
			}
		}
	}
	if !alt {
		t.Fatal("convert_to_gen2 not offered")
	}
	res, err = Assess(Input{
		Entities: []sdvmware.Entity{vm},
		Choices:  []Choice{{ResourceID: "vm", Intent: IntentConvertToGen2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Mappings[0].HyperVTarget.Generation != 2 || res.Mappings[0].Selection.SelectedIntent != IntentConvertToGen2 {
		t.Fatalf("selected conversion=%+v", res.Mappings[0])
	}
	if !gapCodes(res)["gen2_conversion_required"] {
		t.Fatal("conversion gap missing")
	}

	legacy := readyVM("legacy")
	legacy.Firmware = "bios"
	legacy.GuestOS = "Windows Server 2008 R2"
	res, err = Assess(Input{Entities: []sdvmware.Entity{legacy}})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range res.Mappings[0].HyperVOptions {
		if o.Intent == IntentConvertToGen2 {
			t.Fatal("gen2 conversion offered for gen1-only guest")
		}
	}
}

func TestTemplatesAreSkipped(t *testing.T) {
	vm := readyVM("tmpl")
	vm.Template = true
	res, err := Assess(Input{Entities: []sdvmware.Entity{vm, readyVM("vm")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mappings) != 1 || res.Mappings[0].Resource.ID != "vm" {
		t.Fatalf("mappings=%+v", res.Mappings)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Resource.Reason != "template" {
		t.Fatalf("skipped=%+v", res.Skipped)
	}
}

func TestAssessDeterministic(t *testing.T) {
	in := Input{Entities: []sdvmware.Entity{readyVM("b"), readyVM("a")}}
	a, err := Assess(in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Assess(in)
	if err != nil {
		t.Fatal(err)
	}
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	if string(ab) != string(bb) {
		t.Fatal("assessment is not deterministic")
	}
	h1 := InputHash("sd", in.Entities, nil, nil, nil, a.Catalog)
	h2 := InputHash("sd", in.Entities, nil, nil, nil, b.Catalog)
	if h1 != h2 || h1 == "" {
		t.Fatal("input hash is not deterministic")
	}
	other := a.Catalog
	other.RulesHash = "changed"
	if InputHash("sd", in.Entities, nil, nil, nil, other) == h1 {
		t.Fatal("input hash does not bind readiness rules")
	}
}

func TestOperatorFactsOverrideUnknowns(t *testing.T) {
	vm := readyVM("vm")
	vm.Firmware = ""
	vm.GuestOS = ""
	res, err := Assess(Input{
		Entities: []sdvmware.Entity{vm},
		Facts: []Fact{{
			ResourceKind: "vm", ResourceID: "vm", BootMode: "uefi",
			GuestOS: "Ubuntu Linux (64-bit)", SecureBoot: ptr(true),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t0 := res.Mappings[0].HyperVTarget
	if t0 == nil || t0.ProfileID != "hyperv-gen2-linux" || !t0.SecureBoot {
		t.Fatalf("operator facts not applied: %+v gaps=%+v", t0, res.Gaps)
	}
}
