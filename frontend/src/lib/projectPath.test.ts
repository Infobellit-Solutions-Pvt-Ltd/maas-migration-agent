import { afterEach, describe, expect, test } from "bun:test";
import { createProject, importInventoryFile, importRVTools } from "./api";

const originalFetch = globalThis.fetch;

afterEach(() => {
	globalThis.fetch = originalFetch;
});

describe("project path APIs", () => {
	test("creates a VMware project with platform and optional VM names", async () => {
		const calls: Array<{ url: string; body: string }> = [];
		globalThis.fetch = (async (url, init) => {
			calls.push({ url: String(url), body: String(init?.body || "") });
			return new Response(JSON.stringify({ project_id: "p-vmware" }), {
				status: 201,
				headers: { "Content-Type": "application/json" },
			});
		}) as typeof fetch;

		const created = await createProject(
			{ tenantId: "t1", userId: "u1", token: "tok" },
			{
				name: "vmware",
				execution_mode: "GUIDED",
				account_ref: "vc-lab",
				account_id: 0,
				source_vm_ids: [],
				collection_preference: "IMPORT",
				platform: "vmware",
			},
		);
		expect(created.project_id).toBe("p-vmware");
		expect(JSON.parse(calls[0].body)).toMatchObject({
			platform: "vmware",
			source_vm_ids: [],
			collection_preference: "IMPORT",
		});
	});

	test("uploads Classic files and RVTools workbooks to different endpoints", async () => {
		const urls: string[] = [];
		globalThis.fetch = (async (url) => {
			urls.push(String(url));
			return new Response(
				JSON.stringify({
					import_artifact_id: "a1",
					workbook_artifact_id: "a1",
					input_artifact_version: 2,
					stage_state: "READY",
					state_version: 2,
				}),
				{ status: 201, headers: { "Content-Type": "application/json" } },
			);
		}) as typeof fetch;

		const session = { tenantId: "t1", userId: "u1", token: "tok" };
		await importInventoryFile(
			session,
			"p1",
			new File(["{}"], "inventory.json"),
			{ account_id: 999001 },
		);
		await importRVTools(session, "p1", new File(["xlsx"], "export.xlsx"));
		expect(urls[0]).toContain("/stages/discovery/import-file");
		expect(urls[1]).toContain("/discovery/rvtools");
	});
});
