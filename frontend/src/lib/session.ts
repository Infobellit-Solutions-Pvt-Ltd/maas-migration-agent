const STORAGE_KEY = "maas-agents-console-session";

export type CollectionPreference = "LIVE" | "IMPORT";
export type MigrationPath = "classic" | "vmware";

export type ConsoleSession = {
	tenantId: string;
	userId: string;
	token?: string;
	projectId?: string;
	projectName?: string;
	executionMode?: "GUIDED" | "AUTONOMOUS";
	collection?: CollectionPreference;
	accountRef?: string;
	accountId?: number;
	sourceVmIds?: string[];
	platform?: MigrationPath;
};

function canUseStorage() {
	return typeof window !== "undefined" && typeof localStorage !== "undefined";
}

export function blankSession(): ConsoleSession {
	return { tenantId: "", userId: "" };
}

export function loadSession(): ConsoleSession {
	if (!canUseStorage()) return blankSession();
	const raw = localStorage.getItem(STORAGE_KEY);
	if (!raw) return blankSession();
	try {
		const parsed = JSON.parse(raw) as ConsoleSession;
		if (parsed.tenantId && parsed.userId) {
			return {
				...parsed,
				platform: parsed.platform === "vmware" ? "vmware" : "classic",
			};
		}
	} catch {
		/* start fresh */
	}
	return blankSession();
}

export function saveSession(session: ConsoleSession) {
	if (!canUseStorage()) return;
	localStorage.setItem(STORAGE_KEY, JSON.stringify(session));
}

export function clearProject(session: ConsoleSession): ConsoleSession {
	const next: ConsoleSession = {
		tenantId: session.tenantId,
		userId: session.userId,
	};
	saveSession(next);
	return next;
}

export function pathLabel(path?: MigrationPath) {
	return path === "vmware" ? "VMware to Hyper-V" : "Classic to VPC";
}
