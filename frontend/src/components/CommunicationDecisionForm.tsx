import { useState } from "react";
import { answerDecision, ApiError } from "../lib/api";
import type { SessionHeaders } from "../lib/api";
import {
	buildCommunicationAnswer,
	type CommunicationFlowInput,
	communicationAnswerError,
	emptyCommunicationFlow,
} from "../lib/communication";

export function CommunicationDecisionForm({
	session,
	projectId,
	decisionId,
	stageVersion,
	sourceVmIds,
	disabled,
	onAnswered,
}: {
	session: SessionHeaders;
	projectId: string;
	decisionId: string;
	stageVersion: number;
	sourceVmIds: string[];
	disabled?: boolean;
	onAnswered: () => Promise<void>;
}) {
	const [flows, setFlows] = useState<CommunicationFlowInput[]>([
		emptyCommunicationFlow(sourceVmIds[0] || "", sourceVmIds[1] || ""),
	]);
	const [confirmNone, setConfirmNone] = useState(false);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const validationError = communicationAnswerError(flows, confirmNone);

	const update = (
		index: number,
		field: keyof CommunicationFlowInput,
		value: string,
	) => {
		setFlows((rows) =>
			rows.map((row, i) => (i === index ? { ...row, [field]: value } : row)),
		);
	};

	const submit = async () => {
		if (validationError) {
			setError(validationError);
			return;
		}
		setBusy(true);
		setError(null);
		try {
			await answerDecision(session, projectId, decisionId, {
				expected_stage_version: stageVersion,
				answer: buildCommunicationAnswer(flows, confirmNone),
				comment: confirmNone
					? "confirmed no communication"
					: "communication flows",
			});
			await onAnswered();
		} catch (err) {
			setError(
				err instanceof ApiError
					? err.message
					: err instanceof Error
						? err.message
						: "decision answer failed",
			);
		} finally {
			setBusy(false);
		}
	};

	return (
		<div style={{ marginTop: 8, width: "100%" }}>
			<p className="muted" style={{ margin: "0 0 8px" }}>
				Supply the communication flows between the selected VMs, or confirm that
				there is no communication.
			</p>
			<datalist id={`communication-vms-${decisionId}`}>
				{sourceVmIds.map((id) => (
					<option key={id} value={id} />
				))}
			</datalist>
			{flows.map((flow, index) => (
				<div
					key={index}
					className="row"
					style={{ gap: 6, marginBottom: 6, flexWrap: "wrap" }}
				>
					<input
						className="field"
						aria-label={`Flow ${index + 1} from VM`}
						placeholder="From VM"
						list={`communication-vms-${decisionId}`}
						value={flow.from}
						disabled={confirmNone || busy}
						onChange={(e) => update(index, "from", e.target.value)}
					/>
					<input
						className="field"
						aria-label={`Flow ${index + 1} to VM`}
						placeholder="To VM"
						list={`communication-vms-${decisionId}`}
						value={flow.to}
						disabled={confirmNone || busy}
						onChange={(e) => update(index, "to", e.target.value)}
					/>
					<select
						className="field"
						aria-label={`Flow ${index + 1} protocol`}
						value={flow.protocol}
						disabled={confirmNone || busy}
						onChange={(e) => update(index, "protocol", e.target.value)}
					>
						<option value="tcp">tcp</option>
						<option value="udp">udp</option>
						<option value="icmp">icmp</option>
					</select>
					<input
						className="field"
						aria-label={`Flow ${index + 1} port`}
						placeholder="Port"
						inputMode="numeric"
						value={flow.port}
						disabled={confirmNone || busy}
						onChange={(e) => update(index, "port", e.target.value)}
					/>
					<input
						className="field"
						aria-label={`Flow ${index + 1} purpose`}
						placeholder="Purpose"
						value={flow.purpose}
						disabled={confirmNone || busy}
						onChange={(e) => update(index, "purpose", e.target.value)}
					/>
					{flows.length > 1 ? (
						<button
							className="btn"
							type="button"
							disabled={confirmNone || busy}
							onClick={() =>
								setFlows((rows) => rows.filter((_, i) => i !== index))
							}
						>
							Remove flow
						</button>
					) : null}
				</div>
			))}
			<div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
				<button
					className="btn"
					type="button"
					disabled={confirmNone || busy}
					onClick={() =>
						setFlows((rows) => [
							...rows,
							emptyCommunicationFlow(sourceVmIds[0] || "", sourceVmIds[1] || ""),
						])
					}
				>
					Add flow
				</button>
			</div>
			<label
				style={{ display: "flex", gap: 8, marginTop: 8, alignItems: "center" }}
			>
				<input
					type="checkbox"
					checked={confirmNone}
					disabled={busy}
					onChange={(e) => setConfirmNone(e.target.checked)}
				/>
				Confirm no communication between the selected VMs
			</label>
			<button
				className="btn primary"
				type="button"
				style={{ marginTop: 8 }}
				disabled={disabled || busy || Boolean(validationError)}
				onClick={() => void submit()}
			>
				{busy ? "Submitting…" : "Submit communication answer"}
			</button>
			{validationError && !confirmNone && flows.some((f) => f.port.trim()) ? (
				<div className="muted" style={{ marginTop: 6 }}>
					{validationError}
				</div>
			) : null}
			{error ? (
				<div className="error" style={{ marginTop: 6 }}>
					{error}
				</div>
			) : null}
		</div>
	);
}
