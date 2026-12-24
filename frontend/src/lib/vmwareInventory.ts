export type CanonicalDisk = {
	id?: string;
	label?: string;
	capacity_gb?: number | null;
	datastore?: string;
	controller?: string;
	thin_provisioned?: boolean;
	boot?: boolean;
};

export type CanonicalNic = {
	id?: string;
	label?: string;
	mac?: string;
	network?: string;
	adapter_type?: string;
	connected?: boolean;
	addresses?: string[];
	vlan_id?: number | null;
};

export type CanonicalEntity = {
	id?: string;
	kind?: string;
	name?: string;
	cpu?: number | null;
	memory_mib?: number | null;
	guest_os?: string;
	power_state?: string;
	firmware?: string;
	template?: boolean;
	datacenter?: string;
	cluster?: string;
	host?: string;
	capacity_gb?: number | null;
	free_gb?: number | null;
	vlan_id?: number | null;
	disks?: CanonicalDisk[];
	nics?: CanonicalNic[];
};

export type CanonicalInventory = {
	schema_version?: string;
	platform?: string;
	source_kind?: string;
	completeness?: string;
	entities?: CanonicalEntity[];
	findings?: Array<{ severity?: string; code?: string; message?: string }>;
};

export type VMwareDiscoveryOutput = {
	platform?: string;
	source_kind?: string;
	completeness?: string;
	collection_source?: string;
	selected_vms?: string[];
	warnings?: Array<{ code?: string; message?: string }>;
	blockers?: Array<{ code?: string; message?: string }>;
	findings?: Array<{ severity?: string; code?: string; message?: string }>;
	canonical_inventory?: CanonicalInventory;
};

export const VMWARE_TABS = [
	"Compute",
	"Hosts",
	"Storage",
	"Network",
	"Warnings",
	"Topology",
] as const;

export type VMwareTab = (typeof VMWARE_TABS)[number];

export function isVMwareDiscovery(
	output?: {
		platform?: string;
		canonical_inventory?: CanonicalInventory;
	} | null,
) {
	return (
		output?.platform === "vmware" ||
		output?.canonical_inventory?.platform === "vmware"
	);
}

export function displayFact(value?: number | null) {
	return value == null ? "—" : value;
}

export function entitiesOf(
	inventory: CanonicalInventory | undefined,
	kind: string,
) {
	return (inventory?.entities || []).filter((entity) => entity.kind === kind);
}

export function vmwareKpis(output: VMwareDiscoveryOutput) {
	const inventory = output.canonical_inventory;
	const vms = entitiesOf(inventory, "vm");
	let cpu = 0;
	let ramMiB = 0;
	const dcs = new Set<string>();
	for (const vm of vms) {
		if (vm.cpu != null) cpu += vm.cpu;
		if (vm.memory_mib != null) ramMiB += vm.memory_mib;
		if (vm.datacenter) dcs.add(vm.datacenter);
	}
	return [
		["Compute", vms.length],
		["CPU cores", cpu || "—"],
		["RAM (GB)", ramMiB ? Math.round(ramMiB / 1024) : "—"],
		["Datacenters", dcs.size],
		["Hosts", entitiesOf(inventory, "host").length],
		["Networks", entitiesOf(inventory, "network").length],
	] as const;
}

export function vmwareComputeRows(inventory?: CanonicalInventory) {
	return entitiesOf(inventory, "vm").map((vm) => [
		vm.id || "—",
		vm.name || "—",
		vm.template ? "template" : "vm",
		vm.guest_os || "—",
		displayFact(vm.cpu),
		displayFact(vm.memory_mib),
		vm.firmware || "—",
		vm.power_state || "—",
		vm.host || "—",
		vm.cluster || "—",
		vm.datacenter || "—",
	]);
}

export function vmwareHostRows(inventory?: CanonicalInventory) {
	const hosts = entitiesOf(inventory, "host").map((host) => [
		host.id || "—",
		"host",
		host.name || "—",
		host.cluster || "—",
		host.datacenter || "—",
		displayFact(host.cpu),
		displayFact(host.memory_mib),
		host.power_state || "—",
	]);
	const clusters = entitiesOf(inventory, "cluster").map((cluster) => [
		cluster.id || "—",
		"cluster",
		cluster.name || "—",
		"—",
		cluster.datacenter || "—",
		"—",
		"—",
		"—",
	]);
	return [...hosts, ...clusters];
}

export function vmwareDatastoreRows(inventory?: CanonicalInventory) {
	return entitiesOf(inventory, "datastore").map((store) => [
		store.id || "—",
		store.name || "—",
		store.datacenter || "—",
		displayFact(store.capacity_gb),
		displayFact(store.free_gb),
	]);
}

export function vmwareDiskRows(inventory?: CanonicalInventory) {
	return entitiesOf(inventory, "vm").flatMap((vm) =>
		(vm.disks || []).map((disk) => [
			vm.name || vm.id || "—",
			disk.label || disk.id || "—",
			disk.datastore || "—",
			disk.controller || "—",
			displayFact(disk.capacity_gb),
			disk.boot ? "yes" : "—",
		]),
	);
}

export function vmwareNetworkRows(inventory?: CanonicalInventory) {
	return entitiesOf(inventory, "network").map((network) => [
		network.id || "—",
		network.name || "—",
		network.datacenter || "—",
		displayFact(network.vlan_id),
	]);
}

export function vmwareNicRows(inventory?: CanonicalInventory) {
	return entitiesOf(inventory, "vm").flatMap((vm) =>
		(vm.nics || []).map((nic) => [
			vm.name || vm.id || "—",
			nic.label || nic.id || "—",
			nic.network || "—",
			nic.mac || "—",
			nic.adapter_type || "—",
			displayFact(nic.vlan_id),
			(nic.addresses || []).join(", ") || "—",
		]),
	);
}
