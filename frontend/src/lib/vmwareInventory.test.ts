import { describe, expect, test } from "bun:test";
import {
	displayFact,
	isVMwareDiscovery,
	vmwareComputeRows,
	vmwareKpis,
} from "./vmwareInventory";

const sample = {
	platform: "vmware",
	source_kind: "RVTOOLS",
	completeness: "PARTIAL",
	canonical_inventory: {
		platform: "vmware",
		entities: [
			{
				id: "vm-1",
				kind: "vm",
				name: "rhelvm",
				cpu: 2,
				memory_mib: 4096,
				guest_os: "Red Hat Enterprise Linux",
				host: "esx01",
				datacenter: "DC1",
			},
			{
				id: "vm-2",
				kind: "vm",
				name: "windows 2022 template",
				template: true,
				datacenter: "DC1",
			},
			{ id: "host-1", kind: "host", name: "esx01" },
			{ id: "net-1", kind: "network", name: "VM Network", vlan_id: 120 },
		],
	},
};

describe("VMware discovery inventory", () => {
	test("detects VMware discovery output", () => {
		expect(isVMwareDiscovery(sample)).toBe(true);
		expect(isVMwareDiscovery({ platform: "classic" })).toBe(false);
	});

	test("keeps unknown numeric facts blank", () => {
		expect(displayFact(null)).toBe("—");
		expect(displayFact(undefined)).toBe("—");
		expect(displayFact(0)).toBe(0);
		const rows = vmwareComputeRows(sample.canonical_inventory);
		expect(rows[0][1]).toBe("rhelvm");
		expect(rows[1][1]).toBe("windows 2022 template");
		expect(rows[1][4]).toBe("—");
		expect(rows[1][5]).toBe("—");
	});

	test("counts VMware compute and network inventory", () => {
		expect(vmwareKpis(sample)).toEqual([
			["Compute", 2],
			["CPU cores", 2],
			["RAM (GB)", 4],
			["Datacenters", 1],
			["Hosts", 1],
			["Networks", 1],
		]);
	});
});
