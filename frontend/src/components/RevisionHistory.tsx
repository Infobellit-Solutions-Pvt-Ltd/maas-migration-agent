import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import {
	ApiError,
	compareRevisions,
	listRevisions,
	resumeProject,
	routeFailure,
	type SessionHeaders,
} from "../lib/api";
import { formatTime, stageByType, stageRoute } from "../lib/stages";

function stageLink(stage: string, projectId: string) {
	const def = stageByType(stage);
	if (!def.agentsApi || def.path === "migration_execution") {
		return <span className="mono">{stage}</span>;
	}
	return (
		<Link
			to={stageRoute(def.path)}
			search={{ project: projectId }}
			className="mono"
		>
			{stage}
		</Link>
	);
}

export function RevisionHistory({
	session,
	projectId,
	failedStage,
	failed,
}: {
	session: SessionHeaders;
	projectId: string;
	failedStage?: string;
	failed?: boolean;
}) {
	const qc = useQueryClient();
	const [from, setFrom] = useState("");
	const [to, setTo] = useState("");
	const [failureId, setFailureId] = useState("");
	const [codes, setCodes] = useState("");
	const [entities, setEntities] = useState("");
	const [message, setMessage] = useState("");
	const [notice, setNotice] = useState<string | null>(null);

	const query = useQuery({
		queryKey: ["revisions", session.tenantId, projectId],
		enabled: Boolean(projectId && session.tenantId),
		queryFn: () => listRevisions(session, projectId),
		retry: false,
	});

	const compare = useMutation({
		mutationFn: () => compareRevisions(session, projectId, from, to),
		onError: (err) =>
			setNotice(err instanceof ApiError ? err.message : String(err)),
	});

	const route = useMutation({
		mutationFn: () =>
			routeFailure(session, projectId, failureId.trim() || "latest", {
				source_stage: failedStage,
				codes: codes
					.split(/[\s,]+/)
					.map((x) => x.trim())
					.filter(Boolean),
				affected_entity_ids: entities
					.split(/[\s,]+/)
					.map((x) => x.trim())
					.filter(Boolean),
				message: message.trim(),
			}),
		onSuccess: async (r) => {
			setNotice(`Failure routed to ${r.responsible_stage}.`);
			await qc.invalidateQueries({
				queryKey: ["revisions", session.tenantId, projectId],
			});
		},
		onError: (err) =>
			setNotice(err instanceof ApiError ? err.message : String(err)),
	});

	const resume = useMutation({
		mutationFn: () => resumeProject(session, projectId),
		onSuccess: async () => {
			setNotice("Workflow resumed from the responsible stage.");
			await qc.invalidateQueries();
		},
		onError: (err) =>
			setNotice(err instanceof ApiError ? err.message : String(err)),
	});

	const revisions = query.data?.revisions || [];
	const routes = query.data?.failure_routes || [];
	const invalidated = revisions.flatMap((r) =>
		(r.approval_impacts || [])
			.filter(
				(i) => i.status === "INVALIDATED" || i.status === "REAPPROVAL_REQUIRED",
			)
			.map((i) => ({ ...i, revision: r.number, revision_id: r.revision_id })),
	);

	return (
		<section className="card" style={{ marginTop: 12 }}>
			<div className="kicker">Revisions</div>
			<h2 className="panel-title" style={{ marginTop: 6 }}>
				Plan revision history
			</h2>
			{query.error ? (
				<p className="muted">Revision history is unavailable.</p>
			) : null}
			{revisions.length === 0 ? (
				<p className="muted">No plan revisions yet.</p>
			) : (
				<div style={{ overflow: "auto" }}>
					<table className="inv">
						<thead>
							<tr>
								<th>Revision</th>
								<th>Parent</th>
								<th>Changed stage</th>
								<th>Reason</th>
								<th>Actor</th>
								<th>Changed entities</th>
								<th>Impacted stages</th>
								<th>Approval</th>
							</tr>
						</thead>
						<tbody>
							{revisions.map((r) => (
								<tr key={r.revision_id}>
									<td className="mono" title={r.revision_id}>
										{r.number}
										<div className="muted">{formatTime(r.created_at)}</div>
									</td>
									<td className="mono">
										{r.parent_revision_id
											? r.parent_revision_id.slice(0, 8)
											: "—"}
									</td>
									<td>{stageLink(r.changed_stage, projectId)}</td>
									<td>{r.reason}</td>
									<td className="mono">{r.actor || "—"}</td>
									<td className="mono">
										{(r.changed_entity_ids || []).join(", ") || "—"}
									</td>
									<td className="mono">
										{(r.impacted_stages || []).join(", ") || "—"}
									</td>
									<td className="mono">{r.approval_status || "—"}</td>
								</tr>
							))}
						</tbody>
					</table>
				</div>
			)}

			{revisions.length >= 2 ? (
				<div className="row" style={{ gap: 6, marginTop: 10, flexWrap: "wrap" }}>
					<select
						className="field"
						aria-label="Compare from revision"
						value={from}
						onChange={(e) => setFrom(e.target.value)}
					>
						<option value="">From revision</option>
						{revisions.map((r) => (
							<option key={r.revision_id} value={r.revision_id}>
								Revision {r.number}
							</option>
						))}
					</select>
					<select
						className="field"
						aria-label="Compare to revision"
						value={to}
						onChange={(e) => setTo(e.target.value)}
					>
						<option value="">To revision</option>
						{revisions.map((r) => (
							<option key={r.revision_id} value={r.revision_id}>
								Revision {r.number}
							</option>
						))}
					</select>
					<button
						className="btn"
						type="button"
						disabled={!from || !to || compare.isPending}
						onClick={() => void compare.mutateAsync()}
					>
						Compare revisions
					</button>
				</div>
			) : null}
			{compare.data ? (
				<div className="mono" style={{ marginTop: 8 }}>
					Changed stages: {(compare.data.changed_stages || []).join(", ") || "—"}
					<br />
					Changed entities:{" "}
					{(compare.data.changed_entities || []).join(", ") || "—"}
					<br />
					Impacted stages:{" "}
					{(compare.data.impacted_stages || []).join(", ") || "—"}
					<br />
					Invalidated approvals:{" "}
					{(compare.data.invalidated_approval_stages || []).join(", ") || "—"}
				</div>
			) : null}

			<h3>Invalidated approvals</h3>
			{invalidated.length === 0 ? (
				<p className="muted">No approvals have been invalidated.</p>
			) : (
				<ul>
					{invalidated.map((i, idx) => (
						<li key={`${i.revision_id}-${i.stage}-${idx}`}>
							{stageLink(i.stage, projectId)} · {i.status} · revision{" "}
							{i.revision}
							{i.status === "REAPPROVAL_REQUIRED"
								? " · awaiting reapproval"
								: ""}
						</li>
					))}
				</ul>
			)}

			<h3>Failed-check routing</h3>
			{routes.length === 0 ? (
				<p className="muted">No failed checks have been routed.</p>
			) : (
				<ul>
					{routes.map((r) => (
						<li key={r.id}>
							Failure <span className="mono">{r.failure_id}</span>
							{r.source_stage ? ` from ${r.source_stage}` : ""} → responsible{" "}
							{stageLink(r.responsible_stage, projectId)}
							<div className="mono">
								Affected: {(r.affected_entity_ids || []).join(", ") || "—"}
								{r.finding_category ? ` · ${r.finding_category}` : ""}
							</div>
							<div>{r.required_correction}</div>
							{r.human_input_required ? (
								<div className="muted">Human input required</div>
							) : null}
							{r.escalate ? <div className="err">Engineering escalation</div> : null}
						</li>
					))}
				</ul>
			)}

			{failed || routes.length > 0 ? (
				<div style={{ marginTop: 8 }}>
					{failed ? (
						<div className="row" style={{ gap: 6, flexWrap: "wrap" }}>
							<input
								className="field"
								aria-label="Failure ID"
								placeholder="Failure ID"
								value={failureId}
								onChange={(e) => setFailureId(e.target.value)}
							/>
							<input
								className="field"
								aria-label="Failure codes"
								placeholder="Failure codes"
								value={codes}
								onChange={(e) => setCodes(e.target.value)}
							/>
							<input
								className="field"
								aria-label="Affected entities"
								placeholder="Affected entity IDs"
								value={entities}
								onChange={(e) => setEntities(e.target.value)}
							/>
							<input
								className="field"
								aria-label="Failure message"
								placeholder="Failure message"
								value={message}
								onChange={(e) => setMessage(e.target.value)}
							/>
							<button
								className="btn"
								type="button"
								disabled={route.isPending}
								onClick={() => void route.mutateAsync()}
							>
								Route failed check
							</button>
						</div>
					) : null}
					<button
						className="btn primary"
						type="button"
						style={{ marginTop: 8 }}
						disabled={resume.isPending}
						onClick={() => void resume.mutateAsync()}
					>
						Resume from responsible stage
					</button>
				</div>
			) : null}
			{notice ? <p className="mono">{notice}</p> : null}
		</section>
	);
}
