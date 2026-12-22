import { describe, expect, test } from "bun:test";
import {
	buildCommunicationAnswer,
	communicationAnswerError,
	emptyCommunicationFlow,
	isDiscoveryCommunicationDecision,
} from "./communication";

describe("discovery communication answer", () => {
	test("sends complete flows as communication_inputs", () => {
		const answer = buildCommunicationAnswer(
			[
				{
					from: "111",
					to: "222",
					protocol: "TCP",
					port: "8080",
					purpose: "api",
				},
				emptyCommunicationFlow(),
			],
			false,
		);
		expect(answer).toEqual({
			communication_inputs: [
				{
					from: "111",
					to: "222",
					protocol: "tcp",
					port: 8080,
					purpose: "api",
				},
			],
		});
	});

	test("confirmation sends no_communication_confirmed", () => {
		expect(buildCommunicationAnswer([emptyCommunicationFlow()], true)).toEqual({
			no_communication_confirmed: true,
		});
	});

	test("rejects missing and incomplete flows", () => {
		expect(communicationAnswerError([emptyCommunicationFlow()], false)).toContain(
			"at least one complete flow",
		);
		const incomplete = {
			from: "111",
			to: "",
			protocol: "tcp",
			port: "8080",
			purpose: "",
		};
		expect(communicationAnswerError([incomplete], false)).toContain(
			"Each flow needs",
		);
		expect(() => buildCommunicationAnswer([incomplete], false)).toThrow();
		expect(
			communicationAnswerError(
				[{ ...incomplete, to: "222", port: "70000" }],
				false,
			),
		).toContain("port");
	});

	test("recognizes the Discovery communication decision", () => {
		expect(
			isDiscoveryCommunicationDecision({
				code: "communication_missing",
				kind: "MISSING_INFO",
			}),
		).toBe(true);
		expect(
			isDiscoveryCommunicationDecision({
				code: "communication_missing",
				kind: "EXCEPTION",
			}),
		).toBe(false);
	});
});
