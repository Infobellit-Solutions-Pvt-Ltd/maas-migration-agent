import type { ConsoleSession } from "./session";

export type StageSearch = {
	project?: string;
	execution?: string;
};

export function resolveStageContext(
	session: ConsoleSession,
	search: StageSearch,
) {
	const projectId = search.project || session.projectId || "";
	const executionId = search.execution || "";
	return { projectId, executionId };
}
