import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import {
	type AgentStagePath,
	stagePageOpenable,
	stageRoute,
} from "../../lib/stages";
import { useConsole } from "../../lib/useConsole";

const RAIL: Array<{
	label: string;
	path: AgentStagePath | "migration_execution";
}> = [
	{ label: "Discovery", path: "discovery" },
	{ label: "Source Design", path: "source_design" },
	{ label: "Profile Mapping", path: "profile_mapping" },
	{ label: "Target Design", path: "target_design" },
	{ label: "Migration Execution", path: "migration_execution" },
];

export function StageChrome({
	active,
	mark,
	title,
	subtitle,
	actions,
	children,
}: {
	active: (typeof RAIL)[number]["label"];
	mark: string;
	title: string;
	subtitle: string;
	actions?: ReactNode;
	children: ReactNode;
}) {
	const c = useConsole();
	const projectId = c.project?.id;

	return (
		<div className="stage-page">
			<div className="banner">
				<span>
					{title} · live agents API · <Link to="/">Orchestration</Link>
				</span>
			</div>
			<header className="mast">
				<div className="brand">
					<div className="mark">{mark}</div>
					<div>
						<h1>{title}</h1>
						<div className="meta">{subtitle}</div>
					</div>
				</div>
				<div className="row">{actions}</div>
			</header>
			<div className="stage-rail">
				{RAIL.map((r) => {
					const stage = r.path
						? c.stages.find((s) => s.path === r.path)
						: undefined;
					const open = r.path
						? stagePageOpenable(r.path, c.stages, c.handoffs)
						: false;
					const on = r.label === active;
					if (!r.path) {
						return (
							<span key={r.label} className={on ? "on" : undefined}>
								{r.label}
							</span>
						);
					}
					if (!open || !projectId) {
						return (
							<span
								key={r.label}
								className={on ? "on" : undefined}
								style={{ opacity: on ? 1 : 0.4 }}
								title="Run this stage first"
							>
								{r.label}
							</span>
						);
					}
					return (
						<span key={r.label} className={on ? "on" : undefined}>
							<Link
								to={stageRoute(r.path)}
								search={{
									project: projectId,
									execution: stage?.current_execution_id || undefined,
								}}
								style={{ color: "inherit", textDecoration: "none" }}
							>
								{r.label}
							</Link>
						</span>
					);
				})}
			</div>
			{children}
		</div>
	);
}
