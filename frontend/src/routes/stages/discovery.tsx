import { createFileRoute } from "@tanstack/react-router";
import { DiscoveryInventoryPage } from "../../components/stages/DiscoveryInventoryPage";
import type { StageSearch } from "../../lib/stageNav";

export const Route = createFileRoute("/stages/discovery")({
	validateSearch: (search: Record<string, unknown>): StageSearch => ({
		project: typeof search.project === "string" ? search.project : undefined,
		execution:
			typeof search.execution === "string" ? search.execution : undefined,
	}),
	component: DiscoveryRoute,
});

function DiscoveryRoute() {
	const search = Route.useSearch();
	return <DiscoveryInventoryPage search={search} />;
}
