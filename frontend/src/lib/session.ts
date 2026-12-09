const STORAGE_KEY = "maas-console-session";

export type ConsoleSession = {
	tenantId: string;
	actorId: string;
	token?: string;
	projectId?: string;
};

export const CONSOLE_ROLES = ["PROJECT_OPERATOR", "APPROVER"] as const;

function canUseStorage() {
	return typeof window !== "undefined" && typeof localStorage !== "undefined";
}

export function newTenantSession(actorId = "local-operator"): ConsoleSession {
	return { tenantId: crypto.randomUUID(), actorId };
}

export function loadSession(): ConsoleSession {
	if (!canUseStorage()) return newTenantSession();
	const raw = localStorage.getItem(STORAGE_KEY);
	if (!raw) return newTenantSession();
	try {
		const parsed = JSON.parse(raw) as ConsoleSession;
		if (parsed.tenantId && parsed.actorId) return parsed;
	} catch {
		/* start a fresh local session */
	}
	return newTenantSession();
}

export function saveSession(session: ConsoleSession) {
	if (!canUseStorage()) return;
	localStorage.setItem(STORAGE_KEY, JSON.stringify(session));
}

export function clearProject(session: ConsoleSession): ConsoleSession {
	const next = newTenantSession(session.actorId);
	saveSession(next);
	return next;
}

/** Drop a rejected JWT so the console remints without losing tenant/project. */
export function clearToken(session: ConsoleSession): ConsoleSession {
	const next = { ...session, token: undefined };
	saveSession(next);
	return next;
}
