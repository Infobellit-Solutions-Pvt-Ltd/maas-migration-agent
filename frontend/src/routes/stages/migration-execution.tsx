import { createFileRoute } from "@tanstack/react-router";
import { MigrationExecutionPage } from "../../components/stages/MigrationExecutionPage";
import type { StageSearch } from "../../lib/stageNav";

export const Route = createFileRoute("/stages/migration-execution")({
	validateSearch: (search: Record<string, unknown>): StageSearch => ({
		project: typeof search.project === "string" ? search.project : undefined,
		execution:
			typeof search.execution === "string" ? search.execution : undefined,
	}),
	component: MigrationExecutionRoute,
});

function MigrationExecutionRoute() {
	const search = Route.useSearch();
	return <MigrationExecutionPage search={search} />;
}
