import { createFileRoute } from "@tanstack/react-router";
import { TargetDesignPage } from "../../components/stages/TargetDesignPage";
import type { StageSearch } from "../../lib/stageNav";

export const Route = createFileRoute("/stages/target-design")({
	validateSearch: (search: Record<string, unknown>): StageSearch => ({
		project: typeof search.project === "string" ? search.project : undefined,
		execution:
			typeof search.execution === "string" ? search.execution : undefined,
	}),
	component: TargetDesignRoute,
});

function TargetDesignRoute() {
	const search = Route.useSearch();
	return <TargetDesignPage search={search} />;
}
