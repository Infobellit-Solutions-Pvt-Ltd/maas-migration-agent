import { createFileRoute } from "@tanstack/react-router";
import { SourceDesignPage } from "../../components/stages/SourceDesignPage";
import type { StageSearch } from "../../lib/stageNav";

export const Route = createFileRoute("/stages/source-design")({
	validateSearch: (search: Record<string, unknown>): StageSearch => ({
		project: typeof search.project === "string" ? search.project : undefined,
		execution:
			typeof search.execution === "string" ? search.execution : undefined,
	}),
	component: SourceDesignRoute,
});

function SourceDesignRoute() {
	const search = Route.useSearch();
	return <SourceDesignPage search={search} />;
}
