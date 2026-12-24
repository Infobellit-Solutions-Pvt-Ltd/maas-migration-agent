import { useState } from "react";
import {
	buildHyperVTargetRequirements,
	defaultHyperVNetworks,
	type HyperVNetworkInput,
	type HyperVNodeInput,
	type HyperVSwitchInput,
	type HyperVTargetView,
	hyperVRequirementsComplete,
} from "../../lib/hypervTarget";

type Props = {
	view?: HyperVTargetView;
	diagramSrc?: string;
	awaitingInput: boolean;
	awaitingApproval: boolean;
	reapproval: boolean;
	busy: boolean;
	message: string | null;
	selected: string;
	onSelected: (id: string) => void;
	onSubmit: (requirements: ReturnType<typeof buildHyperVTargetRequirements>) => void;
	onApprove: () => void;
};

const emptyNode = (id: string): HyperVNodeInput => ({
	id,
	logicalProcessors: "",
	memoryMiB: "",
	reservedCPU: "",
	reservedMemoryMiB: "",
});

export function HyperVTargetDesign({
	view,
	diagramSrc,
	awaitingInput,
	awaitingApproval,
	reapproval,
	busy,
	message,
	selected,
	onSelected,
	onSubmit,
	onApprove,
}: Props) {
	const [clusterName, setClusterName] = useState("hyperv-cluster");
	const [nodes, setNodes] = useState<HyperVNodeInput[]>([
		emptyNode("node-1"),
		emptyNode("node-2"),
	]);
	const [storageArchitecture, setStorageArchitecture] = useState("UNSPECIFIED");
	const [storageCapacityGB, setStorageCapacityGB] = useState("");
	const [storageFreeGB, setStorageFreeGB] = useState("");
	const [networks, setNetworks] = useState<HyperVNetworkInput[]>(
		defaultHyperVNetworks(),
	);
	const [switches, setSwitches] = useState<HyperVSwitchInput[]>([
		{ id: "vswitch-vm", name: "VMSwitch", vlan: "" },
	]);
	const draft = {
		clusterName,
		nodes,
		storageArchitecture,
		storageCapacityGB,
		storageFreeGB,
		networks,
		switches,
	};
	const options = view?.options || [];

	return (
		<>
			{reapproval ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						A plan revision requires Target Design reapproval.
					</p>
				</div>
			) : null}
			{(awaitingInput || !view) && (
				<div className="card" style={{ margin: "12px 20px" }}>
					<h2 className="panel-title">Hyper-V cluster requirements</h2>
					<p className="muted">
						Supply node capacity, storage architecture, and network roles. The
						agent does not invent a cluster or a storage default.
					</p>
					<label>
						Cluster name
						<input
							className="field"
							value={clusterName}
							onChange={(e) => setClusterName(e.target.value)}
						/>
					</label>
					<h4>Nodes</h4>
					{nodes.map((n, i) => (
						<div key={`node-${i}`} className="row" style={{ gap: 6, flexWrap: "wrap" }}>
							<input className="field" aria-label="Node id" placeholder="id" value={n.id} onChange={(e) => setNodes((rows) => rows.map((r, j) => (j === i ? { ...r, id: e.target.value } : r)))} />
							<input className="field" aria-label="Logical processors" placeholder="logical processors" value={n.logicalProcessors} onChange={(e) => setNodes((rows) => rows.map((r, j) => (j === i ? { ...r, logicalProcessors: e.target.value } : r)))} />
							<input className="field" aria-label="Memory MiB" placeholder="memory MiB" value={n.memoryMiB} onChange={(e) => setNodes((rows) => rows.map((r, j) => (j === i ? { ...r, memoryMiB: e.target.value } : r)))} />
							<input className="field" aria-label="Reserved CPU" placeholder="reserved CPU" value={n.reservedCPU} onChange={(e) => setNodes((rows) => rows.map((r, j) => (j === i ? { ...r, reservedCPU: e.target.value } : r)))} />
							<input className="field" aria-label="Reserved memory MiB" placeholder="reserved MiB" value={n.reservedMemoryMiB} onChange={(e) => setNodes((rows) => rows.map((r, j) => (j === i ? { ...r, reservedMemoryMiB: e.target.value } : r)))} />
						</div>
					))}
					<button className="btn" type="button" onClick={() => setNodes((rows) => [...rows, emptyNode(`node-${rows.length + 1}`)])}>
						Add node
					</button>
					<h4>Storage</h4>
					<div className="row" style={{ gap: 6, flexWrap: "wrap" }}>
						<select className="field" value={storageArchitecture} onChange={(e) => setStorageArchitecture(e.target.value)}>
							<option value="UNSPECIFIED">UNSPECIFIED</option>
							<option value="CSV">CSV</option>
							<option value="S2D">S2D</option>
							<option value="OTHER">OTHER</option>
						</select>
						<input className="field" placeholder="capacity GB" value={storageCapacityGB} onChange={(e) => setStorageCapacityGB(e.target.value)} />
						<input className="field" placeholder="free GB" value={storageFreeGB} onChange={(e) => setStorageFreeGB(e.target.value)} />
					</div>
					<h4>Network roles</h4>
					{networks.map((n, i) => (
						<div key={n.role} className="row" style={{ gap: 6, flexWrap: "wrap" }}>
							<span className="mono">{n.role}</span>
							<input className="field" placeholder="name" value={n.name} onChange={(e) => setNetworks((rows) => rows.map((r, j) => (j === i ? { ...r, name: e.target.value } : r)))} />
							<input className="field" placeholder="VLAN" value={n.vlan} onChange={(e) => setNetworks((rows) => rows.map((r, j) => (j === i ? { ...r, vlan: e.target.value } : r)))} />
							<input className="field" placeholder="CIDR" value={n.cidr} onChange={(e) => setNetworks((rows) => rows.map((r, j) => (j === i ? { ...r, cidr: e.target.value } : r)))} />
						</div>
					))}
					<h4>Virtual switches</h4>
					{switches.map((s, i) => (
						<div key={`sw-${i}`} className="row" style={{ gap: 6, flexWrap: "wrap" }}>
							<input className="field" placeholder="id" value={s.id} onChange={(e) => setSwitches((rows) => rows.map((r, j) => (j === i ? { ...r, id: e.target.value } : r)))} />
							<input className="field" placeholder="name" value={s.name} onChange={(e) => setSwitches((rows) => rows.map((r, j) => (j === i ? { ...r, name: e.target.value } : r)))} />
							<input className="field" placeholder="VLAN" value={s.vlan} onChange={(e) => setSwitches((rows) => rows.map((r, j) => (j === i ? { ...r, vlan: e.target.value } : r)))} />
						</div>
					))}
					<button className="btn" type="button" onClick={() => setSwitches((rows) => [...rows, { id: `vswitch-${rows.length + 1}`, name: "", vlan: "" }])}>
						Add switch
					</button>
					<button
						className="btn primary"
						type="button"
						style={{ marginTop: 12 }}
						disabled={busy || !hyperVRequirementsComplete(draft)}
						onClick={() => onSubmit(buildHyperVTargetRequirements(draft))}
					>
						Submit Hyper-V requirements
					</button>
				</div>
			)}
			{options.length ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<h2 className="panel-title">Cluster alternatives</h2>
					<div className="row" style={{ gap: 12, flexWrap: "wrap" }}>
						{options.map((o) => (
							<label key={o.id} className="card" style={{ minWidth: 240, padding: 12 }}>
								<input
									type="radio"
									name="hv-option"
									checked={selected === o.id}
									onChange={() => onSelected(o.id || "")}
								/>{" "}
								<strong>{o.name || o.id}</strong>
								<div className="muted">
									storage {o.hyperv?.storage_architecture || "—"} · fit{" "}
									{o.hyperv?.sizing?.fits ? "yes" : "no"} · failover{" "}
									{o.hyperv?.failover?.passed ? "pass" : "fail"}
								</div>
								<div className="muted">
									headroom CPU {o.hyperv?.sizing?.cpu_headroom_percent ?? "—"}% ·
									memory {o.hyperv?.sizing?.memory_headroom_percent ?? "—"}%
								</div>
								<div className="muted">{o.hyperv?.rationale}</div>
								{(o.hyperv?.risks || []).map((r) => (
									<div key={r} className="muted">
										risk: {r}
									</div>
								))}
								{(o.hyperv?.gaps || []).map((g) => (
									<div key={g.gap_id} className="muted">
										{g.severity}: {g.message}
									</div>
								))}
								{(o.hyperv?.placement || []).map((p) => (
									<div key={p.resource_id} className="mono">
										{p.resource_id} → {p.node_id}
									</div>
								))}
							</label>
						))}
					</div>
					{(view?.hyperv_gaps || []).length ? (
						<div style={{ marginTop: 12 }}>
							<h4>Flagged gaps</h4>
							{(view?.hyperv_gaps || []).map((g) => (
								<div key={g.gap_id} className="muted">
									{g.severity}: {g.message}
								</div>
							))}
						</div>
					) : null}
					{diagramSrc ? (
						<img
							src={diagramSrc}
							alt="Hyper-V cluster placement"
							style={{ width: "100%", marginTop: 12, background: "#fff" }}
						/>
					) : null}
					{awaitingApproval ? (
						<button
							className="btn primary"
							type="button"
							style={{ marginTop: 12 }}
							disabled={busy || !selected}
							onClick={onApprove}
						>
							Approve selected path
						</button>
					) : null}
				</div>
			) : null}
			{message ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						{message}
					</p>
				</div>
			) : null}
		</>
	);
}
