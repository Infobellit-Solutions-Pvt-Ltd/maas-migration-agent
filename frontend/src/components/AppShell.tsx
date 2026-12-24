import type { ReactNode } from "react";
import { agentsApiUrl } from "../lib/api";
import { pathLabel } from "../lib/session";
import { useConsole } from "../lib/useConsole";

export function AppShell({ children }: { children: ReactNode }) {
	const consoleState = useConsole();
	const project = consoleState.project;

	return (
		<div>
			<div className="banner">
				<span>
					Main Orchestrator · Discovery→Target Design · {agentsApiUrl()}
				</span>
				<span>JWT</span>
			</div>
			<header className="mast">
				<div className="brand">
					<div className="mark">MS</div>
					<div>
						<h1>{project?.name || "Guided pipeline console"}</h1>
						<div className="meta">
							{project
								? `${project.tenant_id} · ${pathLabel(project.platform)} · ${project.execution_mode} · ${project.collection} · ${project.status}`
								: "Choose Classic to VPC or VMware to Hyper-V to run Discovery through Target Design."}
						</div>
					</div>
				</div>
				<div className="row">
					<div className="row">
						{project ? (
							<>
								<span className="chip plain">
									{pathLabel(project.platform)}
								</span>
								<span className="chip plain">{project.execution_mode}</span>
								<span className="chip plain">{project.collection}</span>
								<span
									className={`chip ${
										project.status === "FAILED" ||
										project.status === "BLOCKED_ESCALATION"
											? "bad"
											: project.status === "CREATED"
												? "plain"
												: "warn"
									}`}
								>
									{project.status}
								</span>
								<span className="chip orch">Orchestration</span>
							</>
						) : (
							<span className="chip plain">Draft</span>
						)}
					</div>
					<button
						className="btn"
						type="button"
						onClick={() => void consoleState.refresh()}
					>
						Refresh
					</button>
					<button
						className="btn"
						type="button"
						onClick={() => consoleState.newProject()}
					>
						New project
					</button>
				</div>
			</header>
			{consoleState.error ? (
				<div className="error-banner" role="alert">
					{consoleState.error}
				</div>
			) : null}
			<div className="shell">
				<div className="workspace">{children}</div>
			</div>
		</div>
	);
}
