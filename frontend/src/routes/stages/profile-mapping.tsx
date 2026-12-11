import { createFileRoute } from "@tanstack/react-router";
import { ProfileMappingPage } from "../../components/stages/ProfileMappingPage";
import type { StageSearch } from "../../lib/stageNav";

export const Route = createFileRoute("/stages/profile-mapping")({
	validateSearch: (search: Record<string, unknown>): StageSearch => ({
		project: typeof search.project === "string" ? search.project : undefined,
		execution:
			typeof search.execution === "string" ? search.execution : undefined,
	}),
	component: ProfileMappingRoute,
});

function ProfileMappingRoute() {
	const search = Route.useSearch();
	return <ProfileMappingPage search={search} />;
}
