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
	listStageArtifacts,
	replaceSourceDesignDiagram,
} from "../../lib/api";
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
	findings?: Array<{ code?: string; message?: string; resource_key?: string }>;
};

type SourceDesignOutput = {
	schema_version?: string;
	topology?: Topology;
	overlay_applied?: unknown[];
	review?: { status?: string };
	diagram_ref?: { artifact_id?: string; sha256?: string; version?: number };
};

export function SourceDesignPage({ search }: { search: StageSearch }) {
	const c = useConsole();
	const qc = useQueryClient();
	const { projectId, executionId } = resolveStageContext(c.session, search);
	const [execOverride, setExecOverride] = useState(executionId);
	const [overlayJson, setOverlayJson] = useState(
		'{\n  "additions": [],\n  "corrections": []\n}',
	);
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
			const overlay = JSON.parse(overlayJson) as Record<string, unknown>;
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

	const review = artifact?.review?.status || "";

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
							<div className="kicker">Topology</div>
							<h2 className="panel-title" style={{ marginTop: 6 }}>
								Resources
							</h2>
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
						</section>
						<section className="card">
							<div className="kicker">Overlay</div>
							<h2 className="panel-title" style={{ marginTop: 6 }}>
								Fact corrections
							</h2>
							<p className="muted">
								PUT …/source_design/input with patch.overlay + then_rerun.
							</p>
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
							<button
								className="btn primary"
								type="button"
								style={{ marginTop: 8 }}
								disabled={overlayMutation.isPending || !projectId}
								onClick={() => void overlayMutation.mutateAsync()}
							>
								Save overlay + regenerate
							</button>
						</section>
					</div>
				</>
			) : null}
		</StageChrome>
	);
}
