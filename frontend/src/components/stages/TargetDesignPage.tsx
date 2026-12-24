import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
	ApiError,
	answerDecision,
	approveStage,
	editStageInput,
	getStage,
	getStageResult,
	getStageView,
	getTargetDesignDiagramSvg,
	getTargetDesignDrawioXml,
	listExecutions,
	listRevisions,
	listStageArtifacts,
	replaceTargetDesignDiagram,
} from "../../lib/api";
import { type HyperVView, isHyperVView } from "../../lib/hyperv";
import { isHyperVTargetView, type HyperVTargetView } from "../../lib/hypervTarget";
import { buildSubnetRequirements, type SubnetInput } from "../../lib/overlay";
import { HyperVTargetDesign } from "./HyperVTargetDesign";
import { resolveStageContext, type StageSearch } from "../../lib/stageNav";
import {
	profileMappingHandoffReady,
	stageHasProducedOutput,
	stageResultAvailable,
} from "../../lib/stages";
import { useConsole } from "../../lib/useConsole";
import { DrawioEmbed, downloadDrawio } from "./DrawioEmbed";
import { StageChrome } from "./StageChrome";

type TargetView = {
	schema_version?: string;
	summary?: {
		option_count?: number;
		recommended_option?: string;
		vsi_count?: number;
		sg_rule_count?: number;
		untranslated_count?: number;
		status?: string;
	};
	placement?: {
		classic_datacenter?: string;
		region?: string;
		zone?: string;
	};
	vpc?: {
		name?: string;
		address_prefix?: string;
		subnet_cidr?: string;
		access?: string;
		controls?: string;
		region?: string;
		zone?: string;
	};
	ip_mappings?: Array<{
		source_resource_id?: string;
		source_ip?: string;
		target_workload_id?: string;
		target_ip?: string;
		method?: string;
		subnet_id?: string;
	}>;
	workloads?: Array<{
		source_key?: string;
		id?: string;
		profile?: string;
		vcpus?: number;
		ram_gb?: number;
		target_ip?: string;
		subnet_id?: string;
		security_group?: string;
	}>;
	options?: Array<{
		id?: string;
		name?: string;
		access?: string;
		controls?: string;
		address_prefix?: string;
		subnet_cidr?: string;
		network_acl?: string;
		workloads?: TargetView["workloads"];
		subnets?: Array<{
			id?: string;
			name?: string;
			cidr?: string;
			zone?: string;
			network_acl?: string;
			default_acl_action?: string;
			acl_rule_count?: number;
			workloads?: string[];
			source_vlan_ids?: string[];
			acl_rules?: Array<{
				id?: string;
				action?: string;
				direction?: string;
				protocol?: string;
				source?: string;
				destination?: string;
				origin?: string;
				destination_ports?: { from?: number; to?: number };
			}>;
		}>;
		security_groups?: Array<{
			id?: string;
			name?: string;
			workloads?: string[];
		}>;
	}>;
	option_comparison?: Array<{
		option_id?: string;
		access?: string;
		controls?: string;
		recommended?: boolean;
		sg_rule_count?: number;
		warnings?: string[];
	}>;
	security_group_policy?: {
		default_action?: string;
		rules?: Array<{
			direction?: string;
			protocol?: string;
			port_min?: number;
			port_max?: number;
			source?: string;
			destination?: string;
			origin?: string;
		}>;
	};
	warnings?: string[];
};

function portsLabel(min?: number, max?: number) {
	if (min == null && max == null) return "—";
	if (min != null && max != null && min !== max) return `${min}-${max}`;
	return String(min ?? max);
}

export function TargetDesignPage({ search }: { search: StageSearch }) {
	const c = useConsole();
	const qc = useQueryClient();
	const { projectId, executionId } = resolveStageContext(c.session, search);
	// Manual override only — do not seed from ?execution= (Answer link pins the pre-output run).
	const [execOverride, setExecOverride] = useState("");
	const [selected, setSelected] = useState<string>("");
	const [msg, setMsg] = useState<string | null>(null);
	const [editMode, setEditMode] = useState(false);
	const [localXml, setLocalXml] = useState<string | null>(null);
	const [exportReq, setExportReq] = useState(0);
	const [reqName, setReqName] = useState("migration-vpc");
	const [reqAccess, setReqAccess] = useState("outbound_only");
	const [reqDc, setReqDc] = useState("dal13");
	const [reqRegion, setReqRegion] = useState("us-south");
	const [reqZone, setReqZone] = useState("us-south-1");
	const [reqPrefix, setReqPrefix] = useState("10.240.0.0/16");
	const [reqSubnet, setReqSubnet] = useState("10.240.0.0/24");
	const [reqClassic, setReqClassic] = useState("");
	const [reqOnPrem, setReqOnPrem] = useState("");
	const [rangesReviewed, setRangesReviewed] = useState(false);
	const [subnetRows, setSubnetRows] = useState<SubnetInput[]>([]);
	const [sgRows, setSgRows] = useState<Array<{ name: string; workloads: string }>>(
		[],
	);
	const [editRequirements, setEditRequirements] = useState(false);

	const stageRow = c.stages.find((s) => s.path === "target_design");
	const pmReady = profileMappingHandoffReady(c.stages, c.handoffs);
	const pinnedOption = (() => {
		const handoff = c.handoffs.find(
			(h) =>
				h.from_stage === "TARGET_DESIGN" &&
				(h.status === "ACTIVE" || h.status === "active"),
		);
		const value = handoff?.selections?.selected_option;
		return typeof value === "string" ? value : "";
	})();
	// Page content when navigated here, including AWAITING_INPUT requirements.
	const live = stageResultAvailable(stageRow);
	const produced = stageHasProducedOutput(stageRow);
	const awaitingApproval = stageRow?.state === "AWAITING_APPROVAL";
	const awaitingInput =
		stageRow?.state === "AWAITING_INPUT" ||
		c.decisions.some(
			(d) =>
				(d.kind === "MISSING_INFO" || d.kind === "missing_info") &&
				(d.code.includes("range") ||
					d.code.includes("requirement") ||
					d.code.includes("missing_requirements") ||
					d.prompt.toLowerCase().includes("requirement")),
		);

	const stageQuery = useQuery({
		queryKey: ["td-stage", c.session.tenantId, projectId],
		enabled: Boolean(projectId && c.session.tenantId && (live || awaitingInput)),
		queryFn: () => getStage(c.session, projectId, "target_design"),
	});

	const stageEid =
		stageQuery.data?.current_execution_id ||
		stageRow?.current_execution_id ||
		"";
	// Prefer the stage's current execution over a stale ?execution= from Answer/missing-input.
	const eid = execOverride || stageEid || executionId || "";

	const viewQuery = useQuery({
		queryKey: ["td-view", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && produced),
		queryFn: async () =>
			(await getStageView(
				c.session,
				projectId,
				"target_design",
				eid,
			)) as TargetView,
		retry: false,
	});

	const resultQuery = useQuery({
		queryKey: ["td-result", c.session.tenantId, projectId, eid],
		enabled: Boolean(projectId && eid && produced),
		queryFn: () => getStageResult(c.session, projectId, "target_design", eid),
	});

	const view = viewQuery.data;
	const active =
		selected ||
		pinnedOption ||
		view?.summary?.recommended_option ||
		view?.options?.[0]?.id ||
		"";

	const diagramQuery = useQuery({
		queryKey: ["td-diagram", c.session.tenantId, projectId, eid, active],
		enabled: Boolean(projectId && eid && active && produced),
		queryFn: () => getTargetDesignDiagramSvg(c.session, projectId, eid, active),
		retry: false,
	});

	const drawioQuery = useQuery({
		queryKey: ["td-drawio", c.session.tenantId, projectId, eid, active],
		enabled: Boolean(projectId && eid && active && produced),
		queryFn: () => getTargetDesignDrawioXml(c.session, projectId, eid, active),
		retry: false,
	});

	const diagramSrc = useMemo(() => {
		const svg = diagramQuery.data;
		if (!svg) return "";
		return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
	}, [diagramQuery.data]);

	const drawioXml = localXml ?? drawioQuery.data ?? "";
	const activeOption = view?.options?.find((o) => o.id === active);
	const workloads = activeOption?.workloads || view?.workloads || [];
	const failedNoOutput =
		stageRow?.state === "FAILED" || stageRow?.state === "BLOCKED_ESCALATION";
	const hasOutput =
		Boolean(view?.options?.length) ||
		Boolean(drawioQuery.data) ||
		Boolean(diagramQuery.data);

	useEffect(() => {
		setMsg(null);
	}, [stageRow?.state, eid]);

	const saveDiagramMutation = useMutation({
		mutationFn: async (xml: string) => {
			if (!projectId) throw new Error("no project");
			if (!active) throw new Error("no option selected");
			if (!xml.includes("mxfile") && !xml.includes("mxGraphModel")) {
				throw new Error("invalid draw.io XML");
			}
			return replaceTargetDesignDiagram(
				c.session,
				projectId,
				xml,
				active,
				"ui",
			);
		},
		onSuccess: async () => {
			setMsg("Diagram saved (visual only).");
			setEditMode(false);
			setLocalXml(null);
			await qc.invalidateQueries();
			await c.refresh();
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

	const approveMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !eid) throw new Error("no execution");
			const executions = await listExecutions(
				c.session,
				projectId,
				"target_design",
			);
			const exec =
				executions.find((e) => e.execution_id === eid) ??
				executions[executions.length - 1];
			if (!exec?.output_artifact_id || !exec.output_sha256) {
				throw new Error("no output artifact pin");
			}
			const arts = await listStageArtifacts(
				c.session,
				projectId,
				"target_design",
			);
			const pin = arts.find((a) => a.id === exec.output_artifact_id);
			if (!pin?.id || !pin.sha256 || !pin.version) {
				throw new Error("no output artifact");
			}
			return approveStage(c.session, projectId, "target_design", {
				artifact_id: pin.id,
				artifact_version: pin.version,
				artifact_sha256: pin.sha256,
				selections: selected ? { selected_option: selected } : undefined,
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

	const requirementsMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !stageQuery.data) throw new Error("no stage");
			if (!rangesReviewed) {
				throw new Error("ranges_reviewed must be checked");
			}
			const split = (s: string) =>
				s
					.split(/[\s,]+/)
					.map((x) => x.trim())
					.filter(Boolean);
			const subnets = buildSubnetRequirements(subnetRows);
			const requirements = {
				name: reqName.trim(),
				access: reqAccess.trim(),
				placement: {
					classic_datacenter: reqDc.trim(),
					region: reqRegion.trim(),
					zone: reqZone.trim(),
				},
				address_prefix: reqPrefix.trim(),
				subnet_cidr: reqSubnet.trim() || subnets[0]?.cidr || "",
				...(subnets.length ? { subnets } : {}),
				...(sgRows.some((r) => r.name.trim())
					? {
							security_groups: sgRows
								.filter((r) => r.name.trim())
								.map((r) => ({
									name: r.name.trim(),
									workloads: r.workloads
										.split(/[\s,]+/)
										.map((x) => x.trim())
										.filter(Boolean),
								})),
						}
					: {}),
				ranges_reviewed: true,
				classic_cidrs: split(reqClassic),
				on_prem_cidrs: split(reqOnPrem),
				public_workloads: [] as string[],
			};
			if (
				!requirements.name ||
				!requirements.access ||
				!requirements.address_prefix ||
				!requirements.subnet_cidr ||
				!requirements.placement.classic_datacenter ||
				!requirements.placement.region ||
				!requirements.placement.zone
			) {
				throw new Error("fill all required requirements fields");
			}
			const answer = { requirements };
			const missing = c.decisions.find(
				(d) => d.kind === "MISSING_INFO" || d.kind === "missing_info",
			);
			if (missing) {
				return answerDecision(c.session, projectId, missing.id, {
					expected_stage_version: stageQuery.data.state_version,
					answer,
					comment: "operator requirements",
				});
			}
			const arts = await listStageArtifacts(
				c.session,
				projectId,
				"target_design",
			);
			const base =
				arts
					.filter((a) => a.kind.includes("input"))
					.sort((a, b) => b.version - a.version)[0]?.version || 1;
			return editStageInput(c.session, projectId, "target_design", {
				expected_stage_version: stageQuery.data.state_version,
				base_artifact_version: base,
				patch: answer,
				reason: "operator requirements",
				then_rerun: true,
			});
		},
		onSuccess: async () => {
			setMsg("Requirements submitted; stage will re-run.");
			setExecOverride("");
			setLocalXml(null);
			setEditMode(false);
			await qc.invalidateQueries();
			await c.refresh();
		},
		onError: (err) =>
			setMsg(err instanceof ApiError ? err.message : String(err)),
	});

	const revisionsQuery = useQuery({
		queryKey: ["revisions", c.session.tenantId, projectId],
		enabled: Boolean(projectId),
		queryFn: () => listRevisions(c.session, projectId),
		retry: false,
	});
	const targetRevisions = (revisionsQuery.data?.revisions || []).filter(
		(r) =>
			r.changed_stage === "TARGET_DESIGN" ||
			(r.impacted_stages || []).includes("TARGET_DESIGN"),
	);
	const targetReapproval =
		stageRow?.state !== "COMPLETED" &&
		(stageRow?.pause_reason === "REAPPROVAL_REQUIRED" ||
			targetRevisions.some((r) =>
				(r.approval_impacts || []).some(
					(i) =>
						i.stage === "TARGET_DESIGN" &&
						(i.status === "INVALIDATED" || i.status === "REAPPROVAL_REQUIRED"),
				),
			));

	const vpc = view?.vpc;
	const placement = view?.placement;
	const resultOptions = (
		resultQuery.data as
			| {
					options?: TargetView["options"];
			  }
			| undefined
	)?.options;
	const designOptions = view?.options?.length
		? view.options
		: resultOptions || [];
	const selectedOption =
		designOptions.find((o) => o.id === active) || activeOption;
	const optionSubnets = selectedOption?.subnets || [];
	const optionSecurityGroups = selectedOption?.security_groups || [];

	const pmStage = c.stages.find((s) => s.path === "profile_mapping");
	const pmExec = pmStage?.current_execution_id || "";
	const pmViewQuery = useQuery({
		queryKey: ["td-pm-view", c.session.tenantId, projectId, pmExec],
		enabled: Boolean(projectId && pmExec && c.session.tenantId),
		queryFn: async () =>
			(await getStageView(
				c.session,
				projectId,
				"profile_mapping",
				pmExec,
			)) as HyperVView,
		retry: false,
	});
	if (pmExec && pmViewQuery.isLoading) {
		return (
			<StageChrome
				active="Target Design"
				mark="TD"
				title="Target Design"
				subtitle="Loading Profile Mapping"
			>
				<p className="muted" style={{ margin: "12px 20px" }}>
					Loading the approved mapping before Target Design.
				</p>
			</StageChrome>
		);
	}
	if (
		isHyperVView(pmViewQuery.data) ||
		isHyperVTargetView(
			(viewQuery.data || resultQuery.data) as HyperVTargetView | undefined,
		)
	) {
		const hvView = (viewQuery.data || resultQuery.data) as
			| HyperVTargetView
			| undefined;
		return (
			<StageChrome
				active="Target Design"
				mark="TD"
				title="Target Design"
				subtitle="Hyper-V Failover Cluster alternatives"
			>
				<HyperVTargetDesign
					view={hvView}
					diagramSrc={diagramSrc}
					awaitingInput={awaitingInput || !produced}
					awaitingApproval={awaitingApproval}
					reapproval={targetReapproval}
					busy={requirementsMutation.isPending || approveMutation.isPending}
					message={msg}
					selected={
						selected ||
						pinnedOption ||
						hvView?.summary?.recommended_option ||
						""
					}
					onSelected={setSelected}
					onSubmit={(requirements) => {
						void (async () => {
							try {
								if (!projectId || !stageQuery.data) {
									throw new Error("no stage");
								}
								const answer = { requirements };
								const missing = c.decisions.find(
									(d) => d.kind === "MISSING_INFO" || d.kind === "missing_info",
								);
								if (missing) {
									await answerDecision(c.session, projectId, missing.id, {
										expected_stage_version: stageQuery.data.state_version,
										answer,
										comment: "operator Hyper-V cluster requirements",
									});
								} else {
									const arts = await listStageArtifacts(
										c.session,
										projectId,
										"target_design",
									);
									const base =
										arts
											.filter((a) => a.kind.includes("input"))
											.sort((a, b) => b.version - a.version)[0]?.version || 1;
									await editStageInput(c.session, projectId, "target_design", {
										expected_stage_version: stageQuery.data.state_version,
										base_artifact_version: base,
										patch: answer,
										reason: "operator Hyper-V cluster requirements",
										then_rerun: true,
									});
								}
								setMsg("Hyper-V requirements submitted; stage will re-run.");
								await qc.invalidateQueries();
								await c.refresh();
							} catch (err) {
								setMsg(err instanceof ApiError ? err.message : String(err));
							}
						})();
					}}
					onApprove={() => void approveMutation.mutateAsync()}
				/>
			</StageChrome>
		);
	}

	return (
		<StageChrome
			active="Target Design"
			mark="TD"
			title="Target Design"
			subtitle={
				view?.summary
					? `${view.summary.status || "—"} · ${view.summary.option_count ?? 0} options · ${view.summary.vsi_count ?? 0} VSI`
					: "Live target-design view from agents API"
			}
			actions={
				<>
					<input
						className="field"
						style={{ minWidth: 180 }}
						placeholder="execution id"
						value={execOverride || eid}
						onChange={(e) => setExecOverride(e.target.value)}
						disabled={!live}
					/>
					<button
						className="btn"
						type="button"
						disabled={!live}
						onClick={() => {
							setLocalXml(null);
							setEditMode(false);
							void viewQuery.refetch();
							void resultQuery.refetch();
							void diagramQuery.refetch();
							void drawioQuery.refetch();
						}}
					>
						Reload
					</button>
					<button
						className="btn"
						type="button"
						disabled={!produced || !drawioXml || !hasOutput}
						onClick={() =>
							downloadDrawio(
								drawioXml,
								`target-design-${active || "option"}.drawio`,
							)
						}
					>
						Download .drawio
					</button>
					<button
						className="btn primary"
						type="button"
						disabled={!produced || !drawioXml || editMode || !hasOutput}
						onClick={() => setEditMode(true)}
					>
						{editMode ? "Editing…" : "Edit in draw.io"}
					</button>
					<button
						className="btn primary"
						type="button"
						disabled={
							!produced ||
							!awaitingApproval ||
							!hasOutput ||
							approveMutation.isPending ||
							!eid
						}
						onClick={() => void approveMutation.mutateAsync()}
					>
						Approve design
					</button>
				</>
			}
		>
			{!pmReady ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						Target Design stays closed until Profile Mapping has an accepted
						handoff (COMPLETED or accepted output). Finish Profile Mapping
						first.
					</p>
				</div>
			) : null}
			{pmReady && !live ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						Start Target Design from Orchestration first. This page opens for
						missing-input answers or after an output is produced.
					</p>
				</div>
			) : null}
			{msg ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<pre className="mono" style={{ margin: 0 }}>
						{msg}
					</pre>
				</div>
			) : null}
			{targetRevisions.length > 0 ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<h3 style={{ marginTop: 0 }}>Revision impact</h3>
					{targetReapproval ? (
						<p className="err">
							Target Design approval was invalidated. Approve the regenerated
							design again.
						</p>
					) : null}
					<ul>
						{targetRevisions.slice(-5).map((r) => (
							<li key={r.revision_id}>
								Revision {r.number} · {r.changed_stage} · {r.reason}
								{(r.impacted_stages || []).length
									? ` · impacted ${(r.impacted_stages || []).join(", ")}`
									: ""}
								{r.approval_status ? ` · ${r.approval_status}` : ""}
							</li>
						))}
					</ul>
				</div>
			) : null}
			{live && produced && !awaitingInput ? (
				<div style={{ margin: "12px 20px" }}>
					<button
						className="btn"
						type="button"
						onClick={() => setEditRequirements((v) => !v)}
					>
						{editRequirements ? "Hide requirements" : "Edit requirements"}
					</button>
				</div>
			) : null}
			{live && (awaitingInput || (produced && editRequirements)) ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<h3 style={{ marginTop: 0 }}>
						{awaitingInput ? "Missing requirements" : "Target requirements"}
					</h3>
					<p className="muted" style={{ marginTop: 0 }}>
						Submit VPC requirements, then the stage re-runs.{" "}
						<code>ranges_reviewed</code> must be checked.
					</p>
					<div
						style={{
							display: "grid",
							gridTemplateColumns: "repeat(auto-fill,minmax(200px,1fr))",
							gap: 10,
						}}
					>
						<label>
							Name
							<input
								className="field"
								value={reqName}
								onChange={(e) => setReqName(e.target.value)}
							/>
						</label>
						<label>
							Access
							<input
								className="field"
								value={reqAccess}
								onChange={(e) => setReqAccess(e.target.value)}
								placeholder="outbound_only"
							/>
						</label>
						<label>
							Classic DC
							<input
								className="field"
								value={reqDc}
								onChange={(e) => setReqDc(e.target.value)}
							/>
						</label>
						<label>
							Region
							<input
								className="field"
								value={reqRegion}
								onChange={(e) => setReqRegion(e.target.value)}
							/>
						</label>
						<label>
							Zone
							<input
								className="field"
								value={reqZone}
								onChange={(e) => setReqZone(e.target.value)}
							/>
						</label>
						<label>
							Address prefix
							<input
								className="field"
								value={reqPrefix}
								onChange={(e) => setReqPrefix(e.target.value)}
							/>
						</label>
						<label>
							Subnet CIDR
							<input
								className="field"
								value={reqSubnet}
								onChange={(e) => setReqSubnet(e.target.value)}
							/>
						</label>
						<label>
							Classic CIDRs (comma/space)
							<input
								className="field"
								value={reqClassic}
								onChange={(e) => setReqClassic(e.target.value)}
							/>
						</label>
						<label>
							On-prem CIDRs (comma/space)
							<input
								className="field"
								value={reqOnPrem}
								onChange={(e) => setReqOnPrem(e.target.value)}
							/>
						</label>
					</div>
					<h4 style={{ marginBottom: 6 }}>Additional subnets</h4>
					<p className="muted" style={{ marginTop: 0 }}>
						Leave this list empty to use the single Subnet CIDR. Each subnet can
						name source VLANs and assigned VMs.
					</p>
					{subnetRows.map((row, i) => (
						<div
							key={`subnet-${i}`}
							className="row"
							style={{ gap: 6, marginBottom: 6, flexWrap: "wrap" }}
						>
							<input
								className="field"
								aria-label="Subnet name"
								placeholder="Name"
								value={row.name}
								onChange={(e) =>
									setSubnetRows((rows) =>
										rows.map((r, j) =>
											j === i ? { ...r, name: e.target.value } : r,
										),
									)
								}
							/>
							<input
								className="field"
								aria-label="Subnet CIDR"
								placeholder="CIDR"
								value={row.cidr}
								onChange={(e) =>
									setSubnetRows((rows) =>
										rows.map((r, j) =>
											j === i ? { ...r, cidr: e.target.value } : r,
										),
									)
								}
							/>
							<input
								className="field"
								aria-label="Subnet zone"
								placeholder="Zone"
								value={row.zone}
								onChange={(e) =>
									setSubnetRows((rows) =>
										rows.map((r, j) =>
											j === i ? { ...r, zone: e.target.value } : r,
										),
									)
								}
							/>
							<input
								className="field"
								aria-label="Source VLANs"
								placeholder="Source VLAN IDs"
								value={row.sourceVLANs}
								onChange={(e) =>
									setSubnetRows((rows) =>
										rows.map((r, j) =>
											j === i ? { ...r, sourceVLANs: e.target.value } : r,
										),
									)
								}
							/>
							<input
								className="field"
								aria-label="Assigned VMs"
								placeholder="Assigned VM IDs"
								value={row.workloads}
								onChange={(e) =>
									setSubnetRows((rows) =>
										rows.map((r, j) =>
											j === i ? { ...r, workloads: e.target.value } : r,
										),
									)
								}
							/>
							<button
								className="btn"
								type="button"
								onClick={() =>
									setSubnetRows((rows) => rows.filter((_, j) => j !== i))
								}
							>
								Remove subnet
							</button>
						</div>
					))}
					<button
						className="btn"
						type="button"
						onClick={() =>
							setSubnetRows((rows) => [
								...rows,
								{
									name:
										rows.length === 0
											? "subnet-1"
											: `subnet-${rows.length + 1}`,
									cidr: rows.length === 0 ? reqSubnet : "",
									zone: reqZone,
									sourceVLANs: "",
									workloads: "",
								},
							])
						}
					>
						Add subnet
					</button>
					<h4 style={{ marginBottom: 6 }}>Security groups</h4>
					<p className="muted" style={{ marginTop: 0 }}>
						Leave empty to keep one security group per subnet or the default
						shared group.
					</p>
					{sgRows.map((row, i) => (
						<div
							key={`sg-${i}`}
							className="row"
							style={{ gap: 6, marginBottom: 6, flexWrap: "wrap" }}
						>
							<input
								className="field"
								aria-label="Security group name"
								placeholder="Name"
								value={row.name}
								onChange={(e) =>
									setSgRows((rows) =>
										rows.map((r, j) =>
											j === i ? { ...r, name: e.target.value } : r,
										),
									)
								}
							/>
							<input
								className="field"
								aria-label="Security group workloads"
								placeholder="vm:1, vm:2"
								value={row.workloads}
								onChange={(e) =>
									setSgRows((rows) =>
										rows.map((r, j) =>
											j === i ? { ...r, workloads: e.target.value } : r,
										),
									)
								}
							/>
							<button
								className="btn"
								type="button"
								onClick={() =>
									setSgRows((rows) => rows.filter((_, j) => j !== i))
								}
							>
								Remove group
							</button>
						</div>
					))}
					<button
						className="btn"
						type="button"
						onClick={() =>
							setSgRows((rows) => [...rows, { name: "", workloads: "" }])
						}
					>
						Add security group
					</button>
					<label
						style={{
							display: "flex",
							gap: 8,
							marginTop: 12,
							alignItems: "center",
						}}
					>
						<input
							type="checkbox"
							checked={rangesReviewed}
							onChange={(e) => setRangesReviewed(e.target.checked)}
						/>
						Ranges reviewed
					</label>
					<button
						className="btn primary"
						type="button"
						style={{ marginTop: 12 }}
						disabled={requirementsMutation.isPending || !rangesReviewed}
						onClick={() => void requirementsMutation.mutateAsync()}
					>
						Submit requirements
					</button>
				</div>
			) : null}
			{live && failedNoOutput && !hasOutput ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						Stage {stageRow?.state}: no output artifact. Use Retry stage on
						Orchestration after fixing the failure.
					</p>
				</div>
			) : null}
			{produced && !hasOutput ? (
				<div className="card" style={{ margin: "12px 20px" }}>
					<p className="muted" style={{ margin: 0 }}>
						{viewQuery.isLoading || resultQuery.isLoading
							? "Loading Target Design output…"
							: viewQuery.error?.message ||
								resultQuery.error?.message ||
								"Output is ready but the view failed to load. Click Reload (execution should be the latest run)."}
					</p>
				</div>
			) : null}
			{produced && hasOutput ? (
				<>
					<div className="scope" style={{ margin: "0 20px" }}>
						<span className="pill">{placement?.classic_datacenter || "—"}</span>
						<span className="pill">
							{placement?.region || vpc?.region || "—"} /{" "}
							{placement?.zone || vpc?.zone || "—"}
						</span>
						<span className="pill">{vpc?.name || "—"}</span>
						<span className="pill">
							{(view?.ip_mappings || []).length} IP maps
						</span>
						<span className="pill">
							{view?.summary?.sg_rule_count ?? 0} SG rules
						</span>
					</div>
					{(view?.options || []).length > 1 ? (
						<div className="row" style={{ margin: "8px 20px", gap: 8 }}>
							{(view?.options || []).map((o) => (
								<button
									key={o.id}
									className={`btn ${active === o.id ? "primary" : ""}`}
									type="button"
									disabled={editMode}
									onClick={() => {
										setSelected(o.id || "");
										setLocalXml(null);
										setEditMode(false);
									}}
								>
									{o.id}
								</button>
							))}
						</div>
					) : null}
					<p className="hint">
						{editMode
							? "Edit mode: change shapes in draw.io. Done editing saves XML via PUT …/diagram (visual only)."
							: "Draw.io preview by default. Diagram edits are visual only and do not re-run the agent."}
					</p>
					<section className="canvas-wrap" style={{ margin: "14px 20px 0" }}>
						<div className="canvas-head">
							<div>
								<h2 style={{ margin: 0, fontSize: 16 }}>
									Architecture · option {active || "—"}
								</h2>
								<p
									className="muted"
									style={{ margin: "2px 0 0", fontSize: 12 }}
								>
									Live target-design diagram companions for the selected option.
								</p>
							</div>
						</div>
						<div className={`edit-banner ${editMode ? "on" : ""}`}>
							<span>
								Replace this option diagram with a draw.io file, or edit shapes
								then click <b>Done editing</b>.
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
									disabled={saveDiagramMutation.isPending || !editMode}
									onClick={() => setExportReq((n) => n + 1)}
								>
									Done editing
								</button>
							</span>
						</div>
						{drawioQuery.isLoading && !drawioXml ? (
							<div className="diagram-empty muted">Loading diagram…</div>
						) : drawioXml ? (
							<DrawioEmbed
								xml={drawioXml}
								editMode={editMode}
								title="Target Design diagram"
								exportRequestId={exportReq}
								onExport={onExport}
							/>
						) : diagramSrc ? (
							<div className="diagram" style={{ padding: 12, minHeight: 240 }}>
								<object
									title="target design diagram"
									type="image/svg+xml"
									data={diagramSrc}
									style={{ width: "100%", minHeight: 420 }}
								>
									Diagram unavailable for this option.
								</object>
							</div>
						) : (
							<div className="diagram-empty muted">
								{drawioQuery.error?.message ||
									diagramQuery.error?.message ||
									viewQuery.error?.message ||
									"No diagram companion for this option yet."}
							</div>
						)}
					</section>
					<div
						style={{
							display: "grid",
							gridTemplateColumns: "1.1fr .9fr",
							gap: 14,
							margin: "14px 20px 28px",
						}}
					>
						<section className="card">
							<h3 style={{ margin: "0 0 8px", fontSize: 15 }}>
								Design options
							</h3>
							<div className="optgrid">
								{(view?.options || []).map((opt) => {
									const cmp = view?.option_comparison?.find(
										(c) => c.option_id === opt.id,
									);
									const recommended =
										cmp?.recommended ||
										opt.id === view?.summary?.recommended_option;
									return (
										<button
											key={opt.id}
											type="button"
											className={`opt ${opt.id === active ? "on" : ""}`}
											onClick={() => {
												setSelected(opt.id || "");
												setEditMode(false);
												setLocalXml(null);
											}}
										>
											<div className="id">
												{opt.id}
												{recommended ? (
													<span className="tag">recommended</span>
												) : null}
											</div>
											<div className="meta">
												{opt.name ||
													`${opt.access || ""} × ${opt.controls || ""}`.trim() ||
													cmp?.access ||
													""}
											</div>
										</button>
									);
								})}
							</div>
							<div className="muted" style={{ marginTop: 14 }}>
								{vpc ? (
									<>
										<b>{vpc.name}</b> · {vpc.address_prefix} / {vpc.subnet_cidr}
									</>
								) : null}
							</div>
						</section>
						<section className="card">
							<h3 style={{ margin: "0 0 8px", fontSize: 15 }}>
								VSI sizing &amp; IP mapping
							</h3>
							<div style={{ overflow: "auto" }}>
								<table className="inv">
									<thead>
										<tr>
											<th>Source</th>
											<th>Workload</th>
											<th>Profile</th>
											<th>vCPU / RAM</th>
											<th>Source IP</th>
											<th>Target IP</th>
											<th>Subnet</th>
											<th>Method</th>
										</tr>
									</thead>
									<tbody>
										{(view?.ip_mappings || []).map((m) => {
											const wl = workloads.find(
												(w) =>
													w.id === m.target_workload_id ||
													w.source_key === m.source_resource_id,
											);
											return (
												<tr key={`${m.source_resource_id}-${m.target_ip}`}>
													<td className="mono">{m.source_resource_id}</td>
													<td className="mono">
														{m.target_workload_id || wl?.id || "—"}
													</td>
													<td className="mono">{wl?.profile || "—"}</td>
													<td className="mono">
														{wl?.vcpus ?? "—"} / {wl?.ram_gb ?? "—"}
													</td>
													<td className="mono">{m.source_ip || "—"}</td>
													<td className="mono">
														{m.target_ip || wl?.target_ip || "—"}
													</td>
													<td className="mono">
														{m.subnet_id || wl?.subnet_id || "—"}
													</td>
													<td className="mono">{m.method || "—"}</td>
												</tr>
											);
										})}
									</tbody>
								</table>
							</div>
						</section>
					</div>
					<section className="card" style={{ margin: "0 20px 14px" }}>
						<h3 style={{ margin: "0 0 8px", fontSize: 15 }}>
							Subnets, placement, security groups, and NACLs
						</h3>
						<p className="muted">
							Option {active || "—"} · {optionSubnets.length || 1} subnet(s) ·{" "}
							{optionSecurityGroups.length || 1} security group(s)
						</p>
						{optionSubnets.length === 0 ? (
							<p className="muted">
								Subnet {selectedOption?.subnet_cidr || vpc?.subnet_cidr || "—"}
								{selectedOption?.network_acl
									? ` · NACL ${selectedOption.network_acl}`
									: ""}
							</p>
						) : (
							<div style={{ display: "grid", gap: 12 }}>
								{optionSubnets.map((s) => (
									<div key={s.id || s.cidr}>
										<h4 style={{ margin: "0 0 4px" }}>
											{s.name || s.id} · {s.cidr}
											{s.zone ? ` · ${s.zone}` : ""}
										</h4>
										<div className="mono">
											NACL {s.network_acl || "—"}
											{s.default_acl_action
												? ` · default ${s.default_acl_action}`
												: ""}
											{` · ${s.acl_rule_count ?? (s.acl_rules || []).length} ACL rules`}
										</div>
										<div className="mono">
											VMs: {(s.workloads || []).join(", ") || "—"}
											{(s.source_vlan_ids || []).length
												? ` · source VLANs ${(s.source_vlan_ids || []).join(", ")}`
												: ""}
										</div>
										{(s.acl_rules || []).length > 0 ? (
											<div style={{ overflow: "auto", marginTop: 6 }}>
												<table className="inv">
													<thead>
														<tr>
															<th>Rule</th>
															<th>Action</th>
															<th>Direction</th>
															<th>Protocol</th>
															<th>Source</th>
															<th>Destination</th>
														</tr>
													</thead>
													<tbody>
														{(s.acl_rules || []).map((r, i) => (
															<tr key={r.id || i}>
																<td className="mono">{r.id || "—"}</td>
																<td className="mono">{r.action || "—"}</td>
																<td className="mono">{r.direction || "—"}</td>
																<td className="mono">{r.protocol || "—"}</td>
																<td className="mono">{r.source || "—"}</td>
																<td className="mono">{r.destination || "—"}</td>
															</tr>
														))}
													</tbody>
												</table>
											</div>
										) : null}
									</div>
								))}
							</div>
						)}
						{optionSecurityGroups.length > 0 ? (
							<>
								<h4>Security groups</h4>
								<ul>
									{optionSecurityGroups.map((g) => (
										<li key={g.id || g.name} className="mono">
											{g.name || g.id}: {(g.workloads || []).join(", ") || "—"}
										</li>
									))}
								</ul>
							</>
						) : null}
					</section>
					<section className="card" style={{ margin: "0 20px 28px" }}>
						<h3 style={{ margin: "0 0 8px", fontSize: 15 }}>
							Security group policy
						</h3>
						<p className="muted">
							default {view?.security_group_policy?.default_action || "—"}
							{(view?.warnings || []).length
								? ` · warnings: ${(view?.warnings || []).join("; ")}`
								: ""}
						</p>
						<div style={{ overflow: "auto" }}>
							<table className="inv">
								<thead>
									<tr>
										<th>Direction</th>
										<th>Protocol</th>
										<th>Ports</th>
										<th>Source</th>
										<th>Destination</th>
										<th>Origin</th>
									</tr>
								</thead>
								<tbody>
									{(view?.security_group_policy?.rules || []).map((r, i) => (
										<tr key={i}>
											<td className="mono">{r.direction || "—"}</td>
											<td className="mono">{r.protocol || "—"}</td>
											<td className="mono">
												{portsLabel(r.port_min, r.port_max)}
											</td>
											<td className="mono">{r.source || "—"}</td>
											<td className="mono">{r.destination || "—"}</td>
											<td className="mono">{r.origin || "—"}</td>
										</tr>
									))}
								</tbody>
							</table>
						</div>
					</section>
				</>
			) : null}
		</StageChrome>
	);
}
