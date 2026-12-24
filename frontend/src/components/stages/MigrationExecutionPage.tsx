import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import {
	getExceptionInbox,
	getVMDashboard,
	getWaveDashboard,
	routeException,
	setProjectConcurrency,
	waveControlAction,
} from "../../lib/api";
import { resolveStageContext, type StageSearch } from "../../lib/stageNav";
import { shortHash } from "../../lib/stages";
import { useConsole } from "../../lib/useConsole";
import { StageChrome } from "./StageChrome";

export function MigrationExecutionPage({ search }: { search: StageSearch }) {
	const c = useConsole();
	const queryClient = useQueryClient();
	const { projectId } = resolveStageContext(c.session, search);
	const [actionMsg, setActionMsg] = useState<string | null>(null);

	const waveDash = useQuery({
		queryKey: ["wave-dashboard", c.session.tenantId, projectId],
		queryFn: () => getWaveDashboard(c.session, projectId!),
		enabled: Boolean(projectId && c.session.tenantId),
		refetchInterval: 5000,
	});

	const vmDash = useQuery({
		queryKey: ["vm-dashboard", c.session.tenantId, projectId],
		queryFn: () => getVMDashboard(c.session, projectId!),
		enabled: Boolean(projectId && c.session.tenantId),
		refetchInterval: 5000,
	});

	const exceptions = useQuery({
		queryKey: ["exception-inbox", c.session.tenantId, projectId],
		queryFn: () => getExceptionInbox(c.session, projectId!),
		enabled: Boolean(projectId && c.session.tenantId),
		refetchInterval: 5000,
	});

	const refreshAll = async () => {
		await Promise.all([
			queryClient.invalidateQueries({ queryKey: ["wave-dashboard"] }),
			queryClient.invalidateQueries({ queryKey: ["vm-dashboard"] }),
			queryClient.invalidateQueries({ queryKey: ["exception-inbox"] }),
		]);
	};

	const waveMut = useMutation({
		mutationFn: async (args: {
			waveId: string;
			action: "start" | "pause" | "resume" | "stop";
		}) => waveControlAction(c.session, projectId!, args.waveId, args.action),
		onSuccess: async (_, vars) => {
			setActionMsg(`Wave ${vars.action} succeeded.`);
			await refreshAll();
		},
		onError: (err) => setActionMsg(String(err)),
	});

	const concMut = useMutation({
		mutationFn: async (n: number) => setProjectConcurrency(c.session, projectId!, n),
		onSuccess: async (_, n) => {
			setActionMsg(`Concurrency updated to ${n}.`);
			await refreshAll();
		},
		onError: (err) => setActionMsg(String(err)),
	});

	const routeMut = useMutation({
		mutationFn: async (exceptionId: string) =>
			routeException(c.session, projectId!, exceptionId),
		onSuccess: async (res) => {
			setActionMsg(
				`Routed exception to ${res.exception.responsible_stage} (no auto-rerun).`,
			);
			await refreshAll();
		},
		onError: (err) => setActionMsg(String(err)),
	});

	const wData = waveDash.data;
	const vData = vmDash.data;
	const eData = exceptions.data;

	return (
		<StageChrome
			active="Migration Execution"
			mark="5"
			title="Migration Execution — Waves, VMs & Exceptions"
			subtitle="Wave dashboard, per-VM status, exception inbox, and state-gated pause / stop / resume / retry controls."
		>
			{actionMsg ? <div className="panel">{actionMsg}</div> : null}

			<section className="panel">
				<div className="row" style={{ justifyContent: "space-between" }}>
					<div>
						<h2>Wave Dashboard</h2>
						<small>
							Path: {wData?.migration_path ?? "—"} · Plan v
							{wData?.plan_version ?? 0} ({wData?.plan_status ?? "NONE"}) · Open
							exceptions: {wData?.open_exception_count ?? 0}
						</small>
					</div>
					<label className="row">
						<span>Concurrency (1–5):</span>
						<select
							value={wData?.concurrency ?? 1}
							disabled={!projectId || concMut.isPending}
							onChange={(e) => concMut.mutate(Number(e.target.value))}
						>
							{[1, 2, 3, 4, 5].map((n) => (
								<option key={n} value={n}>
									{n}
								</option>
							))}
						</select>
					</label>
				</div>

				<table>
					<thead>
						<tr>
							<th>Wave</th>
							<th>State</th>
							<th>Concurrency</th>
							<th>Counts (R / Run / Fail / Lock)</th>
							<th>Controls</th>
						</tr>
					</thead>
					<tbody>
						{(wData?.waves ?? []).map((w) => (
							<tr key={w.wave_id}>
								<td>
									<strong>
										#{w.sequence} {w.name}
									</strong>
								</td>
								<td>
									<span className="chip plain">{w.state}</span>
								</td>
								<td>{w.concurrency}</td>
								<td>
									{w.counts.ready} / {w.counts.running} / {w.counts.failed} /{" "}
									{w.counts.locked_completed} (total {w.counts.total})
								</td>
								<td className="row">
									<button
										className="btn"
										type="button"
										disabled={!w.controls.can_start || waveMut.isPending}
										onClick={() =>
											waveMut.mutate({ waveId: w.wave_id, action: "start" })
										}
									>
										Start
									</button>
									<button
										className="btn"
										type="button"
										disabled={!w.controls.can_pause || waveMut.isPending}
										onClick={() =>
											waveMut.mutate({ waveId: w.wave_id, action: "pause" })
										}
									>
										Pause
									</button>
									<button
										className="btn"
										type="button"
										disabled={!w.controls.can_resume || waveMut.isPending}
										onClick={() =>
											waveMut.mutate({ waveId: w.wave_id, action: "resume" })
										}
									>
										Resume
									</button>
									<button
										className="btn"
										type="button"
										disabled={!w.controls.can_stop || waveMut.isPending}
										onClick={() =>
											waveMut.mutate({ waveId: w.wave_id, action: "stop" })
										}
									>
										Stop
									</button>
								</td>
							</tr>
						))}
						{(wData?.waves ?? []).length === 0 ? (
							<tr>
								<td colSpan={5}>No waves planned yet.</td>
							</tr>
						) : null}
					</tbody>
				</table>
			</section>

			<section className="panel">
				<h2>Per-VM Dashboard</h2>
				<table>
					<thead>
						<tr>
							<th>VM</th>
							<th>Wave</th>
							<th>Migration</th>
							<th>Monitoring</th>
							<th>Readiness</th>
							<th>Engine Stage</th>
							<th>Refs (Diag / Ready / Rec)</th>
							<th>Retry</th>
						</tr>
					</thead>
					<tbody>
						{(vData?.vms ?? []).map((vm) => (
							<tr key={vm.source_vm_id}>
								<td>
									<strong>{vm.source_vm_id}</strong>
									{vm.membership_status === "LOCKED_COMPLETED" ? (
										<span className="chip plain"> LOCKED</span>
									) : null}
								</td>
								<td>{vm.wave_name || "—"}</td>
								<td>{vm.migration_status}</td>
								<td>{vm.monitoring_status}</td>
								<td>{vm.readiness}</td>
								<td>{vm.current_engine_stage || "—"}</td>
								<td>
									{shortHash(vm.last_diagnosis_ref)} /{" "}
									{shortHash(vm.readiness_report_ref)} /{" "}
									{shortHash(vm.recovery_outcome_ref)}
								</td>
								<td>
									<button
										className="btn"
										type="button"
										disabled={!vm.can_retry}
										title={
											vm.can_retry
												? "Approve & execute controlled retry ACTION"
												: "Retry unavailable in current VM/wave state"
										}
									>
										Retry
									</button>
								</td>
							</tr>
						))}
					</tbody>
				</table>
			</section>

			<section className="panel">
				<h2>
					Exception Inbox (Open: {eData?.open_count ?? 0} · Routed:{" "}
					{eData?.routed_count ?? 0})
				</h2>
				<table>
					<thead>
						<tr>
							<th>VM</th>
							<th>Failed Check / Stage</th>
							<th>Responsible Agent</th>
							<th>Status</th>
							<th>Evidence</th>
							<th>Action</th>
						</tr>
					</thead>
					<tbody>
						{(eData?.exceptions ?? []).map((ex) => (
							<tr key={ex.id}>
								<td>{ex.source_vm_id || "project"}</td>
								<td>
									<strong>{ex.check_or_stage}</strong>
									{ex.summary ? <div>{ex.summary}</div> : null}
								</td>
								<td>{ex.responsible_stage}</td>
								<td>
									<span className="chip plain">{ex.status}</span>
								</td>
								<td>{ex.evidence_refs.length} ref(s)</td>
								<td>
									<button
										className="btn"
										type="button"
										disabled={ex.status !== "OPEN" || routeMut.isPending}
										onClick={() => routeMut.mutate(ex.id)}
									>
										Route
									</button>
								</td>
							</tr>
						))}
						{(eData?.exceptions ?? []).length === 0 ? (
							<tr>
								<td colSpan={6}>No open exceptions or failures.</td>
							</tr>
						) : null}
					</tbody>
				</table>
			</section>
		</StageChrome>
	);
}
