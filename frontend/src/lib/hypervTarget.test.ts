import { describe, expect, test } from "bun:test";
import {
	buildHyperVTargetRequirements,
	defaultHyperVNetworks,
	hyperVRequirementsComplete,
	isHyperVTargetView,
} from "./hypervTarget";

describe("hyper-v target design helpers", () => {
	test("detects the Hyper-V target view", () => {
		expect(isHyperVTargetView({ target_environment: "hyperv" })).toBe(true);
		expect(isHyperVTargetView({ platform: "classic" })).toBe(false);
	});

	test("builds cluster requirements without inventing storage", () => {
		const payload = buildHyperVTargetRequirements({
			clusterName: "hv-lab",
			nodes: [
				{
					id: "n1",
					logicalProcessors: "16",
					memoryMiB: "65536",
					reservedCPU: "2",
					reservedMemoryMiB: "4096",
				},
				{
					id: "n2",
					logicalProcessors: "16",
					memoryMiB: "65536",
					reservedCPU: "",
					reservedMemoryMiB: "",
				},
			],
			storageArchitecture: "CSV",
			storageCapacityGB: "2000",
			storageFreeGB: "1500",
			networks: defaultHyperVNetworks(),
			switches: [{ id: "vs-vm", name: "VMSwitch", vlan: "20" }],
		});
		expect(payload.hyperv.storage.architecture).toBe("CSV");
		expect(payload.hyperv.nodes).toHaveLength(2);
		expect(payload.hyperv.switches[0]?.vlan_id).toBe(20);
		expect(
			hyperVRequirementsComplete({
				clusterName: "hv-lab",
				nodes: [
					{
						id: "n1",
						logicalProcessors: "16",
						memoryMiB: "65536",
						reservedCPU: "",
						reservedMemoryMiB: "",
					},
					{
						id: "n2",
						logicalProcessors: "16",
						memoryMiB: "65536",
						reservedCPU: "",
						reservedMemoryMiB: "",
					},
				],
				storageArchitecture: "UNSPECIFIED",
				storageCapacityGB: "2000",
				storageFreeGB: "",
				networks: defaultHyperVNetworks(),
				switches: [{ id: "vs-vm", name: "VMSwitch", vlan: "" }],
			}),
		).toBe(false);
	});
});
