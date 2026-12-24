import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState } from "react";
import {
	ApiError,
	approveStage,
	editStageInput,
	getSourceDesignDiagramXml,
	getStage,
	getStageResult,
	listExecutions,
	listRevisions,
	listStageArtifacts,
	listStageTools,
	replaceSourceDesignDiagram,
} from "../../lib/api";
import {
	buildOverlayPayload,
	groupVMwareEntities,
	type OverlayComponentInput,
	type OverlayCorrectionInput,
	parseOverlayJSON,
	type VMwareEntity,
} from "../../lib/overlay";
import { resolveStageContext, type StageSearch } from "../../lib/stageNav";
import { stageResultAvailable } from "../../lib/stages";
import { useConsole } from "../../lib/useConsole";
import { DrawioEmbed, downloadDrawio } from "./DrawioEmbed";
import { StageChrome } from "./StageChrome";

type Topology = {
	resources?: Array<{
		id?: string;
		kind?: string;
		name?: string;
		origin?: string;
	}>;
	relationships?: Array<{
		from?: string;
		to?: string;
		kind?: string;
		origin?: string;
	}>;
	findings?: Array<{
		code?: string;
		message?: string;
		resource_key?: string;
		severity?: string;
	}>;
};

type SourceDesignOutput = {
	schema_version?: string;
	platform?: string;
	source_kind?: string;
	topology?: Topology & {
		platform?: string;
		vmware_entities?: VMwareEntity[];
		relationship_validation?: {
			valid?: boolean;
			checked_relationships?: number;
			findings?: Array<{ code?: string; message?: string; severity?: string }>;
		};
	};
	overlay_applied?: Array<{
		resource_key?: string;
		field?: string;
		kind?: string;
		reason?: string;
		action?: string;
		dependency_keys?: string[];
	}>;
	review?: { status?: string };
	diagram_ref?: { artifact_id?: string; sha256?: string; version?: number };
	dependency_keys?: string[];
};

function vmwareDetails(e: VMwareEntity) {
	const parts: string[] = [];
	if (e.cpu) parts.push(`${e.cpu} CPU`);
	if (e.memory_mib) parts.push(`${e.memory_mib} MiB`);
	if (e.guest_os) parts.push(e.guest_os);
	if (e.firmware) parts.push(`firmware ${e.firmware}`);
	if (e.secure_boot_known) parts.push(`secure boot ${e.secure_boot ? "on" : "off"}`);
	if (e.architecture) parts.push(e.architecture);
	if (e.snapshot_count) parts.push(`${e.snapshot_count} snapshot(s)`);
	if (e.passthrough_devices) parts.push(`${e.passthrough_devices} passthrough device(s)`);
	if (e.power_state) parts.push(e.power_state);
	if (e.host) parts.push(`host ${e.host}`);
	if (e.cluster) parts.push(`cluster ${e.cluster}`);
	if (e.capacity_gb) parts.push(`${e.capacity_gb} GB`);
	if (e.datastore) parts.push(`datastore ${e.datastore}`);
	if (e.switch_type) parts.push(e.switch_type);
	if (e.network) parts.push(`network ${e.network}`);
	if (e.vlan_id) parts.push(`VLAN ${e.vlan_id}`);
	if (e.parent_vm) parts.push(`VM ${e.parent_vm}`);
	for (const d of e.disks || []) {
		parts.push(
			`disk ${d.label || d.id} ${d.capacity_gb ?? ""} GB${d.boot ? " (boot)" : ""}${d.datastore ? ` on ${d.datastore}` : ""}`,
		);
	}
	for (const n of e.nics || []) {
		parts.push(
			`NIC ${n.label || n.id} → ${n.network || "unassigned"}${n.vlan_id ? ` VLAN ${n.vlan_id}` : ""}${(n.addresses || []).length ? ` ${n.addresses?.join(", ")}` : ""}`,
		);
	}
	if (e.notes) parts.push(e.notes);
	return parts.join(" · ") || "—";
}

export function SourceDesignPage({ search }: { search: StageSearch }) {
	const c = useConsole();
	const qc = useQueryClient();
	const { projectId, executionId } = resolveStageContext(c.session, search);
	const [execOverride, setExecOverride] = useState(executionId);
	const [overlayJson, setOverlayJson] = useState(
		'{\n  "added_components": [],\n  "corrections": []\n}',
	);
	const [corrections, setCorrections] = useState<OverlayCorrectionInput[]>([
		{ resourceKey: "", field: "name", value: "", reason: "" },
	]);
	const [components, setComponents] = useState<OverlayComponentInput[]>([]);
	const [showJSON, setShowJSON] = useState(false);
	const [msg, setMsg] = useState<string | null>(null);
	const [editMode, setEditMode] = useState(false);
	const [localXml, setLocalXml] = useState<string | null>(null);
	const [exportReq, setExportReq] = useState(0);

	const stageRow = c.stages.find((s) => s.path === "source_design");
	const open = stageResultAvailable(stageRow);

	const stageQuery = useQuery({
		queryKey: ["source-design-stage", c.session.tenantId, projectId],
		enabled: Boolean(projectId && c.session.tenantId && open),
		queryFn: () => getStage(c.session, projectId, "source_design"),
	});

	const eid =
		execOverride ||
		executionId ||
		stageQuery.data?.current_execution_id ||
		stageRow?.current_execution_id ||
		"";

	const resultQuery = useQuery({
		queryKey: ["source-design-result", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && open),
		queryFn: async () =>
			(await getStageResult(
				c.session,
				projectId,
				"source_design",
				eid,
			)) as SourceDesignOutput,
	});

	const diagramQuery = useQuery({
		queryKey: ["source-design-diagram", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && open),
		queryFn: () => getSourceDesignDiagramXml(c.session, projectId, eid),
		retry: false,
	});

	const artifact = resultQuery.data;
	const topology = artifact?.topology;
	const diagramXml = localXml ?? diagramQuery.data ?? "";

	const overlayMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !stageQuery.data) throw new Error("no stage");
			const formOverlay = buildOverlayPayload(corrections, components);
			const overlay = showJSON
				? parseOverlayJSON(overlayJson)
				: (formOverlay as unknown as Record<string, unknown>);
			const arts = await listStageArtifacts(c.session, projectId, "source_design");
			const base =
				arts
					.filter((a) => a.kind.includes("input"))
					.sort((a, b) => b.version - a.version)[0]?.version || 1;
			return editStageInput(c.session, projectId, "source_design", {
				expected_stage_version: stageQuery.data.state_version,
				base_artifact_version: base,
				patch: { overlay },
				reason: "ui overlay edit",
				then_rerun: true,
			});
		},
		onSuccess: async () => {
			setMsg("Overlay saved; stage re-run triggered.");
			await qc.invalidateQueries();
		},
		onError: (err) =>
			setMsg(err instanceof ApiError ? err.message : String(err)),
	});

	const approveMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !eid) throw new Error("no execution");
			const executions = await listExecutions(c.session, projectId, "source_design");
			const exec =
				executions.find((e) => e.execution_id === eid) ??
				executions[executions.length - 1];
			const arts = await listStageArtifacts(c.session, projectId, "source_design");
			const pin =
				arts.find((a) => a.id === exec?.output_artifact_id) ??
				arts
					.filter((a) => a.kind === "source-design-output")
					.sort((a, b) => b.version - a.version)[0];
			if (!pin?.id || !pin.sha256 || !pin.version) {
				throw new Error("no output artifact to approve");
			}
			return approveStage(c.session, projectId, "source_design", {
				artifact_id: pin.id,
				artifact_version: pin.version,
				artifact_sha256: pin.sha256,
			});
		},
		onSuccess: async () => {
			setMsg("Approval submitted.");
			await qc.invalidateQueries();
		},
		onError: (err) =>
			setMsg(err instanceof ApiError ? err.message : String(err)),
	});

	const saveDiagramMutation = useMutation({
		mutationFn: async (xml: string) => {
			if (!projectId) throw new Error("no project");
			if (!xml.includes("mxfile") && !xml.includes("mxGraphModel")) {
				throw new Error("invalid draw.io XML");
			}
			return replaceSourceDesignDiagram(c.session, projectId, xml, "ui");
		},
		onSuccess: async () => {
			setMsg("Diagram saved (visual only).");
			setEditMode(false);
			setLocalXml(null);
			// Output artifact id/sha change — approve pin must refresh.
			await qc.invalidateQueries();
		},
		onError: (err) =>
			setMsg(err instanceof ApiError ? err.message : String(err)),
	});

	const saveDiagram = saveDiagramMutation.mutateAsync;
	const onExport = useCallback(
		(next: string) => {
			if (!next) return;
			void saveDiagram(next);
		},
		[saveDiagram],
	);

	const toolsQuery = useQuery({
		queryKey: ["source-design-tools", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && open),
		queryFn: () => listStageTools(c.session, projectId, "source_design", eid),
		retry: false,
	});

	const revisionsQuery = useQuery({
		queryKey: ["revisions", c.session.tenantId, projectId],
		enabled: Boolean(projectId),
		queryFn: () => listRevisions(c.session, projectId),
		retry: false,
	});

	const review = artifact?.review?.status || "";
	const isVMware =
		artifact?.platform === "vmware" || topology?.platform === "vmware";
	const vmwareEntities = topology?.vmware_entities || [];
	const reapproval = (revisionsQuery.data?.revisions || []).some((r) =>
		(r.approval_impacts || []).some(
			(i) =>
				i.stage === "SOURCE_DESIGN" &&
				(i.status === "REAPPROVAL_REQUIRED" || i.status === "INVALIDATED"),
		),
	);
	const revisionMentionsSource = (revisionsQuery.data?.revisions || []).some(
		(r) =>
			r.changed_stage === "SOURCE_DESIGN" ||
			(r.impacted_stages || []).includes("SOURCE_DESIGN"),
	);
	const stageState = stageRow?.state || "";
	const correctionFields = isVMware
		? [
				"name",
				"notes",
				"cpu",
				"memory_mib",
				"guest_os",
				"firmware",
				"boot_disk_id",
				"disk_capacity",
				"port_group",
				"vlan_id",
			]
		: [
				"os_name",
				"os_version",
				"public_ip",
				"private_ip",
				"disk_capacity",
				"vlan_ids",
				"subnet_ids",
			];

	return (
		<StageChrome
			active="Source Design"
			mark="SD"
			title="Source Design"
			subtitle={
				artifact
					? `review ${review || "—"} · resources ${(topology?.resources || []).length}`
					: "Load a source-design-output.v1 artifact from a live execution"
			}
			actions={
				<>
					<input
						className="field"
						style={{ minWidth: 180 }}
						placeholder="execution id"
						value={execOverride || eid}
						onChange={(e) => setExecOverride(e.target.value)}
						disabled={!open}
					/>
					<button
						className="btn"
						type="button"
						disabled={!open}
						onClick={() => {
							setLocalXml(null);
							setEditMode(false);
							void resultQuery.refetch();
							void diagramQuery.refetch();
							void stageQuery.refetch();
						}}
					>
						Reload
					</button>
					<button
						className="btn"
						type="button"
						disabled={!open || !diagramXml}
						onClick={() => downloadDrawio(diagramXml, "source-design.drawio")}
					>
						Download .drawio
					</button>
					<button
						className="btn primary"
						type="button"
						disabled={!open || !diagramXml || editMode}
						onClick={() => setEditMode(true)}
					>
						{editMode ? "Editing…" : "Edit in draw.io"}
					</button>
					<button
						className="btn primary"
						type="button"
						disabled={!open || approveMutation.isPending || !eid}
						onClick={() => void approveMutation.mutateAsync()}
					>
						Submit for approval
					</button>
				</>
			}
		>
			{!open ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						Source Design has no result yet. Run it from Orchestration after
						Discovery completes.
					</p>
				</div>
			) : null}
			{msg ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<pre className="mono" style={{ margin: 0, whiteSpace: "pre-wrap" }}>
						{msg}
					</pre>
				</div>
			) : null}
			{open ? (
				<>
					<p className="hint">
						{editMode
							? "Edit mode: change shapes/labels in draw.io. Done editing saves XML via PUT …/diagram (visual only)."
							: "Diagram edits are visual only. Missing components / field corrections use Overlay below."}
					</p>
					<div className="canvas-wrap" style={{ margin: "12px 20px" }}>
						<div className={`edit-banner ${editMode ? "on" : ""}`}>
							<span>
								Replace this source design with a draw.io file, or edit shapes
								in the canvas then click <b>Done editing</b>.
							</span>
							<span className="row" style={{ gap: 8 }}>
								<label className="btn" style={{ margin: 0 }}>
									Import and replace diagram
									<input
										type="file"
										accept=".drawio,.xml,application/xml,text/xml"
										hidden
										onChange={(e) => {
											const file = e.target.files?.[0];
											if (!file) return;
											void file.text().then((text) => {
												setLocalXml(text);
												void saveDiagramMutation.mutateAsync(text);
											});
											e.target.value = "";
										}}
									/>
								</label>
								<button
									className="btn primary"
									type="button"
									disabled={saveDiagramMutation.isPending}
									onClick={() => setExportReq((n) => n + 1)}
								>
									Done editing
								</button>
							</span>
						</div>
						{diagramQuery.isLoading && !diagramXml ? (
							<div className="diagram-empty muted">Loading diagram…</div>
						) : (
							<DrawioEmbed
								xml={diagramXml}
								editMode={editMode}
								title="Source Design diagram"
								exportRequestId={exportReq}
								onExport={onExport}
							/>
						)}
					</div>
					<div
						style={{
							display: "grid",
							gridTemplateColumns: "1.1fr .9fr",
							gap: 14,
							margin: "0 20px 28px",
						}}
					>
						<section className="card">
							<div className="kicker">
								{isVMware ? "VMware topology" : "Topology"}
							</div>
							<h2 className="panel-title" style={{ marginTop: 6 }}>
								{isVMware ? "Source inventory design" : "Resources"}
							</h2>
							{isVMware ? (
								<div style={{ maxHeight: 420, overflow: "auto" }}>
									{groupVMwareEntities(vmwareEntities).map((group) => (
										<div key={group.kind} style={{ marginBottom: 12 }}>
											<strong>{group.label}</strong>
											<div className="table-wrap">
												<table className="inv">
													<thead>
														<tr>
															<th>ID</th>
															<th>Name</th>
															<th>Details</th>
															<th>Origin</th>
														</tr>
													</thead>
													<tbody>
														{group.items.map((e) => (
															<tr key={e.id}>
																<td className="mono">{e.id}</td>
																<td className="mono">{e.name || "—"}</td>
																<td className="mono">
																	{vmwareDetails(e)}
																</td>
																<td className="mono">{e.origin || "—"}</td>
															</tr>
														))}
													</tbody>
												</table>
											</div>
										</div>
									))}
								</div>
							) : (
								<div
									className="table-wrap"
									style={{ maxHeight: 280, overflow: "auto" }}
								>
									<table className="inv">
										<thead>
											<tr>
												<th>ID</th>
												<th>Kind</th>
												<th>Name</th>
												<th>Origin</th>
											</tr>
										</thead>
										<tbody>
											{(topology?.resources || []).map((r) => (
												<tr key={r.id}>
													<td className="mono">{r.id}</td>
													<td className="mono">{r.kind}</td>
													<td className="mono">{r.name || "—"}</td>
													<td className="mono">{r.origin || "—"}</td>
												</tr>
											))}
										</tbody>
									</table>
								</div>
							)}
							<h3 style={{ marginTop: 12 }}>Relationships</h3>
							<div className="rels" style={{ marginTop: 10 }}>
								{(topology?.relationships || []).map((rel, i) => (
									<span
										key={i}
										className={rel.origin === "USER" ? "user" : undefined}
									>
										{rel.from} → {rel.to} ({rel.kind})
									</span>
								))}
							</div>
							{(topology?.findings || []).length > 0 ? (
								<>
									<h3 style={{ marginTop: 12 }}>Findings</h3>
									<ul>
										{(topology?.findings || []).map((f, i) => (
											<li key={i}>
												<span className="mono">{f.severity}</span> {f.code}:{" "}
												{f.message}
											</li>
										))}
									</ul>
								</>
							) : null}
							{topology?.relationship_validation ? (
								<>
									<h3 style={{ marginTop: 12 }}>Relationship validation</h3>
									<p>
										{topology.relationship_validation.valid
											? "Valid"
											: "Blocked"}{" "}
										· checked{" "}
										{topology.relationship_validation.checked_relationships ??
											0}
									</p>
									<ul>
										{(topology.relationship_validation.findings || []).map(
											(f, i) => (
												<li key={i}>
													<span className="mono">{f.severity}</span> {f.code}:{" "}
													{f.message}
												</li>
											),
										)}
									</ul>
								</>
							) : null}
						</section>
						<section className="card">
							<div className="kicker">Overlay</div>
							<h2 className="panel-title" style={{ marginTop: 6 }}>
								Fact corrections
							</h2>
							{reapproval ||
							(stageState === "AWAITING_APPROVAL" && revisionMentionsSource) ? (
								<p className="err">
									A revision changed Source Design. Submit the current design for
									approval again.
								</p>
							) : null}
							<p className="muted">
								Correct details or add missing components. Every change needs a
								reason. Discovery artifacts stay unchanged.
							</p>
							{corrections.map((row, i) => (
								<div
									key={`corr-${i}`}
									className="row"
									style={{ gap: 6, marginBottom: 6, flexWrap: "wrap" }}
								>
									<input
										className="field"
										aria-label="Resource ID"
										placeholder="Resource ID"
										value={row.resourceKey}
										list="overlay-resources"
										onChange={(e) =>
											setCorrections((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, resourceKey: e.target.value } : r,
												),
											)
										}
									/>
									<select
										className="field"
										aria-label="Field"
										value={row.field}
										onChange={(e) =>
											setCorrections((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, field: e.target.value } : r,
												),
											)
										}
									>
										{correctionFields.map((f) => (
											<option key={f} value={f}>
												{f}
											</option>
										))}
									</select>
									<input
										className="field"
										aria-label="New value"
										placeholder="New value"
										value={row.value}
										onChange={(e) =>
											setCorrections((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, value: e.target.value } : r,
												),
											)
										}
									/>
									<input
										className="field"
										aria-label="Reason"
										placeholder="Reason"
										value={row.reason}
										onChange={(e) =>
											setCorrections((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, reason: e.target.value } : r,
												),
											)
										}
									/>
									<button
										className="btn"
										type="button"
										onClick={() =>
											setCorrections((rows) => rows.filter((_, j) => j !== i))
										}
									>
										Remove
									</button>
								</div>
							))}
							<datalist id="overlay-resources">
								{isVMware
									? vmwareEntities.map((e) => (
											<option key={e.id} value={e.id}>
												{e.kind}: {e.name}
											</option>
										))
									: (topology?.resources || []).map((r) => (
											<option key={r.id} value={r.id}>
												{r.kind}: {r.name}
											</option>
										))}
							</datalist>
							<button
								className="btn"
								type="button"
								onClick={() =>
									setCorrections((rows) => [
										...rows,
										{ resourceKey: "", field: correctionFields[0], value: "", reason: "" },
									])
								}
							>
								Add correction
							</button>

							<h3 style={{ marginTop: 14 }}>Missing components</h3>
							{components.map((row, i) => (
								<div
									key={`comp-${i}`}
									className="row"
									style={{ gap: 6, marginBottom: 6, flexWrap: "wrap" }}
								>
									<input
										className="field"
										aria-label="Component ID"
										placeholder="ID"
										value={row.id}
										onChange={(e) =>
											setComponents((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, id: e.target.value } : r,
												),
											)
										}
									/>
									<select
										className="field"
										aria-label="Component kind"
										value={row.kind}
										onChange={(e) =>
											setComponents((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, kind: e.target.value } : r,
												),
											)
										}
									>
										{(isVMware
											? ["switch", "port_group", "datastore"]
											: [
													"server",
													"vlan",
													"subnet",
													"security_group",
													"gateway",
													"load_balancer",
												]
										).map((k) => (
											<option key={k} value={k}>
												{k}
											</option>
										))}
									</select>
									<input
										className="field"
										aria-label="Component name"
										placeholder="Name"
										value={row.name}
										onChange={(e) =>
											setComponents((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, name: e.target.value } : r,
												),
											)
										}
									/>
									<input
										className="field"
										aria-label="Related entity"
										placeholder="Related entity ID"
										value={row.relationTarget || ""}
										onChange={(e) =>
											setComponents((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, relationTarget: e.target.value } : r,
												),
											)
										}
									/>
									<input
										className="field"
										aria-label="VLAN"
										placeholder="VLAN"
										value={row.vlanId || ""}
										onChange={(e) =>
											setComponents((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, vlanId: e.target.value } : r,
												),
											)
										}
									/>
									<input
										className="field"
										aria-label="Component reason"
										placeholder="Reason"
										value={row.reason}
										onChange={(e) =>
											setComponents((rows) =>
												rows.map((r, j) =>
													j === i ? { ...r, reason: e.target.value } : r,
												),
											)
										}
									/>
									<button
										className="btn"
										type="button"
										onClick={() =>
											setComponents((rows) => rows.filter((_, j) => j !== i))
										}
									>
										Remove
									</button>
								</div>
							))}
							<button
								className="btn"
								type="button"
								onClick={() =>
									setComponents((rows) => [
										...rows,
										{
											id: "",
											kind: isVMware ? "switch" : "server",
											name: "",
											reason: "",
										},
									])
								}
							>
								Add missing component
							</button>

							<label className="row" style={{ gap: 6, marginTop: 10 }}>
								<input
									type="checkbox"
									checked={showJSON}
									onChange={(e) => setShowJSON(e.target.checked)}
								/>
								Advanced JSON overlay
							</label>
							{showJSON ? (
								<textarea
									className="field"
									style={{
										minHeight: 160,
										width: "100%",
										fontFamily: "var(--mono)",
										fontSize: 12,
									}}
									value={overlayJson}
									onChange={(e) => setOverlayJson(e.target.value)}
								/>
							) : null}
							<button
								className="btn primary"
								type="button"
								style={{ marginTop: 8 }}
								disabled={overlayMutation.isPending || !projectId}
								onClick={() => void overlayMutation.mutateAsync()}
							>
								Save overlay + regenerate
							</button>

							{(artifact?.overlay_applied || []).length > 0 ? (
								<>
									<h3 style={{ marginTop: 14 }}>Applied overlay changes</h3>
									<ul>
										{(artifact?.overlay_applied || []).map((a, i) => (
											<li key={i}>
												<span className="mono">
													{a.kind} {a.resource_key} {a.field}
												</span>
												{a.reason ? ` — ${a.reason}` : ""}
												{(a.dependency_keys || []).length
													? ` (${(a.dependency_keys || []).join(", ")})`
													: ""}
											</li>
										))}
									</ul>
								</>
							) : null}

							<h3 style={{ marginTop: 14 }}>Invoked tools</h3>
							<ul>
								{(toolsQuery.data || []).map((t, i) => (
									<li key={t.ID || i} className="mono">
										{t.ToolName} · {t.Status}
										{t.Profile ? ` · ${t.Profile}` : ""}
										{t.ErrorCode ? ` · ${t.ErrorCode}` : ""}
									</li>
								))}
								{toolsQuery.data && toolsQuery.data.length === 0 ? (
									<li className="muted">No tool invocations recorded.</li>
								) : null}
							</ul>
						</section>
					</div>
				</>
			) : null}
		</StageChrome>
	);
}
