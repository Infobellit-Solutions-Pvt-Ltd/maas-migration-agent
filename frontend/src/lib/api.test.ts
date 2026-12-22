import { afterEach, describe, expect, test } from "bun:test";
import { ApiError, apiFetch } from "./api";

const originalFetch = globalThis.fetch;

afterEach(() => {
	globalThis.fetch = originalFetch;
});

describe("agents API client", () => {
	test("sends bearer token and console header with JSON body", async () => {
		const calls: RequestInit[] = [];
		globalThis.fetch = (async (_url, init) => {
			calls.push(init ?? {});
			return new Response(JSON.stringify({ project_id: "p1" }), {
				status: 201,
				headers: { "Content-Type": "application/json" },
			});
		}) as typeof fetch;

		const body = await apiFetch<{ project_id: string }>(
			{
				tenantId: "11111111-1111-1111-1111-111111111111",
				userId: "op-user",
				token: "test-token",
			},
			"/v1/projects",
			{ method: "POST", body: JSON.stringify({ name: "demo" }) },
		);
		expect(body.project_id).toBe("p1");
		const headers = new Headers(calls[0].headers);
		expect(headers.get("Authorization")).toBe("Bearer test-token");
		expect(headers.get("X-MaaS-API")).toBe("console");
		expect(headers.get("X-Tenant-Id")).toBeNull();
		expect(headers.get("X-User-Id")).toBeNull();
		expect(headers.get("Content-Type")).toBe("application/json");
	});

	test("surfaces agents API issue/message errors", async () => {
		globalThis.fetch = (async () =>
			new Response(
				JSON.stringify({
					message: "need name, account_ref, exactly 2 source_vm_ids",
					issue: "validation_failed",
				}),
				{ status: 400, headers: { "Content-Type": "application/json" } },
			)) as typeof fetch;

		try {
			await apiFetch(
				{ tenantId: "t1", userId: "u1" },
				"/v1/projects",
				{ method: "POST", body: "{}" },
			);
			throw new Error("expected validation failure");
		} catch (err) {
			expect(err).toBeInstanceOf(ApiError);
			const apiErr = err as ApiError;
			expect(apiErr.status).toBe(400);
			expect(apiErr.code).toBe("validation_failed");
			expect(apiErr.message).toContain("account_ref");
		}
	});
});
