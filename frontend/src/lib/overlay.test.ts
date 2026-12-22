import { describe, expect, test } from "bun:test";
import {
	buildOverlayPayload,
	buildSubnetRequirements,
	groupVMwareEntities,
	parseOverlayJSON,
} from "./overlay";

describe("source design overlay payload", () => {
	test("sends added_components and numeric corrections", () => {
		const payload = buildOverlayPayload(
			[
				{ resourceKey: "vm:web", field: "cpu", value: "8", reason: "size" },
				{
					resourceKey: "nic:web/nic/4000",
					field: "port_group",
					value: "DPortGroup",
					reason: "attachment",
				},
			],
			[
				{
					id: "sw1",
					kind: "switch",
					name: "missing",
					reason: "add switch",
					relationTarget: "host:esx01",
				},
			],
		);
		expect(payload.added_components).toHaveLength(1);
		expect(payload.added_components[0].relations?.[0].target).toBe("host:esx01");
		expect(payload.corrections[0].value).toBe(8);
		expect(payload.corrections[1].value).toBe("DPortGroup");
		expect("additions" in payload).toBe(false);
	});

	test("maps legacy additions key to added_components", () => {
		const parsed = parseOverlayJSON('{"additions":[{"id":"a"}],"corrections":[]}');
		expect(parsed.added_components).toEqual([{ id: "a" }]);
		expect(parsed.additions).toBeUndefined();
	});
});

describe("VMware topology groups", () => {
	test("groups entities by VMware kind", () => {
		const groups = groupVMwareEntities([
			{ id: "1", kind: "vm", name: "web01", cpu: 4 },
			{ id: "2", kind: "host", name: "esx01" },
			{ id: "3", kind: "network", name: "VM-Net", vlan_id: 120 },
		]);
		expect(groups.map((g) => g.label)).toEqual([
			"Hosts",
			"Virtual machines",
			"Port groups",
		]);
	});
});

describe("multi-subnet requirements", () => {
	test("builds subnet list with VLANs and workloads", () => {
		const subnets = buildSubnetRequirements([
			{
				name: "web",
				cidr: "10.100.1.0/24",
				zone: "us-south-1",
				sourceVLANs: "10, 11",
				workloads: "vm:1",
			},
			{
				name: "",
				cidr: "",
				zone: "",
				sourceVLANs: "",
				workloads: "",
			},
		]);
		expect(subnets).toEqual([
			{
				name: "web",
				cidr: "10.100.1.0/24",
				zone: "us-south-1",
				source_vlan_ids: ["10", "11"],
				workloads: ["vm:1"],
			},
		]);
	});
});
