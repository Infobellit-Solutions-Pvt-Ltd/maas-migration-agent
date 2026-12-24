package hyperv

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// Fact is an operator-supplied source fact. It never sets a target override.
type Fact struct {
	ResourceKind string `json:"resource_kind"`
	ResourceID   string `json:"resource_id"`
	BootDiskID   string `json:"boot_disk_id,omitempty"`
	BootMode     string `json:"boot_mode,omitempty"`
	GuestOS      string `json:"guest_os,omitempty"`
	Architecture string `json:"architecture,omitempty"`
	SecureBoot   *bool  `json:"secure_boot,omitempty"`
}

// Choice is the operator's preferred Hyper-V intent for one VM.
type Choice struct {
	ResourceID string `json:"resource_id"`
	Intent     string `json:"intent"`
}

// Input is the Hyper-V mapping request.
type Input struct {
	Entities      []sdvmware.Entity
	Facts         []Fact
	Choices       []Choice
	SelectedVMIDs []string
}

// Result is the deterministic Hyper-V mapping.
type Result struct {
	Mappings  []stageagent.ProfileMappingRow  `json:"mappings"`
	Readiness []stageagent.ReadinessRowDTO    `json:"readiness"`
	Skipped   []stageagent.SkippedResourceDTO `json:"skipped"`
	Gaps      []stageagent.HyperVGapDTO       `json:"gaps"`
	Summary   stageagent.HyperVGapSummary     `json:"summary"`
	Catalog   Catalog                         `json:"catalog"`
}

type vmAssessment struct {
	entity   sdvmware.Entity
	gaps     []stageagent.HyperVGapDTO
	checks   map[string]stageagent.ReadinessCheckDTO
	guest    Guest
	guestOK  bool
	firmware string
	bootDisk string
	bootSrc  string
}

func normalizeFirmware(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "bios", "legacy":
		return "bios"
	case "efi", "uefi":
		return "uefi"
	case "":
		return ""
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

func bareID(id string) string {
	id = strings.TrimSpace(id)
	for _, p := range []string{"vm:", "virtual_guest:"} {
		if rest, ok := strings.CutPrefix(id, p); ok {
			return rest
		}
	}
	return id
}

func selectedSet(ids []string) map[string]bool {
	m := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		m[id] = true
		m[bareID(id)] = true
	}
	return m
}

func isSelected(e sdvmware.Entity, want map[string]bool) bool {
	if len(want) == 0 {
		return true
	}
	if want[e.ID] || want["vm:"+e.ID] || want[e.Name] {
		return true
	}
	for _, a := range e.Aliases {
		if want[a] {
			return true
		}
	}
	return false
}

func factFor(facts []Fact, e sdvmware.Entity) Fact {
	for _, f := range facts {
		id := bareID(f.ResourceID)
		if id == e.ID || id == e.Name {
			return f
		}
		for _, a := range e.Aliases {
			if a != "" && a == id {
				return f
			}
		}
	}
	return Fact{}
}

func choiceFor(choices []Choice, e sdvmware.Entity) string {
	for _, c := range choices {
		id := bareID(c.ResourceID)
		if id == e.ID || id == e.Name {
			return c.Intent
		}
	}
	return ""
}

// Assess maps every selected VMware VM to a Hyper-V profile.
func Assess(in Input) (Result, error) {
	cat, err := Load()
	if err != nil {
		return Result{}, err
	}
	want := selectedSet(in.SelectedVMIDs)
	res := Result{
		Mappings: []stageagent.ProfileMappingRow{}, Readiness: []stageagent.ReadinessRowDTO{},
		Skipped: []stageagent.SkippedResourceDTO{}, Gaps: []stageagent.HyperVGapDTO{}, Catalog: cat,
	}
	vms := []sdvmware.Entity{}
	for _, e := range in.Entities {
		if e.Kind != sdvmware.KindVM {
			continue
		}
		if !isSelected(e, want) {
			res.Skipped = append(res.Skipped, stageagent.SkippedResourceDTO{Resource: stageagent.ResourceInfoDTO{
				ID: e.ID, Kind: e.Kind, Name: e.Name, Status: "skipped", Reason: "not_selected",
			}})
			continue
		}
		if e.Template {
			res.Skipped = append(res.Skipped, stageagent.SkippedResourceDTO{Resource: stageagent.ResourceInfoDTO{
				ID: e.ID, Kind: e.Kind, Name: e.Name, Status: "skipped", Reason: "template",
			}})
			continue
		}
		vms = append(vms, e)
	}
	sort.Slice(vms, func(i, j int) bool { return vms[i].ID < vms[j].ID })
	for _, vm := range vms {
		row, ready, gaps := assessVM(cat, vm, factFor(in.Facts, vm), choiceFor(in.Choices, vm))
		res.Mappings = append(res.Mappings, row)
		res.Readiness = append(res.Readiness, ready)
		res.Gaps = append(res.Gaps, gaps...)
		if ready.Status == NotReady {
			res.Summary.NotReadyVMs++
		}
	}
	for _, g := range res.Gaps {
		if g.Severity == SeverityBlocker {
			res.Summary.Blockers++
		} else {
			res.Summary.Warnings++
		}
		if g.MissingInfo {
			res.Summary.MissingInfo++
		}
	}
	return res, nil
}

type gapBuilder struct {
	cat  Catalog
	vm   sdvmware.Entity
	gaps []stageagent.HyperVGapDTO
	seen map[string]bool
}

func (b *gapBuilder) add(category, code, message, evidence, remediation string, missing bool) {
	id := b.vm.ID + ":" + strings.ToLower(category) + ":" + code
	if b.seen[id] {
		return
	}
	b.seen[id] = true
	status := b.cat.status(code)
	severity := SeverityWarning
	if status == CheckFAIL {
		severity = SeverityBlocker
	}
	by := stageagent.ResolvableEngineer
	if missing {
		by = stageagent.ResolvableOperator
	}
	b.gaps = append(b.gaps, stageagent.HyperVGapDTO{
		GapID: id, ResourceID: b.vm.ID, Category: category, Severity: severity, Code: code,
		Message: message, Evidence: evidence, Remediation: remediation, ResolvableBy: by, MissingInfo: missing,
	})
}

func (b *gapBuilder) checks() []stageagent.ReadinessCheckDTO {
	order := []string{"OS", "DISK", "BOOT", "NETWORK", "WORKLOAD"}
	out := []stageagent.ReadinessCheckDTO{}
	for _, cat := range order {
		status := CheckPASS
		code := strings.ToLower(cat) + "_compatible"
		for _, g := range b.gaps {
			if g.Category != cat {
				continue
			}
			st := b.cat.status(g.Code)
			if rank(st) > rank(status) {
				status, code = st, g.Code
			}
		}
		out = append(out, stageagent.ReadinessCheckDTO{Category: cat, Status: status, Code: code})
	}
	return out
}

func rank(status string) int {
	switch status {
	case CheckFAIL:
		return 2
	case CheckWARN:
		return 1
	default:
		return 0
	}
}

func aggregate(cat Catalog, checks []stageagent.ReadinessCheckDTO) (int, string) {
	totalW, sum := 0, 0
	anyFail, anyWarn := false, false
	for _, c := range checks {
		w := cat.Weights[c.Category]
		if w == 0 {
			w = 20
		}
		score := cat.Scores[c.Status]
		totalW += w
		sum += w * score
		if c.Status == CheckFAIL {
			anyFail = true
		} else if c.Status == CheckWARN {
			anyWarn = true
		}
	}
	score := 0
	if totalW > 0 {
		score = sum / totalW
	}
	status := Ready
	if anyFail {
		status = NotReady
	} else if anyWarn {
		status = ReadyWithWarnings
	}
	return score, status
}

func assessVM(cat Catalog, vm sdvmware.Entity, fact Fact, intent string) (stageagent.ProfileMappingRow, stageagent.ReadinessRowDTO, []stageagent.HyperVGapDTO) {
	b := &gapBuilder{cat: cat, vm: vm, seen: map[string]bool{}}

	guestOS := strings.TrimSpace(vm.GuestOS)
	if strings.TrimSpace(fact.GuestOS) != "" {
		guestOS = strings.TrimSpace(fact.GuestOS)
	}
	arch := strings.ToLower(strings.TrimSpace(vm.Architecture))
	if strings.TrimSpace(fact.Architecture) != "" {
		arch = strings.ToLower(strings.TrimSpace(fact.Architecture))
	}
	firmware := normalizeFirmware(vm.Firmware)
	if strings.TrimSpace(fact.BootMode) != "" {
		firmware = normalizeFirmware(fact.BootMode)
	}

	// OS
	guest, guestOK := cat.guest(guestOS)
	if !guestOK && vm.GuestID != "" && strings.TrimSpace(fact.GuestOS) == "" {
		guest, guestOK = cat.guest(vm.GuestID)
		if guestOK && guestOS == "" {
			guestOS = vm.GuestID
		}
	}
	switch {
	case guestOS == "" && vm.GuestID == "":
		b.add("OS", "os_unknown", "Guest OS is unknown.", "guest_os", "Provide the guest operating system.", true)
	case !guestOK:
		b.add("OS", "os_unsupported", "Guest OS is not in the Hyper-V guest catalog.", guestOS, "Confirm Hyper-V support or exclude this VM.", false)
	case guest.Support == "unsupported":
		b.add("OS", "os_unsupported", "Guest OS is not supported on Hyper-V.", guestOS, "Exclude this VM or replace the guest OS.", false)
	case guest.Support == "legacy" || guest.EOL:
		if guest.EOL {
			b.add("OS", "os_eol", "Guest OS is end of support.", guestOS, "Plan an OS upgrade before or during migration.", false)
		} else {
			b.add("OS", "os_legacy", "Guest OS has legacy Hyper-V support.", guestOS, "Confirm integration services for this guest.", false)
		}
	}
	switch arch {
	case "arm64", "aarch64", "arm":
		b.add("OS", "architecture_unsupported", "Guest architecture is not supported on x86 Hyper-V.", arch, "Exclude this VM.", false)
	case "":
		if guestOS != "" {
			b.add("OS", "architecture_unknown", "Guest architecture was not observed.", "architecture", "Confirm whether the guest is 32-bit or 64-bit.", false)
		}
	}
	tools := strings.ToLower(vm.ToolsStatus + " " + vm.ToolsRunningStatus)
	if strings.Contains(tools, "toolsok") || strings.Contains(tools, "toolsold") || strings.Contains(tools, "toolsrunning") || strings.Contains(tools, "guestrunning") {
		b.add("OS", "vmware_tools_present", "VMware Tools is present in the guest.", strings.TrimSpace(vm.ToolsStatus+" "+vm.ToolsRunningStatus), "Remove VMware Tools and use Hyper-V integration services after conversion.", false)
	}

	// Boot
	bootDisk, bootSource := resolveBootDisk(vm, fact)
	if bootDisk == "" {
		b.add("BOOT", "boot_disk_unknown", "Boot disk identity is unknown.", "boot_disk", "Identify the boot disk explicitly.", true)
		b.add("DISK", "boot_disk_unknown", "Boot disk identity is unknown.", "boot_disk", "Identify the boot disk explicitly.", true)
	} else if !diskExists(vm, bootDisk) {
		b.add("BOOT", "boot_disk_conflict", "The identified boot disk is not attached to this VM.", bootDisk, "Select a disk that belongs to this VM.", true)
		bootDisk = ""
	}
	generation := 0
	switch firmware {
	case "bios":
		generation = 1
	case "uefi":
		generation = 2
	case "":
		b.add("BOOT", "firmware_unknown", "VM firmware is unknown.", "firmware", "Provide BIOS or UEFI firmware.", true)
	default:
		b.add("BOOT", "firmware_unsupported", "VM firmware is not BIOS or UEFI.", vm.Firmware, "Correct the firmware.", true)
	}
	if guestOK && generation != 0 && guest.Support != "unsupported" && !guest.supports(generation) {
		b.add("BOOT", "guest_generation_unsupported", fmt.Sprintf("Guest OS does not support Hyper-V Generation %d.", generation), guestOS, "Use a supported guest or exclude this VM.", false)
	}
	if arch == "i386" && generation == 2 {
		b.add("BOOT", "guest_generation_unsupported", "32-bit guests cannot boot as Generation 2.", arch, "Keep Generation 1.", false)
	}

	secure := false
	secureKnown := vm.SecureBootKnown
	if vm.SecureBoot != nil {
		secure = *vm.SecureBoot
	}
	if fact.SecureBoot != nil {
		secure, secureKnown = *fact.SecureBoot, true
	}
	if firmware == "bios" && !secureKnown {
		secureKnown = true
		secure = false
	}
	if firmware == "uefi" && !secureKnown {
		b.add("BOOT", "secure_boot_unknown", "Secure Boot state was not observed.", "secure_boot", "Confirm whether Secure Boot is enabled.", true)
	}
	if firmware == "bios" && secure {
		b.add("BOOT", "secure_boot_bios_conflict", "Secure Boot is reported on a BIOS VM.", "secure_boot", "Correct firmware or Secure Boot.", false)
	}
	if generation == 2 && secure && guestOK && guest.SecureBootTemplate == "" {
		b.add("BOOT", "secure_boot_unsupported", "Guest OS has no supported Hyper-V Secure Boot template.", guestOS, "Disable Secure Boot for this guest.", false)
	}

	// Disk
	assessDisks(b, vm, generation, bootDisk)
	// Network
	assessNetwork(b, vm)
	// Workload
	assessWorkload(b, vm)

	if fact.SecureBoot != nil {
		sb := *fact.SecureBoot
		vm.SecureBoot, vm.SecureBootKnown = &sb, true
	}
	vm.GuestOS = guestOS
	vm.Architecture = arch
	target, options, mappingStatus := mapProfile(cat, vm, guest, guestOK, firmware, generation, bootDisk, bootSource, intent)
	if intent == IntentConvertToGen2 && target != nil && target.Generation == 2 && generation == 1 {
		b.add("BOOT", "gen2_conversion_required", "Selected alternative converts BIOS boot to Generation 2.", firmware, "Prepare the guest for UEFI boot before conversion.", false)
	}
	checks := b.checks()
	score, status := aggregate(cat, checks)

	row := stageagent.ProfileMappingRow{
		Resource: resourceInfo(vm, bootDisk),
		Mapping: stageagent.MappingMetaDTO{
			MappingStatus: mappingStatus, MappingVersion: cat.ProfileVersion,
			SourceMatchStatus: sourceMatch(mappingStatus),
		},
		Selection: stageagent.SelectionDTO{DefaultIntent: IntentPreserveFirmware, SelectedIntent: IntentPreserveFirmware},
		Gaps:      b.gaps,
	}
	if target != nil {
		row.HyperVTarget = target
		row.HyperVOptions = options
		row.Selection.SelectedProfile = target.ProfileID
		row.Selection.DefaultIntent = IntentPreserveFirmware
		row.Selection.SelectedIntent = IntentPreserveFirmware
		if intent == IntentConvertToGen2 {
			for _, o := range options {
				if o.Intent == IntentConvertToGen2 {
					row.Selection.SelectedIntent = IntentConvertToGen2
					row.Selection.SelectedProfile = o.ProfileID
				}
			}
		}
		for _, o := range options {
			row.Options = append(row.Options, stageagent.ProfileOptionDTO{
				Intent: o.Intent, Profile: o.ProfileID,
				VCPUs: target.VCPUs, RAMGB: (target.MemoryMiB + 1023) / 1024, Family: target.GuestFamily,
			})
		}
	}
	ready := stageagent.ReadinessRowDTO{
		ResourceID: vm.ID, ResourceKind: vm.Kind, Score: score, Status: status, Checks: checks,
	}
	return row, ready, b.gaps
}

func sourceMatch(status string) string {
	if status == "mapped" {
		return "matched"
	}
	return status
}

func resourceInfo(vm sdvmware.Entity, bootDisk string) stageagent.ResourceInfoDTO {
	src := &stageagent.ResourceSourceDTO{}
	if vm.CPU != nil {
		v := *vm.CPU
		src.VCPUs = &v
	}
	if vm.MemoryMiB != nil {
		gb := (*vm.MemoryMiB + 1023) / 1024
		src.RAMGB = &gb
	}
	for _, d := range vm.Disks {
		fact := stageagent.DiskFactDTO{ID: d.ID, CapacityGB: d.CapacityGB, Type: d.Controller}
		src.Disks = append(src.Disks, fact)
		if d.ID == bootDisk && d.CapacityGB != nil {
			gb := int(*d.CapacityGB)
			src.BootDiskGB = &gb
		}
	}
	return stageagent.ResourceInfoDTO{ID: vm.ID, Kind: vm.Kind, Name: vm.Name, Source: src}
}

func diskExists(vm sdvmware.Entity, id string) bool {
	id = strings.TrimPrefix(id, "disk:")
	for _, d := range vm.Disks {
		if d.ID == id || (d.Label != "" && d.Label == id) {
			return true
		}
	}
	return false
}

func resolveBootDisk(vm sdvmware.Entity, fact Fact) (string, string) {
	if id := strings.TrimSpace(fact.BootDiskID); id != "" {
		id = strings.TrimPrefix(id, "disk:")
		for _, d := range vm.Disks {
			if d.ID == id || (d.Label != "" && d.Label == id) {
				return d.ID, "operator"
			}
		}
		return id, "operator"
	}
	boots := []string{}
	for _, d := range vm.Disks {
		if d.Boot {
			boots = append(boots, d.ID)
		}
	}
	if len(boots) == 1 {
		if vm.BootDiskSource == "operator" {
			return boots[0], "operator"
		}
		return boots[0], "evidence"
	}
	return "", ""
}

func assessDisks(b *gapBuilder, vm sdvmware.Entity, generation int, bootDisk string) {
	cat := b.cat
	if len(vm.Disks) == 0 {
		b.add("DISK", "disk_none_observed", "No virtual disks were observed.", "disks", "Collect disk inventory for this VM.", true)
		return
	}
	ide := 0
	scsi := 0
	for _, d := range vm.Disks {
		if d.CapacityGB == nil || *d.CapacityGB <= 0 {
			b.add("DISK", "disk_capacity_unknown", "Disk capacity is unknown.", d.ID, "Provide the disk capacity.", true)
		} else if cat.Limits.MaxVHDXGB > 0 && *d.CapacityGB > cat.Limits.MaxVHDXGB {
			b.add("DISK", "disk_exceeds_vhdx_limit", "Disk exceeds the Hyper-V VHDX size limit.", d.ID, "Split or exclude this disk.", false)
		}
		ctrl := strings.ToLower(strings.TrimSpace(d.Controller))
		switch {
		case ctrl == "":
			b.add("DISK", "disk_controller_unknown", "Disk controller is unknown.", d.ID, "Confirm the source disk controller.", true)
		case strings.Contains(ctrl, "nvme"):
			b.add("DISK", "disk_controller_nvme", "NVMe disk will be attached on Hyper-V SCSI.", d.ID, "Confirm the guest has a SCSI storage driver.", false)
		case cat.DiskControllers[ctrl] == "" && !strings.Contains(ctrl, "scsi") && !strings.Contains(ctrl, "sata") && !strings.Contains(ctrl, "ide"):
			b.add("DISK", "disk_controller_unknown", "Disk controller is not recognized.", d.ID, "Confirm the source disk controller.", true)
		}
		if d.RDM {
			b.add("DISK", "disk_rdm", "Raw device mapping must be converted to VHDX.", d.ID, "Convert the RDM to a VHDX disk.", false)
		}
		if strings.Contains(strings.ToLower(d.Sharing), "multi") || strings.EqualFold(d.Sharing, "sharingMultiWriter") {
			b.add("DISK", "disk_shared", "Shared multi-writer disk needs a shared-storage plan.", d.ID, "Plan shared VHDX or guest clustering.", false)
		}
		if strings.Contains(strings.ToLower(d.Mode), "independent") {
			b.add("DISK", "disk_independent", "Independent disk mode needs review.", d.ID, "Confirm the disk should be converted.", false)
		}
		targetCtrl := targetController(cat, d, generation, d.ID == bootDisk)
		if targetCtrl == "ide" {
			ide++
		} else {
			scsi++
		}
		if d.ID == bootDisk && generation == 1 && d.CapacityGB != nil && cat.Limits.MaxGen1BootGB > 0 && *d.CapacityGB > cat.Limits.MaxGen1BootGB {
			b.add("BOOT", "gen1_boot_disk_too_large", "Generation 1 boot disk exceeds the BIOS boot limit.", d.ID, "Convert the guest to Generation 2 or shrink the boot disk.", false)
		}
	}
	if cat.Limits.MaxGen1IDEDisks > 0 && ide > cat.Limits.MaxGen1IDEDisks {
		b.add("DISK", "disk_count_exceeds_limit", "Too many disks for Generation 1 IDE controllers.", fmt.Sprintf("%d ide disks", ide), "Use Generation 2 or reduce IDE disks.", false)
	}
	if cat.Limits.MaxSCSIDisks > 0 && scsi > cat.Limits.MaxSCSIDisks {
		b.add("DISK", "disk_count_exceeds_limit", "Too many disks for Hyper-V SCSI controllers.", fmt.Sprintf("%d scsi disks", scsi), "Reduce the number of attached disks.", false)
	}
	if vm.SnapshotCount != nil && *vm.SnapshotCount > 0 {
		b.add("DISK", "snapshots_present", "VM has snapshots.", fmt.Sprintf("%d snapshots", *vm.SnapshotCount), "Consolidate snapshots before conversion.", false)
	} else if vm.VMwareFactsKnown && vm.SnapshotCount == nil {
		b.add("DISK", "snapshots_unknown", "Snapshot state was not observed.", "snapshots", "Confirm that snapshots are consolidated.", true)
	}
}

func targetController(cat Catalog, d inventory.Disk, generation int, boot bool) string {
	if generation == 1 && boot {
		return "ide"
	}
	ctrl := strings.ToLower(d.Controller)
	if mapped := cat.DiskControllers[ctrl]; mapped != "" {
		if generation == 2 && mapped == "ide" {
			return "scsi"
		}
		return mapped
	}
	if strings.Contains(ctrl, "ide") && generation == 1 {
		return "ide"
	}
	return "scsi"
}

func assessNetwork(b *gapBuilder, vm sdvmware.Entity) {
	cat := b.cat
	if len(vm.NICs) == 0 {
		b.add("NETWORK", "network_none_observed", "No network adapters were observed.", "nics", "Confirm the VM network adapters.", true)
		return
	}
	if cat.Limits.MaxNICs > 0 && len(vm.NICs) > cat.Limits.MaxNICs {
		b.add("NETWORK", "nic_count_exceeds_limit", "VM has more NICs than Hyper-V supports.", fmt.Sprintf("%d nics", len(vm.NICs)), "Reduce adapters.", false)
	}
	for _, n := range vm.NICs {
		if strings.TrimSpace(n.Network) == "" {
			b.add("NETWORK", "nic_network_unknown", "NIC has no source port group.", n.ID, "Attach the NIC to a known port group.", true)
		}
		if n.VLANID == nil && !n.Trunk {
			b.add("NETWORK", "nic_vlan_unknown", "NIC VLAN is unknown.", n.ID, "Confirm the VLAN for this adapter.", true)
		}
		if len(n.Addresses) == 0 {
			b.add("NETWORK", "nic_ip_unknown", "NIC has no observed IP address.", n.ID, "Confirm the guest IP configuration.", true)
		}
		if !n.Connected {
			b.add("NETWORK", "nic_disconnected", "NIC is disconnected.", n.ID, "Confirm whether this adapter is required.", false)
		}
		adapter := strings.ToLower(n.AdapterType)
		switch {
		case adapter == "":
			b.add("NETWORK", "nic_adapter_unknown", "NIC adapter type is unknown.", n.ID, "Confirm the adapter type.", true)
		case strings.Contains(adapter, "sriov"):
			b.add("NETWORK", "nic_sriov", "SR-IOV adapter needs Hyper-V SR-IOV support.", n.ID, "Plan SR-IOV or use a synthetic adapter.", false)
		case nicAdapter(cat, adapter) == "":
			b.add("NETWORK", "nic_adapter_unknown", "NIC adapter type is not recognized.", n.ID, "Confirm the adapter type.", true)
		}
		if n.Trunk {
			b.add("NETWORK", "nic_trunk", "Trunk port group needs Hyper-V trunk mode.", n.ID, "Configure Hyper-V trunk mode for this adapter.", false)
		}
		if n.PrivateVLAN {
			b.add("NETWORK", "nic_private_vlan", "Private VLAN needs an equivalent Hyper-V isolation design.", n.ID, "Plan Hyper-V network isolation.", false)
		}
		if n.Opaque {
			b.add("NETWORK", "nic_opaque_network", "Opaque network attachment needs a Hyper-V equivalent.", n.ID, "Identify the equivalent Hyper-V network.", false)
		}
	}
}

func nicAdapter(cat Catalog, adapter string) string {
	adapter = strings.ToLower(strings.TrimSpace(adapter))
	if v := cat.NICAdapters[adapter]; v != "" {
		return v
	}
	best, bestLen := "", 0
	for k := range cat.NICAdapters {
		if strings.Contains(adapter, k) && (len(k) > bestLen || (len(k) == bestLen && k < best)) {
			best, bestLen = k, len(k)
		}
	}
	if best != "" {
		return cat.NICAdapters[best]
	}
	return ""
}

func assessWorkload(b *gapBuilder, vm sdvmware.Entity) {
	cat := b.cat
	if vm.Template {
		b.add("WORKLOAD", "vm_template", "VM template is not a running workload.", "template", "Exclude templates from migration.", false)
	}
	if vm.CPU == nil || *vm.CPU <= 0 {
		b.add("WORKLOAD", "cpu_unknown", "vCPU count is unknown.", "cpu", "Provide the vCPU count.", true)
	} else if cat.Limits.MaxVCPU > 0 && *vm.CPU > cat.Limits.MaxVCPU {
		b.add("WORKLOAD", "cpu_exceeds_limit", "vCPU count exceeds the Hyper-V limit.", fmt.Sprintf("%d", *vm.CPU), "Reduce vCPU count.", false)
	}
	if vm.MemoryMiB == nil || *vm.MemoryMiB <= 0 {
		b.add("WORKLOAD", "memory_unknown", "Memory size is unknown.", "memory", "Provide the memory size.", true)
	} else if cat.Limits.MaxMemoryGB > 0 && *vm.MemoryMiB > cat.Limits.MaxMemoryGB*1024 {
		b.add("WORKLOAD", "memory_exceeds_limit", "Memory exceeds the Hyper-V limit.", fmt.Sprintf("%d MiB", *vm.MemoryMiB), "Reduce memory.", false)
	}
	if vm.PassthroughDevices != nil && *vm.PassthroughDevices > 0 {
		b.add("WORKLOAD", "passthrough_devices", "VM has passthrough devices.", fmt.Sprintf("%d", *vm.PassthroughDevices), "Replace passthrough devices with supported Hyper-V devices.", false)
	} else if vm.VMwareFactsKnown && vm.PassthroughDevices == nil {
		b.add("WORKLOAD", "passthrough_unknown", "Passthrough devices were not observed.", "passthrough_devices", "Confirm whether passthrough devices are attached.", true)
	}
}

func mapProfile(cat Catalog, vm sdvmware.Entity, guest Guest, guestOK bool, firmware string, generation int, bootDisk, bootSource, intent string) (*stageagent.HyperVTargetDTO, []stageagent.HyperVOptionDTO, string) {
	if generation == 0 {
		return nil, nil, "unresolved"
	}
	family := "other"
	if guestOK {
		family = guest.Family
	}
	profile, ok := cat.profile(generation, family)
	if !ok {
		profile, ok = cat.profile(generation, "other")
	}
	if !ok {
		return nil, nil, "unresolved"
	}
	target := buildTarget(cat, vm, guest, profile, bootDisk, bootSource)
	options := []stageagent.HyperVOptionDTO{{
		Intent: IntentPreserveFirmware, ProfileID: profile.ID, Generation: profile.Generation, Firmware: profile.Firmware,
		Rationale: "Keeps the source firmware generation.",
	}}
	if generation == 1 && guestOK && guest.supports(2) && archAllowsGen2(vm) {
		if alt, ok := cat.profile(2, family); ok {
			options = append(options, stageagent.HyperVOptionDTO{
				Intent: IntentConvertToGen2, ProfileID: alt.ID, Generation: 2, Firmware: "uefi",
				RequiresDecision: true, Rationale: "Guest supports Generation 2; boot conversion is required.",
			})
			if intent == IntentConvertToGen2 {
				target = buildTarget(cat, vm, guest, alt, bootDisk, bootSource)
			}
		}
	}
	status := "mapped"
	if !guestOK || guest.Support == "unsupported" {
		status = "fallback"
	}
	return target, options, status
}

func archAllowsGen2(vm sdvmware.Entity) bool {
	return !strings.EqualFold(vm.Architecture, "i386")
}

func buildTarget(cat Catalog, vm sdvmware.Entity, guest Guest, profile Profile, bootDisk, bootSource string) *stageagent.HyperVTargetDTO {
	t := &stageagent.HyperVTargetDTO{
		ProfileID: profile.ID, Generation: profile.Generation, Firmware: profile.Firmware,
		GuestFamily: profile.GuestFamily, GuestOS: vm.GuestOS,
		BootDiskID: bootDisk, BootDiskSource: bootSource,
		Disks: []stageagent.HyperVDiskDTO{}, NICs: []stageagent.HyperVNICDTO{},
		Integration: guest.Integration, MigrationMethod: cat.MigrationMethod,
	}
	if vm.CPU != nil {
		t.VCPUs = *vm.CPU
	}
	if vm.MemoryMiB != nil {
		t.MemoryMiB = *vm.MemoryMiB
	}
	secure := vm.SecureBoot != nil && *vm.SecureBoot
	if profile.Generation == 2 && secure && profile.SecureBootSupported && guest.SecureBootTemplate != "" {
		t.SecureBoot = true
		t.SecureBootTemplate = guest.SecureBootTemplate
		if t.SecureBootTemplate == "" {
			t.SecureBootTemplate = profile.SecureBootTemplate
		}
	}
	for _, d := range vm.Disks {
		boot := d.ID == bootDisk
		ctrl := targetController(cat, d, profile.Generation, boot)
		prov := "fixed"
		if d.ThinProvisioned {
			prov = "dynamic"
		}
		conv := "vmdk_to_vhdx"
		if d.RDM {
			conv = "rdm_to_vhdx"
		}
		dd := stageagent.HyperVDiskDTO{
			SourceDiskID: d.ID, Label: d.Label, Boot: boot, CapacityGB: d.CapacityGB,
			SourceController: d.Controller, Controller: ctrl, Format: profile.DiskFormat,
			Provisioning: prov, Conversion: conv, SourceDatastore: d.Datastore,
		}
		if boot {
			dd.BootSource = bootSource
		}
		t.Disks = append(t.Disks, dd)
	}
	for _, n := range vm.NICs {
		adapter := nicAdapter(cat, n.AdapterType)
		if adapter == "" {
			adapter = profile.NICAdapter
		}
		if profile.Generation == 2 && adapter == "legacy" {
			adapter = "synthetic"
		}
		req := "external-switch"
		if n.Trunk {
			req = "external-switch-trunk"
		}
		t.NICs = append(t.NICs, stageagent.HyperVNICDTO{
			SourceNICID: n.ID, Label: n.Label, SourceAdapter: n.AdapterType, Adapter: adapter,
			SourcePortGroup: n.Network, VLANID: n.VLANID, Addresses: append([]string(nil), n.Addresses...),
			SwitchRequirement: req, Connected: n.Connected,
		})
	}
	return t
}

// InputHash binds source design, facts, choices and catalog/rule hashes.
func InputHash(sourceDesignHash string, entities []sdvmware.Entity, facts []Fact, choices []Choice, selected []string, cat Catalog) string {
	payload := struct {
		SourceDesignHash string
		Entities         []sdvmware.Entity
		Facts            []Fact
		Choices          []Choice
		Selected         []string
		CatalogHash      string
		RulesHash        string
		Policy           string
	}{sourceDesignHash, entities, facts, choices, selected, cat.CatalogHash, cat.RulesHash, PolicyVersion}
	b, _ := json.Marshal(payload)
	return sha(b)
}
