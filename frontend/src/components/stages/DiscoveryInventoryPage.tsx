import { useQuery } from "@tanstack/react-query";
import { useMemo, useState, type ReactNode } from "react";
import { getStageResult } from "../../lib/api";
import { resolveStageContext, type StageSearch } from "../../lib/stageNav";
import { stageResultAvailable } from "../../lib/stages";
import { useConsole } from "../../lib/useConsole";
import { StageChrome } from "./StageChrome";

type Resource = {
	id?: string;
	kind?: string;
	name?: string;
	public_ip?: string;
	private_ip?: string;
	vlan_ids?: string[];
	os?: string;
	cpu?: number;
	memory_mb?: number;
	disks?: Array<{ id?: string; type?: string; capacity_gb?: number }>;
	status?: string;
	datacenter?: string;
	storage_type?: string;
	capacity_gb?: number;
	vlan_number?: number | string;
	cidr?: string;
	network?: string;
	endpoint?: string;
	endpoint_ip?: string;
	firewall_rules?: Array<Record<string, unknown>>;
	managed_service?: { type?: string; region?: string; crn?: string };
};

type DiscoveryOutput = {
	account_id?: string | number;
	collection_source?: string;
	selected_vms?: string[];
	inventory?: { resources?: Resource[] };
	warnings?: Array<{ code?: string; message?: string }>;
	blockers?: Array<{ code?: string; message?: string }>;
	findings?: Array<{ severity?: string; code?: string; message?: string }>;
	communication_requirements?: Array<Record<string, string>>;
};

const TABS = [
	"Compute",
	"Storage",
	"Network",
	"Load balancers",
	"PaaS",
	"Warnings",
	"Topology",
] as const;

function vlanLabel(ids?: string[]) {
	return (ids || []).join(", ") || "—";
}

function disks(r: Resource) {
	return (
		(r.disks || [])
			.map((d) => (d.capacity_gb != null ? `${d.capacity_gb}GB` : d.id))
			.join(", ") || "—"
	);
}

export function DiscoveryInventoryPage({ search }: { search: StageSearch }) {
	const c = useConsole();
	const { projectId, executionId } = resolveStageContext(c.session, search);
	const [tab, setTab] = useState<(typeof TABS)[number]>("Compute");
	const [execOverride, setExecOverride] = useState(executionId);
	const stageRow = c.stages.find((s) => s.path === "discovery");
	const open = stageResultAvailable(stageRow);

	const eid =
		execOverride ||
		executionId ||
		stageRow?.current_execution_id ||
		"";

	const resultQuery = useQuery({
		queryKey: ["discovery-result", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && c.session.tenantId && open),
		queryFn: async () => {
			const raw = await getStageResult(
				c.session,
				projectId,
				"discovery",
				eid,
			);
			const body = raw as {
				output?: DiscoveryOutput;
				discovery_output?: DiscoveryOutput;
			} & DiscoveryOutput;
			return (body.output || body.discovery_output || body) as DiscoveryOutput;
		},
	});

	const artifact = resultQuery.data;
	const resources = artifact?.inventory?.resources || [];
	const byKind = (kind: string) => resources.filter((r) => r.kind === kind);

	const kpis = useMemo(() => {
		const compute = [...byKind("vm"), ...byKind("hardware")];
		let cpu = 0;
		let ram = 0;
		const dcs = new Set<string>();
		for (const r of compute) {
			if (r.cpu) cpu += r.cpu;
			if (r.memory_mb) ram += r.memory_mb;
			if (r.datacenter) dcs.add(r.datacenter);
		}
		const net =
			byKind("vlan").length + byKind("subnet").length + byKind("gateway").length;
		const fw = byKind("firewall").length;
		const paas = byKind("managed_service").length;
		return [
			["Compute", compute.length],
			["CPU cores", cpu],
			["RAM (GB)", Math.round(ram / 1024)],
			["Datacenters", dcs.size],
			["Network", net],
			["FW / PaaS", `${fw} / ${paas}`],
		] as const;
	}, [artifact]);

	function table(headers: string[], rows: Array<Array<string | number>>) {
		return (
			<table className="inv">
				<thead>
					<tr>
						{headers.map((h) => (
							<th key={h}>{h}</th>
						))}
					</tr>
				</thead>
				<tbody>
					{rows.length === 0 ? (
						<tr>
							<td colSpan={headers.length}>No rows</td>
						</tr>
					) : (
						rows.map((r, i) => (
							<tr key={i}>
								{r.map((cell, j) => (
									<td key={j} className="mono">
										{cell === "" || cell == null ? "—" : cell}
									</td>
								))}
							</tr>
						))
					)}
				</tbody>
			</table>
		);
	}

	let panel: ReactNode = null;
	if (!artifact) {
		panel = (
			<div style={{ padding: 16 }} className="muted">
				{resultQuery.isLoading
					? "Loading discovery result…"
					: projectId && eid
						? resultQuery.error?.message || "No artifact loaded."
						: "Run Discovery from Orchestration, then open this page with a project and execution id."}
			</div>
		);
	} else if (tab === "Compute") {
		panel = table(
			[
				"Resource ID",
				"Type",
				"Name",
				"Public IP",
				"Private IP",
				"VLANs",
				"OS",
				"CPU",
				"Memory MB",
				"Disks",
				"Status",
			],
			[...byKind("vm"), ...byKind("hardware")].map((r) => [
				r.id || "—",
				r.kind || "—",
				r.name || "—",
				r.public_ip || "—",
				r.private_ip || "—",
				vlanLabel(r.vlan_ids),
				r.os || "—",
				r.cpu ?? "—",
				r.memory_mb ?? "—",
				disks(r),
				r.status || "—",
			]),
		);
	} else if (tab === "Storage") {
		panel = (
			<>
				{table(
					["Resource", "Name", "DC", "Type", "GB"],
					byKind("storage").map((r) => [
						r.id || "—",
						r.name || "—",
						r.datacenter || "—",
						r.storage_type || "—",
						r.capacity_gb ?? "—",
					]),
				)}
				<div style={{ padding: 12 }} className="kicker">
					Local disks on compute
				</div>
				{table(
					["Host", "Disk", "Type", "GB"],
					[...byKind("vm"), ...byKind("hardware")].flatMap((r) =>
						(r.disks || []).map((d) => [
							r.id || "—",
							d.id || "—",
							d.type || "local",
							d.capacity_gb ?? "—",
						]),
					),
				)}
			</>
		);
	} else if (tab === "Network") {
		panel = (
			<>
				<div style={{ padding: 12 }} className="kicker">
					VLANs
				</div>
				{table(
					["ID", "Name", "Number", "DC"],
					byKind("vlan").map((r) => [
						r.id || "—",
						r.name || "—",
						r.vlan_number ?? "—",
						r.datacenter || "—",
					]),
				)}
				<div style={{ padding: 12 }} className="kicker">
					Subnets
				</div>
				{table(
					["ID", "CIDR", "VLAN", "DC"],
					byKind("subnet").map((r) => [
						r.id || "—",
						r.cidr || r.network || "—",
						vlanLabel(r.vlan_ids),
						r.datacenter || "—",
					]),
				)}
			</>
		);
	} else if (tab === "Load balancers") {
		panel = table(
			["ID", "Name", "DC", "Endpoint"],
			byKind("load_balancer").map((r) => [
				r.id || "—",
				r.name || "—",
				r.datacenter || "—",
				r.endpoint || r.endpoint_ip || "—",
			]),
		);
	} else if (tab === "PaaS") {
		panel = table(
			["ID", "Type", "Region", "CRN"],
			byKind("managed_service").map((r) => {
				const m = r.managed_service || {};
				return [r.id || "—", m.type || "—", m.region || "—", m.crn || "—"];
			}),
		);
	} else if (tab === "Warnings") {
		const rows = [
			...(artifact.blockers || []).map((b) => [
				"blocker",
				b.code || "—",
				b.message || "—",
			]),
			...(artifact.warnings || []).map((w) => [
				"warning",
				w.code || "—",
				w.message || "—",
			]),
			...(artifact.findings || []).map((f) => [
				f.severity || "finding",
				f.code || "—",
				f.message || "—",
			]),
		];
		panel = table(["Kind", "Code", "Detail"], rows);
	} else {
		panel = (
			<div style={{ padding: 16 }}>
				Topology is owned by Source Design. Approve Discovery, then open Source
				Design.
			</div>
		);
	}

	return (
		<StageChrome
			active="Discovery"
			mark="DI"
			title="Discovery inventory"
			subtitle={
				artifact
					? `account ${artifact.account_id ?? "—"} · source ${artifact.collection_source ?? "—"} · selected ${(artifact.selected_vms || []).join(", ") || "—"}`
					: "Load a discovery-output.v1 artifact from a live execution"
			}
			actions={
				<>
					<input
						className="field"
						style={{ minWidth: 220 }}
						placeholder="execution id"
						value={execOverride || eid}
						onChange={(e) => setExecOverride(e.target.value)}
					/>
					<button
						className="btn"
						type="button"
						onClick={() => void resultQuery.refetch()}
					>
						Reload
					</button>
				</>
			}
		>
			{!projectId ? (
				<div className="card" style={{ margin: 20 }}>
					<p className="muted">No project in session. Create one on Orchestration.</p>
				</div>
			) : !open ? (
				<div className="card" style={{ margin: 20 }}>
					<p className="muted" style={{ margin: 0 }}>
						Discovery has no result yet. Run Discovery from Orchestration first.
					</p>
				</div>
			) : (
				<>
					<div className="kpis">
						{kpis.map(([k, v]) => (
							<div key={k} className="kpi">
								<div className="kicker">{k}</div>
								<b>{v}</b>
							</div>
						))}
					</div>
					<div className="tabs">
						{TABS.map((t) => (
							<button
								key={t}
								type="button"
								className={`tab ${t === tab ? "on" : ""}`}
								onClick={() => setTab(t)}
							>
								{t}
							</button>
						))}
					</div>
					<main className="panel">
						<div className="table-wrap">{panel}</div>
					</main>
				</>
			)}
		</StageChrome>
	);
}
