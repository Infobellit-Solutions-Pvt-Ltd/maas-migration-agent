import { describe, expect, test } from "bun:test";
import { buildProfileMappingFactsPayload } from "../components/stages/ProfileMappingPage";
import {
	STAGES,
	profileMappingHandoffReady,
	shortHash,
	stageByPath,
	stageByType,
	stagePageOpenable,
	stageResultAvailable,
} from "./stages";

describe("stage map", () => {
	test("covers the five orchestration stages in order", () => {
		expect(STAGES.map((s) => s.path)).toEqual([
			"discovery",
			"source_design",
			"profile_mapping",
			"target_design",
			"migration_execution",
		]);
	});

	test("resolves type and path aliases used by the API", () => {
		expect(stageByType("TARGET_DESIGN").path).toBe("target_design");
		expect(stageByPath("migration_execution")?.type).toBe(
			"MIGRATION_EXECUTION",
		);
	});

	test("shortHash keeps a readable pin", () => {
		expect(shortHash("abcdef0123456789ffff")).toBe("abcdef01…89ffff");
	});

	test("stageResultAvailable ignores READY after upstream completion", () => {
		expect(
			stageResultAvailable({
				state: "READY",
				current_execution_id: null,
			}),
		).toBe(false);
		expect(
			stageResultAvailable({
				state: "READY",
				current_execution_id: "stale-exec",
			}),
		).toBe(false);
		expect(
			stageResultAvailable({
				state: "COMPLETED",
				current_execution_id: "exec-1",
			}),
		).toBe(true);
		expect(
			stageResultAvailable({
				state: "READY",
				accepted_output_artifact_id: "art-1",
			}),
		).toBe(true);
		expect(
			stageResultAvailable({
				state: "BLOCKED_ESCALATION",
				current_execution_id: "exec-2",
			}),
		).toBe(true);
		expect(
			stageResultAvailable({
				state: "AWAITING_INPUT",
				current_execution_id: "exec-3",
			}),
		).toBe(true);
	});

	test("PM page openable on AWAITING_INPUT", () => {
		expect(
			stagePageOpenable("profile_mapping", [
				{
					path: "profile_mapping",
					state: "AWAITING_INPUT",
					current_execution_id: "pm-exec",
				},
			]),
		).toBe(true);
	});

	test("TD result page only after output; closed for READY and AWAITING_INPUT", () => {
		const noPm = [
			{ path: "profile_mapping", state: "AWAITING_INPUT", current_execution_id: "pm" },
			{ path: "target_design", state: "READY", current_execution_id: null },
		];
		expect(profileMappingHandoffReady(noPm)).toBe(false);
		expect(stagePageOpenable("target_design", noPm)).toBe(false);

		const readyOnly = [
			{
				path: "profile_mapping",
				state: "COMPLETED",
				accepted_output_artifact_id: "pm-out",
			},
			{ path: "target_design", state: "READY", current_execution_id: null },
		];
		expect(profileMappingHandoffReady(readyOnly)).toBe(true);
		expect(stagePageOpenable("target_design", readyOnly)).toBe(false);

		const needsInput = [
			{
				path: "profile_mapping",
				state: "COMPLETED",
				accepted_output_artifact_id: "pm-out",
			},
			{
				path: "target_design",
				state: "AWAITING_INPUT",
				current_execution_id: "td-exec",
			},
		];
		expect(stagePageOpenable("target_design", needsInput)).toBe(false);

		const afterOutput = [
			{
				path: "profile_mapping",
				state: "COMPLETED",
				accepted_output_artifact_id: "pm-out",
			},
			{
				path: "target_design",
				state: "AWAITING_APPROVAL",
				current_execution_id: "td-exec",
			},
		];
		expect(stagePageOpenable("target_design", afterOutput)).toBe(true);
	});
});

describe("buildProfileMappingFactsPayload", () => {
	test("requires boot_disk_id for every blocked VM", () => {
		expect(() =>
			buildProfileMappingFactsPayload([
				{
					resource_id: "111",
					label: "vm-a",
					disks: [{ id: "d1", label: "d1" }],
					boot_disk_id: "",
					boot_mode: "",
					intent: "balanced",
					needs_boot: true,
				},
			]),
		).toThrow(/boot_disk_id required/);
	});

	test("builds facts + choices when disks are picked", () => {
		expect(
			buildProfileMappingFactsPayload([
				{
					resource_id: "111",
					label: "vm-a",
					disks: [{ id: "d1", label: "d1" }],
					boot_disk_id: "d1",
					boot_mode: "bios",
					intent: "balanced",
					needs_boot: true,
				},
			]),
		).toEqual({
			facts: [
				{
					resource_kind: "vm",
					resource_id: "111",
					boot_disk_id: "d1",
					boot_mode: "bios",
				},
			],
			choices: [{ resource_id: "111", intent: "balanced" }],
		});
	});
});
