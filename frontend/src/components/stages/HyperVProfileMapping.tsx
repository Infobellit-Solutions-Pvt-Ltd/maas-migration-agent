import { useEffect, useMemo, useState } from "react";
import {
	blockerGaps,
	buildHyperVFactsPayload,
	gapAction,
	generationLabel,
	HYPERV_CATEGORIES,
	type HyperVFactRow,
	type HyperVView,
	hypervGapsOf,
	hypervOptionsOf,
	hypervSummary,
	hypervTargetOf,
	memoryLabel,
	unacknowledgedBlockers,
} from "../../lib/hyperv";

type Props = {
	view: HyperVView;
	awaitingInput: boolean;
	awaitingApproval: boolean;
	busy: boolean;
	message: string | null;
	acknowledged: string[];
	onAcknowledged: (ids: string[]) => void;
	onSubmitFacts: (patch: ReturnType<typeof buildHyperVFactsPayload>) => void;
	onApprove: () => void;
};

export function HyperVProfileMapping({
	view,
	awaitingInput,
	awaitingApproval,
	busy,
	message,
	acknowledged,
	onAcknowledged,
	onSubmitFacts,
	onApprove,
}: Props) {
	const [tab, setTab] = useState<"mapping" | "compatibility" | "gaps">(
		"mapping",
	);
	const [rows, setRows] = useState<HyperVFactRow[]>([]);
	const [localErr, setLocalErr] = useState<string | null>(null);
	const servers = view.servers || [];
	const summary = hypervSummary(view);
	const gaps = hypervGapsOf(view);
	const blockers = blockerGaps(view);
	const missing = unacknowledgedBlockers(view, acknowledged);
	const missingInfo = gaps.filter((g) => g.missing_info);

	const derived = useMemo<HyperVFactRow[]>(
		() =>
			servers
				.filter((s) => s.resource_id)
				.map((s) => {
					const target = hypervTargetOf(s);
					const disks = (target?.disks || [])
						.filter((d) => d.source_disk_id)
						.map((d) => ({ id: d.source_disk_id, capacity_gb: d.capacity_gb }));
					if (!disks.length) {
						for (const d of s.mapping?.resource?.source?.disks || []) {
							if (d.id) disks.push({ id: d.id, capacity_gb: d.capacity_gb });
						}
					}
					return {
						resource_id: s.resource_id ?? "",
						label: s.server_name || s.resource_id || "",
						disks,
						boot_disk_id: "",
						boot_mode: "",
						guest_os: "",
						secure_boot: "",
						intent:
							s.mapping?.selection?.selected_intent || "preserve_firmware",
					};
				}),
		[servers],
	);

	useEffect(() => {
		setRows((prev) => {
			const byId = new Map(prev.map((r) => [r.resource_id, r]));
			return derived.map((r) => {
				const old = byId.get(r.resource_id);
				return old ? { ...r, ...old, disks: r.disks, label: r.label } : r;
			});
		});
	}, [derived]);

	const update = (id: string, patch: Partial<HyperVFactRow>) => {
		setRows((prev) =>
			prev.map((r) => (r.resource_id === id ? { ...r, ...patch } : r)),
		);
	};

	const toggle = (id: string) => {
		onAcknowledged(
			acknowledged.includes(id)
				? acknowledged.filter((g) => g !== id)
				: [...acknowledged, id],
		);
	};

	const submit = () => {
		try {
			setLocalErr(null);
			onSubmitFacts(buildHyperVFactsPayload(rows));
		} catch (err) {
			setLocalErr(err instanceof Error ? err.message : String(err));
		}
	};

	const showFacts = awaitingInput || missingInfo.length > 0;

	return (
		<>
			<div className="cards" style={{ margin: "14px 20px" }}>
				<div className="card">
					<div className="muted">Selected VMs</div>
					<strong>{summary.selected}</strong>
				</div>
				<div className="card">
					<div className="muted">Ready</div>
					<strong>{summary.ready}</strong>
				</div>
				<div className="card">
					<div className="muted">Ready with warnings</div>
					<strong>{summary.warnings}</strong>
				</div>
				<div className="card">
					<div className="muted">Not ready</div>
					<strong>{summary.notReady}</strong>
				</div>
				<div className="card">
					<div className="muted">Open gaps</div>
					<strong>{summary.openGaps}</strong>
				</div>
			</div>

			{showFacts ? (
				<div className="op-panel card" style={{ margin: "14px 20px" }}>
					<h2 className="panel-title">Missing Hyper-V input</h2>
					<p className="muted">
						Supply boot disk, firmware, guest OS or Secure Boot. Boot disk is
						never inferred.
					</p>
					{rows.map((r) => {
						const vmGaps = gaps.filter(
							(g) => g.resource_id === r.resource_id && g.missing_info,
						);
						return (
							<div
								key={r.resource_id}
								className="row"
								style={{
									flexWrap: "wrap",
									gap: 8,
									marginBottom: 10,
									alignItems: "center",
								}}
							>
								<span className="mono" style={{ minWidth: 140 }}>
									{r.label}
									{vmGaps.length
										? ` · ${vmGaps.map((g) => g.code).join(", ")}`
										: ""}
								</span>
								<select
									className="field"
									aria-label={`Boot disk for ${r.label}`}
									value={r.boot_disk_id}
									onChange={(e) =>
										update(r.resource_id, { boot_disk_id: e.target.value })
									}
								>
									<option value="">Boot disk…</option>
									{r.disks.map((d) => (
										<option key={d.id} value={d.id}>
											{d.id}
											{d.capacity_gb != null ? ` (${d.capacity_gb} GB)` : ""}
										</option>
									))}
								</select>
								{!r.disks.length ? (
									<input
										className="field"
										placeholder="boot_disk_id"
										value={r.boot_disk_id}
										onChange={(e) =>
											update(r.resource_id, { boot_disk_id: e.target.value })
										}
									/>
								) : null}
								<select
									className="field"
									aria-label={`Firmware for ${r.label}`}
									value={r.boot_mode}
									onChange={(e) =>
										update(r.resource_id, { boot_mode: e.target.value })
									}
								>
									<option value="">Firmware…</option>
									<option value="bios">BIOS</option>
									<option value="uefi">UEFI</option>
								</select>
								<input
									className="field"
									placeholder="Guest OS"
									aria-label={`Guest OS for ${r.label}`}
									value={r.guest_os}
									onChange={(e) =>
										update(r.resource_id, { guest_os: e.target.value })
									}
								/>
								<select
									className="field"
									aria-label={`Secure Boot for ${r.label}`}
									value={r.secure_boot}
									onChange={(e) =>
										update(r.resource_id, {
											secure_boot: e.target
												.value as HyperVFactRow["secure_boot"],
										})
									}
								>
									<option value="">Secure Boot…</option>
									<option value="true">Enabled</option>
									<option value="false">Disabled</option>
								</select>
								<select
									className="field"
									aria-label={`Hyper-V intent for ${r.label}`}
									value={r.intent}
									onChange={(e) =>
										update(r.resource_id, { intent: e.target.value })
									}
								>
									<option value="preserve_firmware">Preserve firmware</option>
									<option value="convert_to_gen2">
										Convert to Generation 2
									</option>
								</select>
							</div>
						);
					})}
					<button
						className="btn primary"
						type="button"
						disabled={busy || !rows.length}
						onClick={submit}
					>
						Submit Hyper-V facts
					</button>
				</div>
			) : null}

			<div className="toolbar" style={{ padding: "0 20px" }}>
				<div className="tabs">
					<button
						type="button"
						className={`tab ${tab === "mapping" ? "on" : ""}`}
						onClick={() => setTab("mapping")}
					>
						Hyper-V mapping
					</button>
					<button
						type="button"
						className={`tab ${tab === "compatibility" ? "on" : ""}`}
						onClick={() => setTab("compatibility")}
					>
						Compatibility
					</button>
					<button
						type="button"
						className={`tab ${tab === "gaps" ? "on" : ""}`}
						onClick={() => setTab("gaps")}
					>
						Gaps
					</button>
				</div>
			</div>

			{tab === "mapping" ? (
				<div className="cards" style={{ margin: "14px 20px 28px" }}>
					{servers.length === 0 ? (
						<div className="muted">No VMware VMs in this Hyper-V mapping.</div>
					) : null}
					{servers.map((s) => {
						const t = hypervTargetOf(s);
						const src = s.mapping?.resource?.source;
						const options = hypervOptionsOf(s);
						return (
							<div key={s.resource_id} className="card">
								<h3 style={{ margin: "0 0 4px", fontSize: 16 }}>
									{s.server_name || s.resource_id}
								</h3>
								<div className="muted" style={{ marginBottom: 10 }}>
									{t?.profile_id || "No Hyper-V profile"} ·{" "}
									{generationLabel(t?.generation)} ·{" "}
									{s.readiness?.status ||
										s.mapping?.mapping?.mapping_status ||
										"—"}
								</div>
								<div className="table-wrap">
									<table className="inv">
										<thead>
											<tr>
												<th>Item</th>
												<th>VMware source</th>
												<th>Hyper-V profile</th>
											</tr>
										</thead>
										<tbody>
											<tr>
												<td>Firmware</td>
												<td className="mono">
													{options.find((o) => o.intent === "preserve_firmware")
														?.firmware ||
														t?.firmware ||
														"—"}
												</td>
												<td className="mono">
													{generationLabel(t?.generation)}
													{t?.firmware ? ` · ${t.firmware}` : ""}
												</td>
											</tr>
											<tr>
												<td>Secure Boot</td>
												<td className="mono">{s.os || t?.guest_os || "—"}</td>
												<td className="mono">
													{t
														? t.secure_boot
															? `On${t.secure_boot_template ? ` · ${t.secure_boot_template}` : ""}`
															: "Off"
														: "—"}
												</td>
											</tr>
											<tr>
												<td>CPU</td>
												<td className="mono">
													{src?.vcpus != null ? `${src.vcpus} vCPU` : "—"}
												</td>
												<td className="mono">
													{t?.vcpus != null ? `${t.vcpus} vCPU` : "—"}
												</td>
											</tr>
											<tr>
												<td>Memory</td>
												<td className="mono">
													{src?.ram_gb != null ? `${src.ram_gb} GB` : "—"}
												</td>
												<td className="mono">{memoryLabel(t?.memory_mib)}</td>
											</tr>
											{(t?.disks || []).map((d) => (
												<tr key={d.source_disk_id}>
													<td>Disk {d.label || d.source_disk_id}</td>
													<td className="mono">
														{d.capacity_gb != null
															? `${d.capacity_gb} GB`
															: "unknown"}{" "}
														· {d.source_controller || "unknown controller"}
														{d.boot
															? ` · boot (${d.boot_source || "unknown"})`
															: ""}
													</td>
													<td className="mono">
														{d.format || "vhdx"} on {d.controller || "—"}
														{d.conversion ? ` · ${d.conversion}` : ""}
														{d.provisioning ? ` · ${d.provisioning}` : ""}
													</td>
												</tr>
											))}
											{(t?.nics || []).map((n) => (
												<tr key={n.source_nic_id}>
													<td>NIC {n.label || n.source_nic_id}</td>
													<td className="mono">
														{n.source_adapter || "unknown"} ·{" "}
														{n.source_port_group || "no port group"}
														{n.vlan_id != null ? ` · VLAN ${n.vlan_id}` : ""}
													</td>
													<td className="mono">
														{n.adapter || "synthetic"} ·{" "}
														{n.switch_requirement || "switch requirement"}
													</td>
												</tr>
											))}
										</tbody>
									</table>
								</div>
								{options.length ? (
									<div style={{ marginTop: 10 }}>
										<div className="muted">Alternative profiles</div>
										<ul style={{ margin: "6px 0 0", paddingLeft: 18 }}>
											{options.map((o) => (
												<li key={o.intent} className="mono">
													{o.intent} → {o.profile_id} ·{" "}
													{generationLabel(o.generation)}
													{o.requires_decision
														? " · requires a boot-conversion decision"
														: ""}
													{o.rationale ? ` · ${o.rationale}` : ""}
												</li>
											))}
										</ul>
									</div>
								) : null}
								{(t?.nics || []).length ? (
									<p className="muted" style={{ marginBottom: 0 }}>
										Switch requirements are recorded for Target Design. No
										Hyper-V host or virtual switch is assigned here.
									</p>
								) : null}
							</div>
						);
					})}
					{(view.skipped_resources || []).length ? (
						<div className="card">
							<div className="muted">Skipped</div>
							{(view.skipped_resources || []).map((s) => (
								<div key={s.resource?.id} className="mono">
									{s.resource?.name || s.resource?.id} ·{" "}
									{s.resource?.reason || "skipped"}
								</div>
							))}
						</div>
					) : null}
				</div>
			) : null}

			{tab === "compatibility" ? (
				<div className="table-wrap" style={{ margin: "14px 20px 28px" }}>
					<table className="inv">
						<thead>
							<tr>
								<th>VM</th>
								<th>Status</th>
								{HYPERV_CATEGORIES.map((cat) => (
									<th key={cat}>{cat}</th>
								))}
							</tr>
						</thead>
						<tbody>
							{servers.map((s) => (
								<tr key={s.resource_id}>
									<td className="mono">{s.server_name || s.resource_id}</td>
									<td className="mono">{s.readiness?.status || "—"}</td>
									{HYPERV_CATEGORIES.map((cat) => {
										const check = (s.readiness?.checks || []).find(
											(c) => c.category === cat,
										);
										return (
											<td key={cat} className="mono">
												{check?.status || "—"}
												{check?.code ? ` · ${check.code}` : ""}
											</td>
										);
									})}
								</tr>
							))}
						</tbody>
					</table>
				</div>
			) : null}

			{tab === "gaps" ? (
				<div className="table-wrap" style={{ margin: "14px 20px 28px" }}>
					<table className="inv">
						<thead>
							<tr>
								<th>VM</th>
								<th>Severity</th>
								<th>Category</th>
								<th>Gap</th>
								<th>Remediation</th>
								<th>Action</th>
							</tr>
						</thead>
						<tbody>
							{gaps.length === 0 ? (
								<tr>
									<td colSpan={6} className="muted">
										No Hyper-V gaps.
									</td>
								</tr>
							) : (
								gaps.map((g) => (
									<tr key={g.gap_id}>
										<td className="mono">{g.resource_id}</td>
										<td className="mono">{g.severity}</td>
										<td className="mono">{g.category}</td>
										<td>
											<div className="mono">{g.code}</div>
											<div>{g.message}</div>
											{g.evidence ? (
												<div className="muted">{g.evidence}</div>
											) : null}
										</td>
										<td>{g.remediation || "—"}</td>
										<td>
											{gapAction(g)}
											{g.severity === "blocker" ? (
												<label style={{ display: "block", marginTop: 6 }}>
													<input
														type="checkbox"
														checked={acknowledged.includes(g.gap_id)}
														onChange={() => toggle(g.gap_id)}
													/>{" "}
													Acknowledge
												</label>
											) : null}
										</td>
									</tr>
								))
							)}
						</tbody>
					</table>
				</div>
			) : null}

			<div className="op-panel card" style={{ margin: "14px 20px 28px" }}>
				<h2 className="panel-title">Hyper-V approval</h2>
				{blockers.length ? (
					<>
						<p className="muted">
							{missing.length
								? `${missing.length} blocker gap${missing.length === 1 ? "" : "s"} still unacknowledged.`
								: "Every blocker gap is acknowledged."}
						</p>
						{blockers.map((g) => (
							<label
								key={g.gap_id}
								style={{ display: "block", marginBottom: 6 }}
							>
								<input
									type="checkbox"
									checked={acknowledged.includes(g.gap_id)}
									onChange={() => toggle(g.gap_id)}
								/>{" "}
								<span className="mono">{g.gap_id}</span> · {g.message}
							</label>
						))}
						<button
							className="btn"
							type="button"
							style={{ marginTop: 8 }}
							onClick={() => onAcknowledged(blockers.map((g) => g.gap_id))}
						>
							Acknowledge all blockers
						</button>
					</>
				) : (
					<p className="muted">No blocker gaps need acknowledgment.</p>
				)}
				<div style={{ marginTop: 10 }}>
					<button
						className="btn primary"
						type="button"
						disabled={busy || !awaitingApproval || missing.length > 0}
						onClick={onApprove}
					>
						Approve Hyper-V mapping
					</button>
				</div>
				{localErr || message ? (
					<pre
						className="mono"
						style={{ marginTop: 8, whiteSpace: "pre-wrap" }}
					>
						{localErr || message}
					</pre>
				) : null}
			</div>
		</>
	);
}
