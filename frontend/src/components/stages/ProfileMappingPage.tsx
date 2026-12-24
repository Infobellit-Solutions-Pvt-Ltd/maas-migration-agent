import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import {
	ApiError,
	answerDecision,
	approveStage,
	editStageInput,
	getStage,
	getStageResult,
	getStageView,
	listExecutions,
	listStageArtifacts,
} from "../../lib/api";
import {
	type HyperVView,
	isHyperVView,
	unacknowledgedBlockers,
} from "../../lib/hyperv";
import { resolveStageContext, type StageSearch } from "../../lib/stageNav";
import { stageResultAvailable } from "../../lib/stages";
import { useConsole } from "../../lib/useConsole";
import { HyperVProfileMapping } from "./HyperVProfileMapping";
import { StageChrome } from "./StageChrome";

type DiskOpt = { id: string; capacity_gb?: number; type?: string };

type PmResult = {
	mappings?: Array<{
		resource?: {
			id?: string;
			kind?: string;
			name?: string;
			source?: {
				disks?: Array<{ id?: string; capacity_gb?: number; type?: string }>;
			};
		};
	}>;
};

type ProfileView = {
	schema_version?: string;
	summary?: {
		total_servers?: number;
		ready?: number;
		needs_attention?: number;
		blocked?: number;
		avg_mri_score?: number;
	};
	servers?: Array<{
		server_name?: string;
		resource_id?: string;
		resource_kind?: string;
		os?: string;
		compute?: {
			source_label?: string;
			source_vcpus?: number;
			source_ram_gb?: number;
			source_boot_gb?: number;
			target_boot?: string;
			target_data?: string;
			mapping_guidance?: string;
		};
		mapping?: {
			recommendation?: {
				profile?: string;
				vcpus?: number;
				ram_gb?: number;
			};
			mapping?: { mapping_status?: string };
		};
		readiness?: {
			resource_id?: string;
			status?: string;
			score?: number;
			checks?: Array<{ category?: string; status?: string; code?: string }>;
		};
		issues?: string[];
	}>;
};

type VmFactRow = {
	resource_id: string;
	label: string;
	disks: DiskOpt[];
	boot_disk_id: string;
	boot_mode: string;
	intent: string;
	needs_boot: boolean;
};

export function buildProfileMappingFactsPayload(rows: VmFactRow[]) {
	const needing = rows.filter((r) => r.needs_boot);
	for (const r of needing) {
		if (!r.boot_disk_id.trim()) {
			throw new Error(`boot_disk_id required for VM ${r.resource_id}`);
		}
	}
	const targets = needing.length
		? needing
		: rows.filter((r) => r.boot_disk_id.trim());
	if (!targets.length)
		throw new Error("select a boot disk for each blocked VM");
	return {
		facts: targets.map((r) => ({
			resource_kind: "vm",
			resource_id: r.resource_id,
			boot_disk_id: r.boot_disk_id.trim(),
			...(r.boot_mode.trim() ? { boot_mode: r.boot_mode.trim() } : {}),
		})),
		choices: targets.map((r) => ({
			resource_id: r.resource_id,
			intent: r.intent || "balanced",
		})),
	};
}

export function ProfileMappingPage({ search }: { search: StageSearch }) {
	const c = useConsole();
	const qc = useQueryClient();
	const { projectId, executionId } = resolveStageContext(c.session, search);
	const [execOverride, setExecOverride] = useState(executionId);
	const [tab, setTab] = useState<"compute" | "readiness">("compute");
	const [rows, setRows] = useState<VmFactRow[]>([]);
	const [msg, setMsg] = useState<string | null>(null);
	const [acknowledgedGaps, setAcknowledgedGaps] = useState<string[]>([]);

	const stageRow = c.stages.find((s) => s.path === "profile_mapping");
	const open = stageResultAvailable(stageRow);
	const awaitingApproval = stageRow?.state === "AWAITING_APPROVAL";
	const awaitingInput =
		stageRow?.state === "AWAITING_INPUT" ||
		c.decisions.some(
			(d) =>
				d.kind === "MISSING_INFO" ||
				d.code === "boot_disk_unknown" ||
				d.kind === "missing_info",
		);

	const stageQuery = useQuery({
		queryKey: ["pm-stage", c.session.tenantId, projectId],
		enabled: Boolean(projectId && c.session.tenantId && open),
		queryFn: () => getStage(c.session, projectId, "profile_mapping"),
	});

	const eid =
		execOverride ||
		executionId ||
		stageQuery.data?.current_execution_id ||
		stageRow?.current_execution_id ||
		"";

	const viewQuery = useQuery({
		queryKey: ["pm-view", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && open),
		queryFn: async () =>
			(await getStageView(
				c.session,
				projectId,
				"profile_mapping",
				eid,
			)) as ProfileView,
		retry: false,
	});

	const resultQuery = useQuery({
		queryKey: ["pm-result", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && open),
		queryFn: () =>
			getStageResult(
				c.session,
				projectId,
				"profile_mapping",
				eid,
			) as Promise<PmResult>,
		retry: false,
	});

	const view = viewQuery.data;
	const servers = view?.servers || [];
	const summary = view?.summary;
	const hypervView = view as HyperVView | undefined;
	const hyperv = isHyperVView(hypervView);
	const unackedGaps = hyperv
		? unacknowledgedBlockers(hypervView, acknowledgedGaps)
		: [];

	const derivedRows = useMemo(() => {
		const mappings = resultQuery.data?.mappings || [];
		const fromMappings = mappings
			.filter((m) => m.resource?.kind === "vm" && m.resource.id)
			.map((m) => {
				const id = m.resource!.id!;
				const server = servers.find((s) => s.resource_id === id);
				const needs_boot =
					(server?.readiness?.checks || []).some(
						(ch) => ch.code === "boot_disk_unknown" && ch.status === "FAIL",
					) ||
					(server?.issues || []).includes("boot_disk_unknown") ||
					c.decisions.some((d) => d.code === "boot_disk_unknown");
				const disks: DiskOpt[] = (m.resource?.source?.disks || [])
					.filter((d) => d.id)
					.map((d) => ({
						id: d.id!,
						capacity_gb: d.capacity_gb,
						type: d.type,
					}));
				return {
					resource_id: id,
					label: m.resource?.name || server?.server_name || id,
					disks,
					boot_disk_id: "",
					boot_mode: "",
					intent: "balanced",
					needs_boot: Boolean(needs_boot) || awaitingInput,
				} satisfies VmFactRow;
			});
		if (fromMappings.length) return fromMappings;
		return servers
			.filter((s) => (s.resource_kind || "vm") === "vm" && s.resource_id)
			.map((s) => ({
				resource_id: s.resource_id!,
				label: s.server_name || s.resource_id!,
				disks: [] as DiskOpt[],
				boot_disk_id: "",
				boot_mode: "",
				intent: "balanced",
				needs_boot: true,
			}));
	}, [resultQuery.data, servers, c.decisions, awaitingInput]);

	useEffect(() => {
		setRows((prev) => {
			if (!derivedRows.length) return prev;
			const byId = new Map(prev.map((r) => [r.resource_id, r]));
			return derivedRows.map((r) => {
				const old = byId.get(r.resource_id);
				return old
					? {
							...r,
							boot_disk_id: old.boot_disk_id,
							boot_mode: old.boot_mode,
							intent: old.intent,
						}
					: r;
			});
		});
	}, [derivedRows]);

	const submitMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !stageQuery.data) throw new Error("no stage");
			const patch = buildProfileMappingFactsPayload(rows);
			const missingInfo = c.decisions.find(
				(d) =>
					d.kind === "MISSING_INFO" ||
					d.kind === "missing_info" ||
					d.code === "boot_disk_unknown",
			);
			if (missingInfo) {
				return answerDecision(c.session, projectId, missingInfo.id, {
					expected_stage_version: stageQuery.data.state_version,
					answer: patch,
					comment: "operator boot disk facts",
				});
			}
			const arts = await listStageArtifacts(
				c.session,
				projectId,
				"profile_mapping",
			);
			const base =
				arts
					.filter((a) => a.kind.includes("input"))
					.sort((a, b) => b.version - a.version)[0]?.version || 1;
			return editStageInput(c.session, projectId, "profile_mapping", {
				expected_stage_version: stageQuery.data.state_version,
				base_artifact_version: base,
				patch,
				reason: "operator_correction",
				then_rerun: true,
			});
		},
		onSuccess: async () => {
			setMsg("Missing-input facts submitted; stage will re-run.");
			await qc.invalidateQueries();
			await c.refresh();
		},
		onError: (err) =>
			setMsg(err instanceof ApiError ? err.message : String(err)),
	});

	const approveMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !eid) throw new Error("no execution");
			const executions = await listExecutions(
				c.session,
				projectId,
				"profile_mapping",
			);
			const exec =
				executions.find((e) => e.execution_id === eid) ??
				executions[executions.length - 1];
			const arts = await listStageArtifacts(
				c.session,
				projectId,
				"profile_mapping",
			);
			const pin =
				arts.find((a) => a.id === exec?.output_artifact_id) ??
				arts
					.filter((a) => a.kind === "profile-mapping-output")
					.sort((a, b) => b.version - a.version)[0];
			if (!pin?.id || !pin.sha256 || !pin.version) {
				throw new Error("no output artifact to approve");
			}
			return approveStage(c.session, projectId, "profile_mapping", {
				artifact_id: pin.id,
				artifact_version: pin.version,
				artifact_sha256: pin.sha256,
				...(hyperv
					? { selections: { acknowledged_gaps: acknowledgedGaps } }
					: {}),
			});
		},
		onSuccess: async () => {
			setMsg("Approval submitted.");
			await qc.invalidateQueries();
			await c.refresh();
		},
		onError: (err) =>
			setMsg(err instanceof ApiError ? err.message : String(err)),
	});

	const hypervFactsMutation = useMutation({
		mutationFn: async (patch: {
			facts: Array<Record<string, unknown>>;
			choices: Array<{ resource_id: string; intent: string }>;
		}) => {
			if (!projectId || !stageQuery.data) throw new Error("no stage");
			const missingInfo = c.decisions.find(
				(d) => d.kind === "MISSING_INFO" || d.kind === "missing_info",
			);
			if (missingInfo) {
				return answerDecision(c.session, projectId, missingInfo.id, {
					expected_stage_version: stageQuery.data.state_version,
					answer: patch,
					comment: "operator Hyper-V facts",
				});
			}
			const arts = await listStageArtifacts(
				c.session,
				projectId,
				"profile_mapping",
			);
			const base =
				arts
					.filter((a) => a.kind.includes("input"))
					.sort((a, b) => b.version - a.version)[0]?.version || 1;
			return editStageInput(c.session, projectId, "profile_mapping", {
				expected_stage_version: stageQuery.data.state_version,
				base_artifact_version: base,
				patch,
				reason: "operator_correction",
				then_rerun: true,
			});
		},
		onSuccess: async () => {
			setMsg("Hyper-V facts submitted; stage will re-run.");
			await qc.invalidateQueries();
			await c.refresh();
		},
		onError: (err) =>
			setMsg(err instanceof ApiError ? err.message : String(err)),
	});

	const updateRow = (id: string, patch: Partial<VmFactRow>) => {
		setRows((prev) =>
			prev.map((r) => (r.resource_id === id ? { ...r, ...patch } : r)),
		);
	};

	return (
		<StageChrome
			active="Profile Mapping"
			mark="PM"
			title="Profile Mapping"
			subtitle={
				summary
					? `${summary.total_servers ?? 0} servers · ready ${summary.ready ?? 0} · avg MRI ${summary.avg_mri_score?.toFixed?.(1) ?? summary.avg_mri_score ?? "—"}`
					: "Live profile-mapping view from agents API"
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
							void viewQuery.refetch();
							void resultQuery.refetch();
						}}
					>
						Reload
					</button>
					<button
						className="btn primary"
						type="button"
						disabled={
							!open ||
							!awaitingApproval ||
							approveMutation.isPending ||
							!eid ||
							unackedGaps.length > 0
						}
						onClick={() => void approveMutation.mutateAsync()}
					>
						Approve
					</button>
				</>
			}
		>
			{!open ? (
				<div className="card" style={{ margin: "14px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						Profile Mapping has no result yet. Run it from Orchestration after
						Source Design completes.
					</p>
				</div>
			) : hyperv && hypervView ? (
				<HyperVProfileMapping
					view={hypervView}
					awaitingInput={awaitingInput}
					awaitingApproval={awaitingApproval}
					busy={hypervFactsMutation.isPending || approveMutation.isPending}
					message={msg}
					acknowledged={acknowledgedGaps}
					onAcknowledged={setAcknowledgedGaps}
					onSubmitFacts={(patch) => void hypervFactsMutation.mutateAsync(patch)}
					onApprove={() => void approveMutation.mutateAsync()}
				/>
			) : (
				<>
					{(awaitingInput || rows.some((r) => r.needs_boot)) && (
						<div className="op-panel card" style={{ margin: "14px 20px" }}>
							<h2 className="panel-title">Missing input — boot disks</h2>
							<p className="muted">
								Pick a boot disk for each VM (required). Disks come from the
								current mapping result; nothing is auto-selected.
							</p>
							{rows.map((r) => (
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
									<span className="mono" style={{ minWidth: 120 }}>
										{r.label} ({r.resource_id})
										{r.needs_boot ? " · boot_disk_unknown" : ""}
									</span>
									<select
										className="field"
										value={r.boot_disk_id}
										onChange={(e) =>
											updateRow(r.resource_id, {
												boot_disk_id: e.target.value,
											})
										}
									>
										<option value="">Select boot disk…</option>
										{r.disks.map((d) => (
											<option key={d.id} value={d.id}>
												{d.id}
												{d.capacity_gb != null ? ` (${d.capacity_gb} GB)` : ""}
												{d.type ? ` · ${d.type}` : ""}
											</option>
										))}
									</select>
									{!r.disks.length ? (
										<input
											className="field"
											placeholder="boot_disk_id"
											value={r.boot_disk_id}
											onChange={(e) =>
												updateRow(r.resource_id, {
													boot_disk_id: e.target.value,
												})
											}
										/>
									) : null}
									<input
										className="field"
										placeholder="boot_mode (optional)"
										value={r.boot_mode}
										onChange={(e) =>
											updateRow(r.resource_id, { boot_mode: e.target.value })
										}
									/>
									<select
										className="field"
										value={r.intent}
										onChange={(e) =>
											updateRow(r.resource_id, { intent: e.target.value })
										}
									>
										<option value="balanced">intent: balanced</option>
										<option value="compute">intent: compute</option>
									</select>
								</div>
							))}
							<button
								className="btn primary"
								type="button"
								disabled={submitMutation.isPending || !rows.length}
								onClick={() => void submitMutation.mutateAsync()}
							>
								Submit facts + choices
							</button>
							{msg ? (
								<pre
									className="mono"
									style={{ marginTop: 8, whiteSpace: "pre-wrap" }}
								>
									{msg}
								</pre>
							) : null}
						</div>
					)}
					{!awaitingInput && msg ? (
						<pre
							className="mono"
							style={{ margin: "8px 20px", whiteSpace: "pre-wrap" }}
						>
							{msg}
						</pre>
					) : null}
					<div className="toolbar" style={{ padding: "0 20px" }}>
						<div className="tabs">
							<button
								type="button"
								className={`tab ${tab === "compute" ? "on" : ""}`}
								onClick={() => setTab("compute")}
							>
								Compute mapping
							</button>
							<button
								type="button"
								className={`tab ${tab === "readiness" ? "on" : ""}`}
								onClick={() => setTab("readiness")}
							>
								Migration readiness
							</button>
						</div>
					</div>
					{tab === "compute" ? (
						<div className="cards" style={{ margin: "14px 20px 28px" }}>
							{servers.length === 0 ? (
								<div className="muted">
									{viewQuery.isLoading
										? "Loading view…"
										: viewQuery.error?.message ||
											"No servers in profile-mapping view."}
								</div>
							) : (
								servers.map((s) => {
									const profile = s.mapping?.recommendation?.profile || "—";
									const status =
										s.readiness?.status ||
										s.mapping?.mapping?.mapping_status ||
										"—";
									return (
										<div key={s.resource_id} className="card">
											<h3 style={{ margin: "0 0 4px", fontSize: 16 }}>
												{s.compute?.source_label ||
													s.server_name ||
													s.resource_id}
											</h3>
											<div className="muted" style={{ marginBottom: 12 }}>
												→ {profile}
												{s.mapping?.recommendation
													? ` (${s.mapping.recommendation.vcpus ?? "?"} vCPU / ${s.mapping.recommendation.ram_gb ?? "?"} GB)`
													: ""}{" "}
												· score {s.readiness?.score ?? "—"} · {status}
											</div>
											<div className="mono">
												boot {s.compute?.source_boot_gb ?? "?"} GB →{" "}
												{s.compute?.target_boot || "—"}
												{s.compute?.target_data
													? ` · data ${s.compute.target_data}`
													: ""}
											</div>
											{(s.issues || []).length ? (
												<div className="mono" style={{ marginTop: 8 }}>
													issues: {(s.issues || []).join("; ")}
												</div>
											) : null}
										</div>
									);
								})
							)}
						</div>
					) : (
						<div className="table-wrap" style={{ margin: "14px 20px 28px" }}>
							<table className="inv">
								<thead>
									<tr>
										<th>Server</th>
										<th>OS</th>
										<th>Recommended VPC</th>
										<th>Score</th>
										<th>Status</th>
										<th>Issues</th>
									</tr>
								</thead>
								<tbody>
									{servers.map((s) => (
										<tr key={s.resource_id}>
											<td className="mono">{s.server_name || s.resource_id}</td>
											<td className="mono">{s.os || "—"}</td>
											<td className="mono">
												{s.mapping?.recommendation?.profile || "—"}
											</td>
											<td className="mono">{s.readiness?.score ?? "—"}</td>
											<td className="mono">{s.readiness?.status || "—"}</td>
											<td className="mono">
												{(s.issues || []).join("; ") || "—"}
											</td>
										</tr>
									))}
								</tbody>
							</table>
						</div>
					)}
				</>
			)}
		</StageChrome>
	);
}
