export type HyperVGap = {
	gap_id: string;
	resource_id: string;
	category: string;
	severity: "blocker" | "warning" | string;
	code: string;
	message: string;
	evidence?: string;
	remediation?: string;
	resolvable_by?: string;
	missing_info?: boolean;
};

export type HyperVDisk = {
	source_disk_id: string;
	label?: string;
	boot?: boolean;
	boot_source?: string;
	capacity_gb?: number;
	source_controller?: string;
	controller?: string;
	format?: string;
	provisioning?: string;
	conversion?: string;
	source_datastore?: string;
};

export type HyperVNIC = {
	source_nic_id: string;
	label?: string;
	source_adapter?: string;
	adapter?: string;
	source_port_group?: string;
	vlan_id?: number;
	addresses?: string[];
	switch_requirement?: string;
	connected?: boolean;
};

export type HyperVTarget = {
	profile_id?: string;
	generation?: number;
	firmware?: string;
	secure_boot?: boolean;
	secure_boot_template?: string;
	guest_family?: string;
	guest_os?: string;
	vcpus?: number;
	memory_mib?: number;
	boot_disk_id?: string;
	boot_disk_source?: string;
	disks?: HyperVDisk[];
	nics?: HyperVNIC[];
	integration_services?: string;
	migration_method?: string;
};

export type HyperVOption = {
	intent: string;
	profile_id?: string;
	generation?: number;
	firmware?: string;
	requires_decision?: boolean;
	rationale?: string;
};

export type HyperVCheck = {
	category?: string;
	status?: string;
	code?: string;
};

export type HyperVServer = {
	server_name?: string;
	resource_id?: string;
	resource_kind?: string;
	os?: string;
	issues?: string[];
	hyperv_target?: HyperVTarget;
	hyperv_options?: HyperVOption[];
	gaps?: HyperVGap[];
	mapping?: {
		hyperv_target?: HyperVTarget;
		hyperv_options?: HyperVOption[];
		gaps?: HyperVGap[];
		mapping?: { mapping_status?: string };
		selection?: { selected_intent?: string; selected_profile?: string };
		resource?: {
			source?: {
				vcpus?: number;
				ram_gb?: number;
				disks?: Array<{ id?: string; capacity_gb?: number; type?: string }>;
			};
		};
	};
	readiness?: {
		resource_id?: string;
		status?: string;
		score?: number;
		checks?: HyperVCheck[];
	};
};

export type HyperVView = {
	platform?: string;
	target_environment?: string;
	migration_path?: string;
	summary?: {
		total_servers?: number;
		ready?: number;
		needs_attention?: number;
		blocked?: number;
		avg_mri_score?: number;
		open_gaps?: number;
		blocker_gaps?: number;
		warning_gaps?: number;
	};
	gaps?: HyperVGap[];
	gap_summary?: {
		blockers?: number;
		warnings?: number;
		missing_info?: number;
		not_ready_vms?: number;
	};
	skipped_resources?: Array<{
		resource?: { id?: string; name?: string; reason?: string };
	}>;
	servers?: HyperVServer[];
};

export type HyperVFactRow = {
	resource_id: string;
	label: string;
	disks: Array<{ id: string; capacity_gb?: number }>;
	boot_disk_id: string;
	boot_mode: string;
	guest_os: string;
	secure_boot: "" | "true" | "false";
	intent: string;
};

export const HYPERV_CATEGORIES = [
	"OS",
	"DISK",
	"BOOT",
	"NETWORK",
	"WORKLOAD",
] as const;

export function isHyperVView(view: HyperVView | null | undefined) {
	return (
		view?.platform === "vmware" ||
		view?.target_environment === "hyperv" ||
		view?.migration_path === "VMWARE_TO_HYPERV"
	);
}

export function hypervTargetOf(s: HyperVServer) {
	return s.hyperv_target || s.mapping?.hyperv_target;
}

export function hypervOptionsOf(s: HyperVServer) {
	return s.hyperv_options || s.mapping?.hyperv_options || [];
}

export function hypervGapsOf(view: HyperVView | null | undefined): HyperVGap[] {
	if (!view) return [];
	const seen = new Set<string>();
	const out: HyperVGap[] = [];
	const push = (g: HyperVGap | undefined) => {
		if (!g?.gap_id || seen.has(g.gap_id)) return;
		seen.add(g.gap_id);
		out.push(g);
	};
	for (const g of view.gaps || []) push(g);
	for (const s of view.servers || []) {
		for (const g of s.gaps || s.mapping?.gaps || []) push(g);
	}
	return out;
}

export function blockerGaps(view: HyperVView | null | undefined) {
	return hypervGapsOf(view).filter((g) => g.severity === "blocker");
}

export function unacknowledgedBlockers(
	view: HyperVView | null | undefined,
	acknowledged: string[],
) {
	const acked = new Set(acknowledged);
	return blockerGaps(view).filter((g) => !acked.has(g.gap_id));
}

export function hypervSummary(view: HyperVView | null | undefined) {
	const servers = view?.servers || [];
	let ready = 0;
	let warnings = 0;
	let notReady = 0;
	for (const s of servers) {
		const status = s.readiness?.status;
		if (status === "READY") ready++;
		else if (status === "NOT_READY") notReady++;
		else if (status === "READY_WITH_WARNINGS") warnings++;
	}
	const gaps = hypervGapsOf(view);
	return {
		selected: view?.summary?.total_servers ?? servers.length,
		ready: view?.summary?.ready ?? ready,
		warnings: view?.summary?.needs_attention ?? warnings,
		notReady: view?.summary?.blocked ?? notReady,
		openGaps: gaps.length,
		blockers: gaps.filter((g) => g.severity === "blocker").length,
	};
}

export function buildHyperVFactsPayload(rows: HyperVFactRow[]) {
	const facts = rows
		.filter(
			(r) =>
				r.boot_disk_id.trim() ||
				r.boot_mode.trim() ||
				r.guest_os.trim() ||
				r.secure_boot,
		)
		.map((r) => ({
			resource_kind: "vm",
			resource_id: r.resource_id,
			...(r.boot_disk_id.trim() ? { boot_disk_id: r.boot_disk_id.trim() } : {}),
			...(r.boot_mode.trim() ? { boot_mode: r.boot_mode.trim() } : {}),
			...(r.guest_os.trim() ? { guest_os: r.guest_os.trim() } : {}),
			...(r.secure_boot ? { secure_boot: r.secure_boot === "true" } : {}),
		}));
	const choices = rows
		.filter((r) => r.intent)
		.map((r) => ({ resource_id: r.resource_id, intent: r.intent }));
	if (!facts.length && !choices.length) {
		throw new Error(
			"provide a boot disk, firmware, guest OS or Secure Boot fact",
		);
	}
	return { facts, choices };
}

export function hypervApprovalSelections(
	view: HyperVView | null | undefined,
	acknowledged: string[],
	intents: Array<{ resource_id: string; intent: string }> = [],
) {
	const missing = unacknowledgedBlockers(view, acknowledged);
	if (missing.length) {
		throw new Error(
			`acknowledge every blocker gap before approval: ${missing.map((g) => g.gap_id).join(", ")}`,
		);
	}
	const blockers = new Set(blockerGaps(view).map((g) => g.gap_id));
	return {
		acknowledged_gaps: acknowledged.filter((id) => blockers.has(id)),
		...(intents.length ? { profile_intents: intents } : {}),
	};
}

export function generationLabel(generation?: number) {
	if (generation === 1) return "Generation 1";
	if (generation === 2) return "Generation 2";
	return "Unknown generation";
}

export function memoryLabel(mib?: number) {
	if (!mib) return "—";
	if (mib % 1024 === 0) return `${mib / 1024} GB`;
	return `${mib} MiB`;
}

export function gapAction(g: HyperVGap) {
	if (g.missing_info) return "Supply the missing source fact";
	if (g.severity === "blocker")
		return "Acknowledge the blocker or remediate it";
	return "Review the warning";
}
