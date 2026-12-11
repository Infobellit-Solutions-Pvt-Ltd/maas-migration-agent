import { createRootRoute, Link, Outlet } from "@tanstack/react-router";
import { AppQueryProvider } from "../lib/query";
import { ConsoleProvider } from "../lib/useConsole";

export const Route = createRootRoute({
	component: RootComponent,
	notFoundComponent: NotFoundPage,
});

function NotFoundPage() {
	return (
		<div className="card" style={{ margin: 20 }}>
			<h2 className="panel-title">That page is not in this console</h2>
			<p className="muted">
				Return to the <Link to="/">Orchestration</Link> console.
			</p>
		</div>
	);
}

function RootComponent() {
	return (
		<AppQueryProvider>
			<ConsoleProvider>
				<Outlet />
			</ConsoleProvider>
		</AppQueryProvider>
	);
}
