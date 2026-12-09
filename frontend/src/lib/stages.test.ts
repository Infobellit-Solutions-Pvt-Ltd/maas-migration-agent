import { describe, expect, test } from "bun:test";
import { STAGES, shortHash, stageByPath, stageByType } from "./stages";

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
});
