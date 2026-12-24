import { describe, expect, test } from "bun:test";
import {
	buildHyperVFactsPayload,
	type HyperVView,
	hypervApprovalSelections,
	hypervSummary,
	isHyperVView,
	unacknowledgedBlockers,
} from "./hyperv";

const view: HyperVView = {
	platform: "vmware",
	target_environment: "hyperv",
	migration_path: "VMWARE_TO_HYPERV",
	summary: { total_servers: 1, ready: 0, needs_attention: 0, blocked: 1 },
	gaps: [
		{
			gap_id: "vm-1:workload:passthrough_devices",
			resource_id: "vm-1",
			category: "WORKLOAD",
			severity: "blocker",
			code: "passthrough_devices",
			message: "passthrough",
		},
		{
			gap_id: "vm-1:os:os_eol",
			resource_id: "vm-1",
			category: "OS",
			severity: "warning",
			code: "os_eol",
			message: "eol",
		},
	],
	servers: [{ resource_id: "vm-1", readiness: { status: "NOT_READY" } }],
};

describe("hyper-v profile mapping helpers", () => {
	test("detects the VMware Hyper-V view", () => {
		expect(isHyperVView(view)).toBe(true);
		expect(isHyperVView({ platform: "classic" })).toBe(false);
	});

	test("summarizes readiness and gaps", () => {
		expect(hypervSummary(view)).toEqual({
			selected: 1,
			ready: 0,
			warnings: 0,
			notReady: 1,
			openGaps: 2,
			blockers: 1,
		});
	});

	test("requires every blocker gap to be acknowledged", () => {
		expect(unacknowledgedBlockers(view, [])).toHaveLength(1);
		expect(() => hypervApprovalSelections(view, [])).toThrow();
		expect(
			hypervApprovalSelections(view, ["vm-1:workload:passthrough_devices"]),
		).toEqual({
			acknowledged_gaps: ["vm-1:workload:passthrough_devices"],
		});
	});

	test("builds Hyper-V facts without inferring a boot disk", () => {
		const payload = buildHyperVFactsPayload([
			{
				resource_id: "vm-1",
				label: "web01",
				disks: [{ id: "disk0" }],
				boot_disk_id: "disk0",
				boot_mode: "uefi",
				guest_os: "Ubuntu",
				secure_boot: "false",
				intent: "preserve_firmware",
			},
		]);
		expect(payload.facts[0]).toEqual({
			resource_kind: "vm",
			resource_id: "vm-1",
			boot_disk_id: "disk0",
			boot_mode: "uefi",
			guest_os: "Ubuntu",
			secure_boot: false,
		});
		expect(payload.choices[0].intent).toBe("preserve_firmware");
	});
});
