import { afterEach, describe, expect, test } from "bun:test";
import { ApiError, apiFetch } from "./api";

const originalFetch = globalThis.fetch;

afterEach(() => {
	globalThis.fetch = originalFetch;
});

describe("orchestrator client", () => {
	test("sends JWT Authorization and JSON body", async () => {
		const calls: RequestInit[] = [];
		globalThis.fetch = (async (_url, init) => {
			calls.push(init ?? {});
			return new Response(JSON.stringify({ id: "p1" }), {
				status: 201,
				headers: { "Content-Type": "application/json" },
			});
		}) as typeof fetch;

		const body = await apiFetch<{ id: string }>(
			{
				tenantId: "11111111-1111-1111-1111-111111111111",
				actorId: "op",
				token: "local-operator-token",
			},
			"/v1/projects",
			{ method: "POST", body: JSON.stringify({ name: "demo" }) },
		);
		expect(body.id).toBe("p1");
		const headers = new Headers(calls[0].headers);
		expect(headers.get("Authorization")).toBe("Bearer local-operator-token");
		expect(headers.get("Content-Type")).toBe("application/json");
	});

	test("surfaces conflict details", async () => {
		globalThis.fetch = (async () =>
			new Response(
				JSON.stringify({
					message: "tenant already has a project",
					code: "conflict",
					details: [{ field: "tenant_id", issue: "one project per tenant" }],
				}),
				{ status: 409, headers: { "Content-Type": "application/json" } },
			)) as typeof fetch;

		try {
			await apiFetch(
				{
					tenantId: "11111111-1111-1111-1111-111111111111",
					actorId: "op",
					token: "local-operator-token",
				},
				"/v1/projects",
				{ method: "POST", body: "{}" },
			);
			throw new Error("expected conflict");
		} catch (err) {
			expect(err).toBeInstanceOf(ApiError);
			const apiErr = err as ApiError;
			expect(apiErr.status).toBe(409);
			expect(apiErr.issue("tenant_id")).toBe("one project per tenant");
		}
	});
});
