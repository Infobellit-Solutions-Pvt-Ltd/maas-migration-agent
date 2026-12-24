export type HyperVNodeInput = {
	id: string;
	logicalProcessors: string;
	memoryMiB: string;
	reservedCPU: string;
	reservedMemoryMiB: string;
};

export type HyperVNetworkInput = {
	id: string;
	name: string;
	role: string;
	vlan: string;
	cidr: string;
};

export type HyperVSwitchInput = {
	id: string;
	name: string;
	vlan: string;
};

export type HyperVTargetRequirementsInput = {
	clusterName: string;
	nodes: HyperVNodeInput[];
	storageArchitecture: string;
	storageCapacityGB: string;
	storageFreeGB: string;
	networks: HyperVNetworkInput[];
	switches: HyperVSwitchInput[];
	sizingPolicyID?: string;
};

export type HyperVTargetView = {
	platform?: string;
	target_environment?: string;
	migration_path?: string;
	summary?: { status?: string; option_count?: number; recommended_option?: string };
	options?: Array<{
		id?: string;
		name?: string;
		hyperv?: {
			cluster_name?: string;
			storage_architecture?: string;
			rationale?: string;
			risks?: string[];
			gaps?: Array<{ gap_id?: string; severity?: string; message?: string }>;
			sizing?: {
				fits?: boolean;
				required_memory_mib?: number;
				available_memory_mib?: number;
				cpu_headroom_percent?: number;
				memory_headroom_percent?: number;
			};
			failover?: { passed?: boolean; evidence?: string[] };
			placement?: Array<{ resource_id?: string; node_id?: string }>;
		};
	}>;
	hyperv_gaps?: Array<{ gap_id?: string; severity?: string; message?: string }>;
	sizing_policy_id?: string;
};

export function isHyperVTargetView(view: HyperVTargetView | null | undefined) {
	if (!view) return false;
	return (
		view.target_environment === "hyperv" ||
		view.migration_path === "VMWARE_TO_HYPERV" ||
		view.platform === "vmware"
	);
}

export function defaultHyperVNetworks(): HyperVNetworkInput[] {
	return [
		{ id: "mgmt", name: "Management", role: "management", vlan: "", cidr: "" },
		{ id: "cluster", name: "Cluster", role: "cluster", vlan: "", cidr: "" },
		{
			id: "live",
			name: "Live Migration",
			role: "live_migration",
			vlan: "",
			cidr: "",
		},
		{ id: "vm", name: "VM workload", role: "vm_workload", vlan: "", cidr: "" },
	];
}

export function buildHyperVTargetRequirements(
	input: HyperVTargetRequirementsInput,
) {
	const num = (s: string) => {
		const n = Number(s);
		return Number.isFinite(n) ? n : 0;
	};
	const vlan = (s: string) => {
		if (!s.trim()) return undefined;
		const n = Number(s);
		return Number.isFinite(n) ? n : undefined;
	};
	return {
		hyperv: {
			cluster_name: input.clusterName.trim(),
			nodes: input.nodes
				.filter((n) => n.id.trim())
				.map((n) => ({
					id: n.id.trim(),
					logical_processors: num(n.logicalProcessors),
					memory_mib: num(n.memoryMiB),
					...(num(n.reservedCPU) ? { reserved_cpu: num(n.reservedCPU) } : {}),
					...(num(n.reservedMemoryMiB)
						? { reserved_memory_mib: num(n.reservedMemoryMiB) }
						: {}),
				})),
			storage: {
				architecture: input.storageArchitecture || "UNSPECIFIED",
				capacity_gb: num(input.storageCapacityGB),
				free_gb: num(input.storageFreeGB),
			},
			networks: input.networks
				.filter((n) => n.role.trim())
				.map((n) => ({
					id: n.id.trim() || n.role.trim(),
					name: n.name.trim() || n.role.trim(),
					role: n.role.trim(),
					...(vlan(n.vlan) != null ? { vlan_id: vlan(n.vlan) } : {}),
					...(n.cidr.trim() ? { cidr: n.cidr.trim() } : {}),
				})),
			switches: input.switches
				.filter((s) => s.id.trim() || s.name.trim())
				.map((s, i) => ({
					id: s.id.trim() || `vswitch-${i + 1}`,
					name: s.name.trim() || s.id.trim() || `vswitch-${i + 1}`,
					...(vlan(s.vlan) != null ? { vlan_id: vlan(s.vlan) } : {}),
				})),
			sizing_policy_id: input.sizingPolicyID || "hyperv-cluster-sizing",
		},
	};
}

export function hyperVRequirementsComplete(
	input: HyperVTargetRequirementsInput,
) {
	const built = buildHyperVTargetRequirements(input).hyperv;
	const roles = new Set(built.networks.map((n) => n.role));
	return (
		Boolean(built.cluster_name) &&
		built.nodes.length >= 2 &&
		built.nodes.every((n) => n.logical_processors > 0 && n.memory_mib > 0) &&
		built.storage.architecture !== "UNSPECIFIED" &&
		(built.storage.capacity_gb > 0 || built.storage.free_gb > 0) &&
		["management", "cluster", "live_migration", "vm_workload"].every((r) =>
			roles.has(r),
		) &&
		built.switches.length > 0
	);
}
