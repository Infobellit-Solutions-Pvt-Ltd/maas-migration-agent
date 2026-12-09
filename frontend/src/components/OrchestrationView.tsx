import { useState } from "react";
import { formatTime, STAGES, shortHash, stageByType } from "../lib/stages";
import { useConsole } from "../lib/useConsole";

export function OrchestrationView() {
	const c = useConsole();
	const [name, setName] = useState("customer-a-2vm");
	const [vm1, setVm1] = useState("vm-111");
	const [vm2, setVm2] = useState("vm-222");
	const [region, setRegion] = useState("us-south");
	const [zone, setZone] = useState("us-south-1");
	const [mode, setMode] = useState<"GUIDED" | "AUTONOMOUS">("GUIDED");

	const stages = STAGES.map((def) => ({
		def,
		state: c.stages.find((s) => s.stage === def.type)?.state ?? "NOT_STARTED",
	}));
	const currentDef = stageByType(c.current?.stage ?? c.project?.current_stage);
	const currentState = c.current?.state ?? "READY";
	const pin = c.currentExec;
	const awaiting =
		c.project?.execution_mode === "GUIDED" &&
		currentState === "AWAITING_APPROVAL";
	const executions = c.history?.executions ?? [];
	const approvals = c.history?.approvals ?? [];
	const audit = c.history?.audit ?? [];
	const openEscalation = c.escalations.find(
		(e) =>
			e.status === "OPEN" ||
			e.status === "NEEDS_INFORMATION" ||
			e.status === "UNDER_REVIEW" ||
			e.status === "ASSIGNED",
	);
	const resolvedEscalation = c.escalations.find((e) => e.status === "RESOLVED");
	const canRetry =
		currentState === "FAILED" || currentState === "VALIDATION_FAILED";
	const tfPlan = c.terraformPlan;
	const canApproveTf =
		Boolean(tfPlan) &&
		currentDef.type === "MIGRATION_EXECUTION" &&
		!c.terraformActionGranted &&
		(currentState === "COMPLETED" ||
			currentState === "AWAITING_APPROVAL" ||
			Boolean(pin?.stage_output));
	const canProvision =
		Boolean(tfPlan) &&
		c.terraformActionGranted &&
		currentDef.type === "MIGRATION_EXECUTION";

	const nextWhy = !c.project
		? "Create a two-VM project. Mode is immutable for the project lifetime."
		: currentState === "READY"
			? resolvedEscalation
				? `Engineering resolved the escalation. Start ${currentDef.name} for a new attempt.`
				: `Start ${currentDef.name}. The Orchestrator runs that agent and saves the output.`
			: awaiting
				? "Approve the exact artifact id, version, and sha256. The Orchestrator then starts the next stage."
				: currentState === "BLOCKED_ESCALATION" ||
						c.project.status === "BLOCKED_ESCALATION"
					? openEscalation?.status === "NEEDS_INFORMATION"
						? "Engineer needs more information. Autonomous and Guided both stay stopped until RESOLVE or REJECT."
						: "This stage is referred to an engineer. Autonomous will not advance until engineering decides."
					: currentState === "VALIDATION_FAILED"
						? c.project.execution_mode === "AUTONOMOUS"
							? "Autonomous stopped: validation rejected this stage. Use Retry stage — the next stage will not start."
							: "Validation rejected this stage. Use Retry stage after fixing inputs."
						: currentState === "FAILED"
							? c.project.execution_mode === "AUTONOMOUS"
								? "Autonomous stopped: the agent failed. Use Retry stage — completed upstream work is kept."
								: "Stage failed. Use Retry stage; completed upstream stages stay intact."
							: tfPlan && !c.terraformActionGranted
								? "Terraform plan is ready (1 VPC, 1 subnet, 1 SG, 2 VSIs). Approver must grant terraform_apply on the exact plan checksum."
								: canProvision
									? "ACTION approval is granted. Operator can provision within the approved scope."
									: currentState === "COMPLETED" &&
											currentDef.type === "MIGRATION_EXECUTION"
										? "All five stages are COMPLETED. Provision separately if a plan is still pending."
										: c.project.execution_mode === "AUTONOMOUS"
											? "Autonomous mode advances after a valid output. No stage approval is used."
											: `Current stage is ${currentState}.`;

	return (
		<>
			<nav className="pipe" aria-label="Five agents">
				{stages.map((row, i) => (
					<div key={row.def.type} className={`pn ${row.state}`}>
						<div className="step">
							<span className="dot">
								{row.state === "COMPLETED" ? "✓" : i + 1}
							</span>
							<b>{row.def.short}</b>
							<span className="line" />
						</div>
						<small>{row.state}</small>
					</div>
				))}
			</nav>
			<main className="layout">
				<section className="card">
					{!c.project ? (
						<div>
							<div className="kicker">Project intake</div>
							<h2 className="panel-title" style={{ marginTop: 6 }}>
								Open a Phase 1 migration
							</h2>
							<p className="muted">
								Exactly two Classic VMs. Create posts to the Orchestrator with a
								new tenant id. Migration Execution is the fifth stage on this
								pipeline.
							</p>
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
									Actor
									<input className="field" value={c.session.actorId} disabled />
								</label>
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
								<label className="block">
									Target region
									<input
										className="field"
										value={region}
										onChange={(e) => setRegion(e.target.value)}
									/>
								</label>
								<label className="block">
									Target zone
									<input
										className="field"
										value={zone}
										onChange={(e) => setZone(e.target.value)}
									/>
								</label>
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
										Advance after valid output. Cloud actions are later work.
									</div>
								</label>
							</div>
							<div className="scope">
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
								<div>
									<div className="kicker">Target</div>
									<b>{region}</b>
									<div className="mono">{zone}</div>
								</div>
								<div>
									<div className="kicker">Boundary</div>
									<b>2 VMs</b>
									<div className="mono">one project per tenant</div>
								</div>
							</div>
							<button
								className="btn primary"
								type="button"
								disabled={c.busy}
								onClick={() =>
									void c.create({
										name,
										execution_mode: mode,
										source_vm_ids: [vm1.trim(), vm2.trim()],
										target_region: region,
										target_zone: zone,
									})
								}
							>
								Create project
							</button>
						</div>
					) : (
						<div>
							<div className="kicker">Orchestration</div>
							<h2 className="panel-title">{currentDef.name}</h2>
							<p className="muted">
								{currentDef.agent} proposes {currentDef.output}.{" "}
								{currentDef.brief}
							</p>
							<section className="vm-strip" aria-label="VM migration status">
								{c.vms.length === 0 ? (
									<div className="muted">Loading VMs…</div>
								) : (
									c.vms.map((vm) => (
										<div key={vm.id} className="vm-card">
											<div className="kicker">Source VM</div>
											<b className="mono">{vm.source_vm_id}</b>
											<div className="mono">lifecycle {vm.state}</div>
											<div className="mono">
												migration {vm.migration_status ?? "NOT_STARTED"}
											</div>
											<div className="mono">
												monitoring {vm.monitoring_status ?? "UNKNOWN"}
											</div>
											<div className="mono">
												readiness {vm.readiness ?? "NOT_STARTED"}
											</div>
											<div className="muted" style={{ marginTop: 4 }}>
												Baseline until Migration Execution owns status.
											</div>
										</div>
									))
								)}
							</section>
							<div className="dossier">
								<header>
									<div>
										<b>
											{pin?.output_schema || currentDef.output}
											{pin?.output_artifact_version
												? `#${pin.output_artifact_version}`
												: ""}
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
												<td className="mono">
													{pin?.summary || currentDef.brief}
												</td>
											</tr>
											<tr>
												<th>pin</th>
												<td className="mono">
													{pin?.output_sha256
														? `${shortHash(pin.output_sha256)} · v${pin.output_artifact_version ?? "?"}`
														: "sha256 pending"}
												</td>
											</tr>
										</tbody>
									</table>
								</div>
							</div>
							{tfPlan ? (
								<section
									className="dossier"
									style={{ marginTop: 12 }}
									aria-label="Terraform plan"
								>
									<header>
										<div>
											<b>Terraform plan</b>
											<div className="mono">
												1 VPC · 1 subnet · 1 SG · 2 VSIs · module defaults
											</div>
										</div>
										<span
											className={`chip ${c.terraformActionGranted ? "ok" : "warn"}`}
										>
											{c.terraformActionGranted ? "APPROVED" : "PLAN_READY"}
										</span>
									</header>
									<div className="body">
										<table>
											<tbody>
												<tr>
													<th>plan artifact</th>
													<td className="mono">{tfPlan.artifact_id}</td>
												</tr>
												<tr>
													<th>sha256</th>
													<td className="mono">{shortHash(tfPlan.sha256)}</td>
												</tr>
												<tr>
													<th>plan digest</th>
													<td className="mono">
														{shortHash(tfPlan.plan_sha256)}
													</td>
												</tr>
											</tbody>
										</table>
									</div>
								</section>
							) : null}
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
											className={`chip ${
												openEscalation ? "warn" : "plain"
											}`}
										>
											{openEscalation?.status ??
												resolvedEscalation?.status ??
												c.escalations[0]?.status}
										</span>
									</header>
									<div className="body">
										{c.escalations.map((esc) => (
											<div key={esc.id} className="mono" style={{ marginBottom: 6 }}>
												{esc.source_stage} · {esc.status}
												{esc.engineer_decision
													? ` · ${esc.engineer_decision}`
													: ""}
												<div className="muted">{esc.reason || esc.description}</div>
											</div>
										))}
									</div>
								</section>
							) : null}
							<div className="dock" style={{ marginTop: 14 }}>
								<div className="why">{nextWhy}</div>
								<div className="row">
									<button
										className="btn primary"
										type="button"
										disabled={c.busy || currentState !== "READY"}
										onClick={() => void c.startCurrent()}
									>
										Start stage
									</button>
									<button
										className="btn"
										type="button"
										disabled={c.busy || !canRetry}
										onClick={() => void c.retryCurrent()}
									>
										Retry stage
									</button>
									<button
										className="btn approve"
										type="button"
										disabled={c.busy || !awaiting}
										onClick={() => void c.approveCurrent()}
									>
										Approve exact artifact
									</button>
									<button
										className="btn approve"
										type="button"
										disabled={c.busy || !canApproveTf}
										onClick={() => void c.approveTerraform()}
									>
										Approve Terraform apply
									</button>
									<button
										className="btn primary"
										type="button"
										disabled={c.busy || !canProvision}
										onClick={() => void c.provisionTerraform()}
									>
										Provision
									</button>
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
							History
						</h2>
						<div className="exec-history">
							{executions.length === 0 ? (
								<div className="muted">No stage executions yet.</div>
							) : (
								executions.map((ex) => (
									<div key={ex.execution_id} className="exec-row">
										<b>
											{ex.stage} · attempt {ex.attempt_no}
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
							Approvals
						</div>
						<div className="exec-history">
							{approvals.length === 0 ? (
								<div className="muted">No stage approvals yet.</div>
							) : (
								approvals.map((a) => (
									<div key={a.id} className="exec-row">
										<b>
											{a.stage} · {a.approval_type}
										</b>
										<div className="mono">
											{a.status} · v{a.payload_version} ·{" "}
											{shortHash(a.payload_sha256)}
										</div>
										<div className="mono">{formatTime(a.created_at)}</div>
									</div>
								))
							)}
						</div>
						<div className="kicker" style={{ marginTop: 14 }}>
							Audit
						</div>
						<ol className="timeline">
							{audit.length === 0 ? (
								<li>
									<span className="when">—</span>
									<span className="muted">No audit events yet.</span>
								</li>
							) : (
								audit.map((event) => (
									<li key={event.id}>
										<span className="when">{formatTime(event.created_at)}</span>
										<span>
											{event.action}
											{event.decision ? ` · ${event.decision}` : ""}
										</span>
									</li>
								))
							)}
						</ol>
					</section>
				</aside>
			</main>
		</>
	);
}
