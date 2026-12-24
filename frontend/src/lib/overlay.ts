export type OverlayCorrectionInput = {
	resourceKey: string;
	field: string;
	value: string;
	reason: string;
};

export type OverlayComponentInput = {
	id: string;
	kind: string;
	name: string;
	reason: string;
	relationTarget?: string;
	vlanId?: string;
};

export type OverlayPayload = {
	added_components: Array<{
		id: string;
		kind: string;
		name: string;
		reason: string;
		attributes?: Record<string, unknown>;
		relations?: Array<{ type: string; target: string }>;
	}>;
	corrections: Array<{
		resource_key: string;
		field: string;
		value: unknown;
		reason: string;
	}>;
};

const numericFields = new Set([
	"cpu",
	"memory_mib",
	"memory",
	"memory_mb",
	"disk_capacity",
	"capacity_gb",
	"vlan_id",
	"vlan",
]);

export function buildOverlayPayload(
	corrections: OverlayCorrectionInput[],
	components: OverlayComponentInput[],
): OverlayPayload {
	return {
		added_components: components
			.filter((c) => c.id.trim() && c.kind.trim())
			.map((c) => {
				const attributes: Record<string, unknown> = {};
				if (c.vlanId?.trim()) attributes.vlan_id = Number(c.vlanId);
				const relationType =
					c.kind === "switch" ? "HOST_USES_SWITCH" : "PORT_GROUP_ON_SWITCH";
				return {
					id: c.id.trim(),
					kind: c.kind.trim(),
					name: c.name.trim() || c.id.trim(),
					reason: c.reason.trim(),
					...(Object.keys(attributes).length ? { attributes } : {}),
					...(c.relationTarget?.trim()
						? {
								relations: [
									{ type: relationType, target: c.relationTarget.trim() },
								],
							}
						: {}),
				};
			}),
		corrections: corrections
			.filter((c) => c.resourceKey.trim() && c.field.trim())
			.map((c) => ({
				resource_key: c.resourceKey.trim(),
				field: c.field.trim(),
				value: numericFields.has(c.field.trim()) ? Number(c.value) : c.value,
				reason: c.reason.trim(),
			})),
	};
}

export function parseOverlayJSON(text: string): Record<string, unknown> {
	const parsed = JSON.parse(text) as Record<string, unknown>;
	if (Array.isArray(parsed.additions) && !Array.isArray(parsed.added_components)) {
		parsed.added_components = parsed.additions;
		delete parsed.additions;
	}
	if (!Array.isArray(parsed.added_components)) parsed.added_components = [];
	if (!Array.isArray(parsed.corrections)) parsed.corrections = [];
	return parsed;
}

export type VMwareEntity = {
	id: string;
	kind: string;
	name: string;
	origin?: string;
	notes?: string;
	cpu?: number;
	memory_mib?: number;
	guest_os?: string;
	firmware?: string;
	power_state?: string;
	datacenter?: string;
	cluster?: string;
	host?: string;
	vlan_id?: number;
	capacity_gb?: number;
	switch_type?: string;
	network?: string;
	parent_vm?: string;
	datastore?: string;
	disks?: Array<{
		id: string;
		label?: string;
		capacity_gb?: number;
		datastore?: string;
		controller?: string;
		boot?: boolean;
		rdm?: boolean;
		rdm_compatibility?: string;
	}>;
	nics?: Array<{
		id: string;
		label?: string;
		network?: string;
		vlan_id?: number;
		addresses?: string[];
		adapter_type?: string;
		trunk?: boolean;
		private_vlan?: boolean;
		opaque?: boolean;
	}>;
	template?: boolean;
	guest_id?: string;
	architecture?: string;
	secure_boot?: boolean;
	secure_boot_known?: boolean;
	hardware_version?: string;
	tools_status?: string;
	tools_running_status?: string;
	snapshot_count?: number;
	passthrough_devices?: number;
	cores_per_socket?: number;
	vmware_facts_known?: boolean;
};

export const vmwareGroups: Array<{ kind: string; label: string }> = [
	{ kind: "vcenter", label: "vCenter" },
	{ kind: "datacenter", label: "Datacenters" },
	{ kind: "cluster", label: "Clusters" },
	{ kind: "host", label: "Hosts" },
	{ kind: "vm", label: "Virtual machines" },
	{ kind: "disk", label: "Disks" },
	{ kind: "datastore", label: "Datastores" },
	{ kind: "switch", label: "Switches" },
	{ kind: "network", label: "Port groups" },
	{ kind: "nic", label: "VM NICs" },
];

export function groupVMwareEntities(entities: VMwareEntity[]) {
	return vmwareGroups
		.map((g) => ({
			...g,
			items: entities.filter((e) => e.kind === g.kind),
		}))
		.filter((g) => g.items.length > 0);
}

export type SubnetInput = {
	name: string;
	cidr: string;
	zone: string;
	sourceVLANs: string;
	workloads: string;
};

export function buildSubnetRequirements(rows: SubnetInput[]) {
	return rows
		.filter((r) => r.cidr.trim())
		.map((r, i) => {
			const split = (s: string) =>
				s
					.split(/[\s,]+/)
					.map((x) => x.trim())
					.filter(Boolean);
			return {
				name: r.name.trim() || `subnet-${i + 1}`,
				cidr: r.cidr.trim(),
				...(r.zone.trim() ? { zone: r.zone.trim() } : {}),
				source_vlan_ids: split(r.sourceVLANs),
				workloads: split(r.workloads),
			};
		});
}
