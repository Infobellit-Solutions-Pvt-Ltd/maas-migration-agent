import { createFileRoute } from "@tanstack/react-router";
import { AppShell } from "../components/AppShell";
import { OrchestrationView } from "../components/OrchestrationView";

export const Route = createFileRoute("/")({
	component: HomePage,
});

function HomePage() {
	return (
		<AppShell>
			<OrchestrationView />
		</AppShell>
	);
}
