import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { ApiError, answerDecision, getStageView } from "../lib/api";
import { isDiscoveryCommunicationDecision } from "../lib/communication";
import {
	blockerGaps,
	type HyperVView,
	hypervSummary,
	isHyperVView,
	unacknowledgedBlockers,
} from "../lib/hyperv";
import {
	inventoryUploadForPath,
	parseSourceVmIds,
} from "../lib/inventoryFiles";
import type { CollectionPreference, MigrationPath } from "../lib/session";
import { pathLabel } from "../lib/session";
import {
	type AgentStagePath,
	formatTime,
	profileMappingHandoffReady,
	STAGES,
	shortHash,
	stageByType,
	stagePageOpenable,
	stageRoute,
} from "../lib/stages";
import { useConsole } from "../lib/useConsole";
import { CommunicationDecisionForm } from "./CommunicationDecisionForm";
import { RevisionHistory } from "./RevisionHistory";

export function OrchestrationView() {
	const c = useConsole();
	const [path, setPath] = useState<MigrationPath>("classic");
	const [name, setName] = useState("customer-a-2vm");
	const [vm1, setVm1] = useState("111");
	const [vm2, setVm2] = useState("222");
	const [vmwareVms, setVmwareVms] = useState("");
	const [accountRef, setAccountRef] = useState("acct-ref");
	const [accountId, setAccountId] = useState("999001");
	const [mode, setMode] = useState<"GUIDED" | "AUTONOMOUS">("GUIDED");
	const [collect, setCollect] = useState<CollectionPreference>("LIVE");
	const [inventoryFile, setInventoryFile] = useState<File | null>(null);
	const [fileError, setFileError] = useState<string | null>(null);
	const [decisionBusy, setDecisionBusy] = useState<string | null>(null);
	const [decisionErr, setDecisionErr] = useState<string | null>(null);

	const stages = STAGES.map((def) => {
		if (!def.agentsApi) {
			return { def, state: "NOT_STARTED" as const };
		}
		return {
			def,
			state: c.stages.find((s) => s.stage === def.type)?.state ?? "NOT_STARTED",
		};
	});
	const currentDef = stageByType(c.current?.stage ?? c.project?.current_stage);
	const currentState = c.current?.state ?? "READY";
	const pin = c.currentExec;
	const canRetry =
		currentState === "FAILED" ||
		currentState === "VALIDATION_FAILED" ||
		currentState === "BLOCKED_ESCALATION";
	const openEscalation = c.escalations.find(
		(e) =>
			e.status === "OPEN" ||
			e.status === "NEEDS_INFORMATION" ||
			e.status === "UNDER_REVIEW" ||
			e.status === "ASSIGNED",
	);
	const resolvedEscalation = c.escalations.find((e) => e.status === "RESOLVED");
	const pmReady = profileMappingHandoffReady(c.stages, c.handoffs);
	const pmStage = c.stages.find((s) => s.path === "profile_mapping");
	const pmExec = pmStage?.current_execution_id || "";
	const [acknowledgedGaps, setAcknowledgedGaps] = useState<string[]>([]);
	const pmViewQuery = useQuery({
		queryKey: ["orch-pm-view", c.session.tenantId, c.project?.id, pmExec],
		enabled: Boolean(c.project?.id && pmExec && c.session.tenantId),
		queryFn: async () =>
			(await getStageView(
				c.session,
				c.project?.id ?? "",
				"profile_mapping",
				pmExec,
			)) as HyperVView,
		retry: false,
	});
	const hypervProject = isHyperVView(pmViewQuery.data);
	const stageBrief =
		hypervProject && currentDef.path === "target_design"
			? "Size the Hyper-V Failover Cluster, compare alternatives, and pin the selected path."
			: currentDef.brief;
	const hypervBlockers = hypervProject ? blockerGaps(pmViewQuery.data) : [];
	const hypervUnacked = hypervProject
		? unacknowledgedBlockers(pmViewQuery.data, acknowledgedGaps)
		: [];
	const hypervSummaryCounts = hypervProject
		? hypervSummary(pmViewQuery.data)
		: null;
	const awaiting =
		(c.project?.execution_mode === "GUIDED" || hypervProject) &&
		currentState === "AWAITING_APPROVAL";
	const canStart =
		currentState === "READY" &&
		currentDef.agentsApi &&
		(currentDef.path !== "target_design" || pmReady);

	const canOpen = (path: AgentStagePath) =>
		stagePageOpenable(path, c.stages, c.handoffs);

	const execFor = (path: AgentStagePath) =>
		c.stages.find((s) => s.path === path)?.current_execution_id || undefined;

	const answerPath =
		currentDef.path === "profile_mapping" || currentDef.path === "target_design"
			? currentDef.path
			: null;

	const nextWhy = !c.project
		? "Choose Classic to VPC or VMware to Hyper-V. Classic LIVE uses server IBM_API_KEY; VMware LIVE uses server VCENTER_* settings. Otherwise upload the matching inventory file."
		: !currentDef.agentsApi
			? "Target Design is the last stage on this agents API. Migration Execution stays on cmd/orchestrator."
			: currentDef.path === "target_design" &&
					currentState === "READY" &&
					!pmReady
				? "Approve Profile Mapping first. Target Design needs an active Profile Mapping handoff."
				: currentState === "AWAITING_INPUT"
					? currentDef.path === "discovery" &&
						c.decisions.some(isDiscoveryCommunicationDecision)
						? "Answer the communication_missing decision in Open decisions before continuing."
						: `Open ${currentDef.name} and answer the missing-info decisions before continuing.`
					: currentState === "READY"
						? resolvedEscalation
							? `Engineering resolved the escalation. Start ${currentDef.name} for a new attempt.`
							: `Start ${currentDef.name}. The Orchestrator runs that agent and saves the output.`
						: awaiting
							? "Approve the exact artifact id, version, and sha256. The Orchestrator then starts the next stage."
							: currentState === "BLOCKED_ESCALATION" ||
									c.project.status === "BLOCKED_ESCALATION"
								? openEscalation?.status === "NEEDS_INFORMATION"
									? "Engineer needs more information. Both modes stay stopped until RESOLVE or REJECT."
									: "This stage is referred to an engineer."
								: currentState === "VALIDATION_FAILED" ||
										currentState === "FAILED"
									? "Use Retry stage after fixing inputs. Completed upstream work is kept."
									: currentState === "COMPLETED" &&
											currentDef.path === "target_design"
										? "Discovery through Target Design are complete on the agents API."
										: c.project.execution_mode === "AUTONOMOUS"
											? "Autonomous mode advances after a valid output."
											: `Current stage is ${currentState}.`;

	const answerException = async (
		decisionId: string,
		action: "RETRY" | "ESCALATE",
	) => {
		if (!c.project?.id || !c.current) return;
		setDecisionBusy(decisionId);
		setDecisionErr(null);
		try {
			await answerDecision(c.session, c.project.id, decisionId, {
				expected_stage_version: c.current.state_version,
				answer: { action },
				comment: `console ${action.toLowerCase()}`,
			});
			await c.refresh();
		} catch (err) {
			setDecisionErr(
				err instanceof ApiError
					? err.message
					: err instanceof Error
						? err.message
						: "decision answer failed",
			);
		} finally {
			setDecisionBusy(null);
		}
	};

	return (
		<>
			<nav className="pipe" aria-label="Five agents">
				{stages.map((row, i) => (
					<div
						key={row.def.type}
						className={`pn ${row.state}`}
						style={row.def.agentsApi ? undefined : { opacity: 0.45 }}
					>
						<div className="step">
							<span className="dot">
								{row.state === "COMPLETED" ? "✓" : i + 1}
							</span>
							<b>{row.def.short}</b>
							<span className="line" />
						</div>
						<small>{row.def.agentsApi ? row.state : "later"}</small>
					</div>
				))}
			</nav>
			<main className="layout">
				<section className="card">
					{!c.project ? (
						<div>
							<div className="kicker">Project intake</div>
							<h2 className="panel-title" style={{ marginTop: 6 }}>
								Open a migration
							</h2>
							<p className="muted">
								Choose Classic to VPC or VMware to Hyper-V. Classic uses two
								source VMs. VMware can collect from vCenter or an RVTools
								workbook. Mode is immutable.
							</p>
							<div className="seg" style={{ marginTop: 12 }}>
								<label>
									<input
										type="radio"
										name="path"
										value="classic"
										checked={path === "classic"}
										onChange={() => {
											setPath("classic");
											setInventoryFile(null);
											setFileError(null);
										}}
									/>{" "}
									<b>Classic to VPC</b>
									<div className="muted">
										Two Classic VMs. SoftLayer LIVE needs{" "}
										<code>IBM_API_KEY</code>; otherwise upload Cognos Excel,
										UTF-16 TSV, or discovery JSON.
									</div>
								</label>
								<label>
									<input
										type="radio"
										name="path"
										value="vmware"
										checked={path === "vmware"}
										onChange={() => {
											setPath("vmware");
											setInventoryFile(null);
											setFileError(null);
										}}
									/>{" "}
									<b>VMware to Hyper-V</b>
									<div className="muted">
										Live vCenter uses server <code>VCENTER_*</code> settings.
										Otherwise upload an RVTools <code>.xlsx</code> workbook.
									</div>
								</label>
							</div>
							<div className="create-grid">
								<label className="block">
									Project name
									<input
										className="field"
										value={name}
										onChange={(e) => setName(e.target.value)}
									/>
								</label>
								<label className="block">
									Operator
									<input
										className="field"
										value={c.session.userId || "…"}
										disabled
									/>
								</label>
								<label className="block">
									Account ref
									<input
										className="field"
										value={accountRef}
										onChange={(e) => setAccountRef(e.target.value)}
									/>
								</label>
								{path === "classic" ? (
									<label className="block">
										Account id
										<input
											className="field"
											value={accountId}
											onChange={(e) => setAccountId(e.target.value)}
										/>
									</label>
								) : (
									<label className="block">
										Source VMs
										<input
											className="field"
											placeholder="Leave blank to include every discovered VM"
											value={vmwareVms}
											onChange={(e) => setVmwareVms(e.target.value)}
										/>
									</label>
								)}
								{path === "classic" ? (
									<>
										<label className="block">
											Source VM 1
											<input
												className="field"
												value={vm1}
												onChange={(e) => setVm1(e.target.value)}
											/>
										</label>
										<label className="block">
											Source VM 2
											<input
												className="field"
												value={vm2}
												onChange={(e) => setVm2(e.target.value)}
											/>
										</label>
									</>
								) : null}
							</div>
							<div className="seg" style={{ marginTop: 12 }}>
								<label>
									<input
										type="radio"
										name="mode"
										value="GUIDED"
										checked={mode === "GUIDED"}
										onChange={() => setMode("GUIDED")}
									/>{" "}
									<b>Guided</b>
									<div className="muted">Stage approval after every agent.</div>
								</label>
								<label>
									<input
										type="radio"
										name="mode"
										value="AUTONOMOUS"
										checked={mode === "AUTONOMOUS"}
										onChange={() => setMode("AUTONOMOUS")}
									/>{" "}
									<b>Autonomous</b>
									<div className="muted">
										Advance after valid output. Cloud actions stay later.
									</div>
								</label>
							</div>
							<div className="seg" style={{ marginTop: 12 }}>
								<label>
									<input
										type="radio"
										name="collect"
										value="LIVE"
										checked={collect === "LIVE"}
										onChange={() => setCollect("LIVE")}
									/>{" "}
									<b>
										{path === "vmware"
											? "Collect from vCenter"
											: "Connect IBM API key"}
									</b>
									<div className="muted">
										{path === "vmware" ? (
											<>
												Uses server <code>VCENTER_URL</code>,{" "}
												<code>VCENTER_USERNAME</code>, and{" "}
												<code>VCENTER_PASSWORD</code>. Credentials stay on the
												server.
											</>
										) : (
											<>
												Uses server <code>IBM_API_KEY</code> at Discovery run.
												Never sent from the browser.
											</>
										)}
									</div>
								</label>
								<label>
									<input
										type="radio"
										name="collect"
										value="IMPORT"
										checked={collect === "IMPORT"}
										onChange={() => setCollect("IMPORT")}
									/>{" "}
									<b>
										{path === "vmware"
											? "Upload RVTools workbook"
											: "Upload inventory file"}
									</b>
									<div className="muted">
										{path === "vmware"
											? "Accepts an RVTools .xlsx export"
											: "Accepts Cognos .xlsx .csv .tsv or discovery JSON"}
									</div>
									<input
										className="field"
										type="file"
										accept={
											path === "vmware" ? ".xlsx" : ".xlsx,.csv,.tsv,.json"
										}
										style={{ marginTop: 8 }}
										onChange={(e) => {
											setInventoryFile(e.target.files?.[0] ?? null);
											setFileError(null);
										}}
									/>
								</label>
							</div>
							<div className="scope">
								{path === "classic" ? (
									<>
										<div>
											<div className="kicker">Source</div>
											<b>{vm1}</b>
											<div className="mono">Classic</div>
										</div>
										<div>
											<div className="kicker">Source</div>
											<b>{vm2}</b>
											<div className="mono">Classic</div>
										</div>
									</>
								) : (
									<div>
										<div className="kicker">Source</div>
										<b>
											{parseSourceVmIds(vmwareVms).length
												? parseSourceVmIds(vmwareVms).join(", ")
												: "All discovered VMs"}
										</b>
										<div className="mono">VMware</div>
									</div>
								)}
								<div>
									<div className="kicker">Account</div>
									<b>{accountRef}</b>
									<div className="mono">
										{path === "classic" ? accountId : pathLabel(path)}
									</div>
								</div>
								<div>
									<div className="kicker">Path</div>
									<b>{pathLabel(path)}</b>
									<div className="mono">
										{path === "classic" ? "2 VMs" : "optional VM filter"}
									</div>
								</div>
							</div>
							{fileError ? (
								<div className="error" style={{ marginBottom: 8 }}>
									{fileError}
								</div>
							) : null}
							<button
								className="btn primary"
								type="button"
								disabled={c.busy}
								onClick={() => {
									void (async () => {
										setFileError(null);
										if (!accountRef.trim()) {
											alert("account ref is required");
											return;
										}
										let idNum = 0;
										if (path === "classic") {
											idNum = Number(accountId);
											if (!Number.isFinite(idNum) || idNum <= 0) {
												alert("account id must be a positive number");
												return;
											}
											if (!vm1.trim() || !vm2.trim()) {
												alert("Classic projects need exactly two source VMs");
												return;
											}
										}
										if (collect === "IMPORT") {
											if (!inventoryFile) {
												alert(
													path === "vmware"
														? "Upload an RVTools workbook, or switch to live vCenter."
														: "Upload an inventory file for IMPORT, or switch to LIVE.",
												);
												return;
											}
											try {
												await inventoryUploadForPath(path, inventoryFile);
											} catch (err) {
												setFileError(
													err instanceof Error
														? err.message
														: "inventory file does not match the selected path",
												);
												return;
											}
										}
										void c.create({
											name,
											execution_mode: mode,
											account_ref: accountRef.trim(),
											account_id: idNum,
											source_vm_ids:
												path === "classic"
													? [vm1.trim(), vm2.trim()]
													: parseSourceVmIds(vmwareVms),
											collection_preference: collect,
											platform: path,
											inventoryFile,
										});
									})();
								}}
							>
								Create project
							</button>
						</div>
					) : (
						<div>
							<div className="kicker">Orchestration</div>
							<h2 className="panel-title">{currentDef.name}</h2>
							<p className="muted">
								{currentDef.agent} proposes {currentDef.output}. {stageBrief}
							</p>
							<section className="vm-strip" aria-label="Selected source VMs">
								{(c.project.source_vm_ids.length
									? c.project.source_vm_ids
									: ["All discovered VMs"]
								).map((id) => (
									<div key={id} className="vm-card">
										<div className="kicker">
											{pathLabel(c.project?.platform)}
										</div>
										<b className="mono">{id}</b>
										<div className="mono">
											collection {c.project?.collection}
										</div>
										<div className="mono">account {c.project?.account_ref}</div>
									</div>
								))}
							</section>
							<div className="dossier">
								<header>
									<div>
										<b>
											{pin?.output_schema || currentDef.output}
											{pin?.attempt_no ? `#${pin.attempt_no}` : ""}
										</b>
										<div className="mono">
											{pin?.output_artifact_id
												? `id ${pin.output_artifact_id}`
												: "artifact pending"}
											{" · "}
											sha256{" "}
											{pin?.output_sha256 || "pending until the agent returns"}
										</div>
									</div>
									<span
										className={`chip ${
											awaiting
												? "warn"
												: currentState === "COMPLETED"
													? "ok"
													: "plain"
										}`}
									>
										{awaiting ? "STAGE" : currentState}
									</span>
								</header>
								<div className="body">
									<table>
										<tbody>
											<tr>
												<th>schema</th>
												<td className="mono">
													{pin?.output_schema || currentDef.output}
												</td>
											</tr>
											<tr>
												<th>execution</th>
												<td className="mono">
													{pin?.execution_id ||
														c.current?.current_execution_id ||
														"—"}
												</td>
											</tr>
											<tr>
												<th>validation</th>
												<td className="mono">
													{pin?.validation_verdict || "not run"}
												</td>
											</tr>
											<tr>
												<th>summary</th>
												<td className="mono">{pin?.summary || stageBrief}</td>
											</tr>
											<tr>
												<th>pin</th>
												<td className="mono">
													{pin?.output_sha256
														? shortHash(pin.output_sha256)
														: "sha256 pending"}
												</td>
											</tr>
										</tbody>
									</table>
								</div>
							</div>
							{c.escalations.length > 0 ? (
								<section
									className="dossier"
									style={{ marginTop: 12 }}
									aria-label="Escalations"
								>
									<header>
										<div>
											<b>Engineering escalations</b>
										</div>
										<span
											className={`chip ${openEscalation ? "warn" : "plain"}`}
										>
											{openEscalation?.status ??
												resolvedEscalation?.status ??
												c.escalations[0]?.status}
										</span>
									</header>
									<div className="body">
										{c.escalations.map((esc) => (
											<div
												key={esc.id}
												className="mono"
												style={{ marginBottom: 6 }}
											>
												{esc.source_stage} · {esc.status}
												{esc.engineer_decision
													? ` · ${esc.engineer_decision}`
													: ""}
												<div className="muted">
													{esc.reason || esc.description}
												</div>
											</div>
										))}
									</div>
								</section>
							) : null}
							{c.decisions.length > 0 ? (
								<section
									className="dossier"
									style={{ marginTop: 12 }}
									aria-label="Open decisions"
								>
									<header>
										<div>
											<b>Open decisions</b>
										</div>
										<span className="chip warn">{c.decisions.length}</span>
									</header>
									<div className="body">
										{c.decisions.map((d) => (
											<div
												key={d.id}
												className="mono"
												style={{ marginBottom: 8 }}
											>
												{d.code} · {d.kind}
												<div className="muted">{d.prompt}</div>
												<div
													className="row"
													style={{ gap: 8, marginTop: 6, flexWrap: "wrap" }}
												>
													{d.kind === "EXCEPTION" || d.kind === "exception" ? (
														<>
															<button
																className="btn"
																type="button"
																disabled={
																	c.busy || decisionBusy === d.id || !c.current
																}
																onClick={() =>
																	void answerException(d.id, "RETRY")
																}
															>
																Retry
															</button>
															<button
																className="btn"
																type="button"
																disabled={
																	c.busy || decisionBusy === d.id || !c.current
																}
																onClick={() =>
																	void answerException(d.id, "ESCALATE")
																}
															>
																Escalate
															</button>
														</>
													) : isDiscoveryCommunicationDecision(d) &&
														c.project?.id ? (
														<CommunicationDecisionForm
															session={c.session}
															projectId={c.project.id}
															decisionId={d.id}
															stageVersion={
																c.stages.find((s) => s.path === "discovery")
																	?.state_version ??
																c.current?.state_version ??
																0
															}
															sourceVmIds={
																c.project.source_vm_ids?.length
																	? c.project.source_vm_ids
																	: c.session.sourceVmIds || []
															}
															disabled={c.busy}
															onAnswered={async () => {
																await c.refresh();
															}}
														/>
													) : answerPath ? (
														<Link
															className="btn primary"
															to={stageRoute(answerPath)}
															search={{
																project: c.project?.id,
																execution: execFor(answerPath),
															}}
														>
															Answer on {currentDef.name}
														</Link>
													) : null}
												</div>
											</div>
										))}
										{decisionErr ? (
											<div className="error" style={{ marginTop: 8 }}>
												{decisionErr}
											</div>
										) : null}
									</div>
								</section>
							) : null}
							{hypervSummaryCounts ? (
								<div className="card" style={{ marginTop: 14 }}>
									<div className="kicker">Hyper-V mapping readiness</div>
									<div className="mono">
										selected {hypervSummaryCounts.selected} · ready{" "}
										{hypervSummaryCounts.ready} · ready with warnings{" "}
										{hypervSummaryCounts.warnings} · not ready{" "}
										{hypervSummaryCounts.notReady} · open gaps{" "}
										{hypervSummaryCounts.openGaps}
									</div>
									{hypervBlockers.length ? (
										<div style={{ marginTop: 8 }}>
											{hypervBlockers.map((g) => (
												<label key={g.gap_id} style={{ display: "block" }}>
													<input
														type="checkbox"
														checked={acknowledgedGaps.includes(g.gap_id)}
														onChange={() =>
															setAcknowledgedGaps((prev) =>
																prev.includes(g.gap_id)
																	? prev.filter((id) => id !== g.gap_id)
																	: [...prev, g.gap_id],
															)
														}
													/>{" "}
													<span className="mono">{g.gap_id}</span> · {g.message}
												</label>
											))}
										</div>
									) : null}
									<div className="muted" style={{ marginTop: 8 }}>
										{pmStage?.state === "COMPLETED"
											? "Hyper-V mapping is approved. Start Target Design to size the Failover Cluster."
											: "Approve the Hyper-V mapping, then start Target Design to size the Failover Cluster."}
									</div>
								</div>
							) : null}
							<div className="dock" style={{ marginTop: 14 }}>
								<div className="why">{nextWhy}</div>
								<div className="row" style={{ flexWrap: "wrap" }}>
									<button
										className="btn primary"
										type="button"
										disabled={c.busy || !canStart}
										onClick={() => void c.startCurrent()}
										title={
											currentDef.path === "target_design" && !pmReady
												? "Profile Mapping handoff required"
												: undefined
										}
									>
										Start stage
									</button>
									<button
										className="btn"
										type="button"
										disabled={c.busy || !currentDef.agentsApi || !canRetry}
										onClick={() => void c.retryCurrent()}
									>
										Retry stage
									</button>
									<button
										className="btn approve"
										type="button"
										disabled={
											c.busy ||
											!awaiting ||
											(hypervProject &&
												currentDef.path === "profile_mapping" &&
												hypervUnacked.length > 0)
										}
										onClick={() =>
											void c.approveCurrent(
												hypervProject && currentDef.path === "profile_mapping"
													? acknowledgedGaps
													: undefined,
											)
										}
									>
										Approve exact artifact
									</button>
									{(
										[
											["discovery", "Open Discovery inventory"],
											["source_design", "Open Source Design"],
											["profile_mapping", "Open Profile Mapping"],
											["target_design", "Open Target Design"],
										] as const
									).map(([path, label]) =>
										canOpen(path) ? (
											<Link
												key={path}
												className="btn"
												to={stageRoute(path)}
												search={{
													project: c.project?.id,
													execution: execFor(path),
												}}
											>
												{label}
											</Link>
										) : (
											<button
												key={path}
												className="btn"
												type="button"
												disabled
												title={
													path === "target_design" && !pmReady
														? "Approve Profile Mapping first"
														: "Run this stage first"
												}
												style={{ opacity: 0.45 }}
											>
												{label}
											</button>
										),
									)}
								</div>
							</div>
						</div>
					)}
				</section>
				<aside>
					<section className="card">
						<div className="kicker">Handoffs</div>
						<h2 className="panel-title" style={{ marginTop: 6 }}>
							Pinned stage outputs
						</h2>
						<div className="handoffs">
							{c.handoffs.length === 0 ? (
								<div className="muted">No handoffs yet.</div>
							) : (
								c.handoffs.map((h) => (
									<div key={h.handoff_id}>
										<b>
											{h.from_stage} → {h.to_stage}
										</b>
										<div className="mono">
											{h.status} · {h.validation_status}
											{h.stage_approval_id
												? " · approval pinned"
												: " · autonomous"}
										</div>
										<div className="mono">
											{h.contract_schema} · v{h.source_output_version} ·{" "}
											{shortHash(h.source_output_sha256)}
										</div>
									</div>
								))
							)}
						</div>
					</section>
					<section className="card" style={{ marginTop: 12 }}>
						<div className="kicker">Executions</div>
						<h2 className="panel-title" style={{ marginTop: 6 }}>
							Current stage
						</h2>
						<div className="exec-history">
							{c.currentExecs.length === 0 ? (
								<div className="muted">No stage executions yet.</div>
							) : (
								c.currentExecs.map((ex) => (
									<div key={ex.execution_id} className="exec-row">
										<b>
											{currentDef.path} · attempt {ex.attempt_no}
											{ex.trigger ? ` · ${ex.trigger}` : ""}
										</b>
										<div className="mono">
											{ex.state}
											{ex.validation_verdict
												? ` · ${ex.validation_verdict}`
												: ""}
											{ex.outcome ? ` · ${ex.outcome}` : ""}
										</div>
										<div className="mono">
											{formatTime(ex.started_at)}
											{ex.completed_at
												? ` → ${formatTime(ex.completed_at)}`
												: ""}
										</div>
										{ex.summary ? (
											<div className="muted">{ex.summary}</div>
										) : null}
									</div>
								))
							)}
						</div>
						<div className="kicker" style={{ marginTop: 14 }}>
							Audit
						</div>
						<ol className="timeline">
							{c.audit.length === 0 ? (
								<li>
									<span className="when">—</span>
									<span className="muted">No audit events yet.</span>
								</li>
							) : (
								c.audit.map((event) => (
									<li key={event.id}>
										<span className="when">{formatTime(event.created_at)}</span>
										<span>
											{event.event_type}
											{event.actor_id ? ` · ${event.actor_id}` : ""}
										</span>
									</li>
								))
							)}
						</ol>
					</section>
					{c.project?.id ? (
						<RevisionHistory
							session={c.session}
							projectId={c.project.id}
							failedStage={currentDef.type}
							failed={canRetry}
						/>
					) : null}
				</aside>
			</main>
		</>
	);
}
