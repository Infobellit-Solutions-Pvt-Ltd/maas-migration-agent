export type CommunicationFlowInput = {
	from: string;
	to: string;
	protocol: string;
	port: string;
	purpose: string;
};

export type CommunicationAnswer =
	| {
			communication_inputs: Array<{
				from: string;
				to: string;
				protocol: string;
				port: number;
				purpose: string;
			}>;
	  }
	| { no_communication_confirmed: true };

export function emptyCommunicationFlow(
	from = "",
	to = "",
): CommunicationFlowInput {
	return { from, to, protocol: "tcp", port: "", purpose: "" };
}

export function flowIsBlank(flow: CommunicationFlowInput) {
	return (
		!flow.from.trim() &&
		!flow.to.trim() &&
		!flow.port.trim() &&
		!flow.purpose.trim()
	);
}

export function flowIsComplete(flow: CommunicationFlowInput) {
	const port = Number(flow.port);
	return (
		flow.from.trim() !== "" &&
		flow.to.trim() !== "" &&
		flow.protocol.trim() !== "" &&
		flow.port.trim() !== "" &&
		Number.isInteger(port) &&
		port > 0 &&
		port <= 65535
	);
}

export function communicationAnswerError(
	flows: CommunicationFlowInput[],
	confirmNone: boolean,
): string | null {
	if (confirmNone) return null;
	const entered = flows.filter((flow) => !flowIsBlank(flow));
	if (entered.length === 0) {
		return "Add at least one complete flow, or confirm that there is no communication.";
	}
	if (entered.some((flow) => !flowIsComplete(flow))) {
		return "Each flow needs a source VM, destination VM, protocol, and a port from 1 to 65535.";
	}
	return null;
}

export function buildCommunicationAnswer(
	flows: CommunicationFlowInput[],
	confirmNone: boolean,
): CommunicationAnswer {
	const error = communicationAnswerError(flows, confirmNone);
	if (error) throw new Error(error);
	if (confirmNone) return { no_communication_confirmed: true };
	return {
		communication_inputs: flows
			.filter((flow) => !flowIsBlank(flow))
			.map((flow) => ({
				from: flow.from.trim(),
				to: flow.to.trim(),
				protocol: flow.protocol.trim().toLowerCase(),
				port: Number(flow.port),
				purpose: flow.purpose.trim(),
			})),
	};
}

export function isDiscoveryCommunicationDecision(decision: {
	code: string;
	kind: string;
}) {
	return (
		decision.code === "communication_missing" &&
		decision.kind.toUpperCase() === "MISSING_INFO"
	);
}
