export type AgentStagePath =
	| "discovery"
	| "source_design"
	| "profile_mapping"
	| "target_design";

export type StageDef = {
	type: string;
	path: AgentStagePath | "migration_execution";
	name: string;
	short: string;
	agent: string;
	output: string;
	brief: string;
	agentsApi: boolean;
};

export const AGENT_STAGE_PATHS: AgentStagePath[] = [
	"discovery",
	"source_design",
	"profile_mapping",
	"target_design",
];

export const STAGES: StageDef[] = [
	{
		type: "DISCOVERY",
		path: "discovery",
		name: "Discovery",
		short: "Discover",
		agent: "discovery-agent",
		output: "discovery-output.v1",
		brief:
			"Read Classic inventory for both VMs (LIVE SoftLayer or IMPORT file) and pin the discovery artifact.",
		agentsApi: true,
	},
	{
		type: "SOURCE_DESIGN",
		path: "source_design",
		name: "Source Design",
		short: "Source",
		agent: "source-design-agent",
		output: "source-design-output.v1",
		brief: "Build topology from the Discovery pin; overlay corrections if needed.",
		agentsApi: true,
	},
	{
		type: "PROFILE_MAPPING",
		path: "profile_mapping",
		name: "Profile Mapping",
		short: "Profiles",
		agent: "profile-mapping-agent",
		output: "profile-mapping-output.v1",
		brief: "Score readiness and map each VM to a VPC profile.",
		agentsApi: true,
	},
	{
		type: "TARGET_DESIGN",
		path: "target_design",
		name: "Target Design",
		short: "Target",
		agent: "target-design-agent",
		output: "target-design-output.v1",
		brief: "Propose VPC, subnet, SG policy, and two VSI shapes.",
		agentsApi: true,
	},
	{
		type: "MIGRATION_EXECUTION",
		path: "migration_execution",
		name: "Migration Execution",
		short: "Mig. Exec",
		agent: "migration-execution-agent",
		output: "migration-execution-output.v1",
		brief:
			"Wave dashboard, per-VM status, exception inbox, and pause / stop / resume / retry controls.",
		agentsApi: true,
	},
];

export function stageByType(type?: string) {
	return STAGES.find((s) => s.type === type) ?? STAGES[0];
}

export function stageByPath(path: string) {
	return STAGES.find((s) => s.path === path);
}

export function formatTime(iso?: string | null) {
	if (!iso) return "—";
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return iso;
	return d.toLocaleTimeString([], {
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
	});
}

export function shortHash(value?: string | null) {
	if (!value) return "—";
	if (value.length <= 16) return value;
	return `${value.slice(0, 8)}…${value.slice(-6)}`;
}

export function stageRoute(path: AgentStagePath | "migration_execution") {
	switch (path) {
		case "discovery":
			return "/stages/discovery";
		case "source_design":
			return "/stages/source-design";
		case "profile_mapping":
			return "/stages/profile-mapping";
		case "target_design":
			return "/stages/target-design";
		case "migration_execution":
			return "/stages/migration-execution";
	}
}

/** Result pages open only when that stage itself has an output — not when READY after upstream. */
export function stageResultAvailable(stage?: {
	state?: string;
	current_execution_id?: string | null;
	accepted_output_artifact_id?: string | null;
} | null): boolean {
	if (!stage) return false;
	if (stage.accepted_output_artifact_id) return true;
	if (!stage.current_execution_id) return false;
	const state = stage.state || "";
	return (
		state === "COMPLETED" ||
		state === "AWAITING_APPROVAL" ||
		state === "AWAITING_INPUT" ||
		state === "FAILED" ||
		state === "VALIDATION_FAILED" ||
		state === "BLOCKED_ESCALATION"
	);
}

/** Target Design must not start until Profile Mapping accepted an output (active handoff). */
export function profileMappingHandoffReady(
	stages: Array<{
		path?: string;
		stage?: string;
		state?: string;
		accepted_output_artifact_id?: string | null;
	}>,
	handoffs?: Array<{
		from_stage?: string;
		to_stage?: string;
		status?: string;
	}>,
): boolean {
	const pm = stages.find(
		(s) => s.path === "profile_mapping" || s.stage === "PROFILE_MAPPING",
	);
	if (pm?.accepted_output_artifact_id) return true;
	if (pm?.state === "COMPLETED") return true;
	return (handoffs || []).some(
		(h) =>
			h.from_stage === "PROFILE_MAPPING" &&
			h.to_stage === "TARGET_DESIGN" &&
			(h.status === "ACTIVE" || h.status === "active"),
	);
}

/** True when Target Design has produced an output pin (not merely AWAITING_INPUT). */
export function stageHasProducedOutput(stage?: {
	state?: string;
	current_execution_id?: string | null;
	accepted_output_artifact_id?: string | null;
} | null): boolean {
	if (!stage) return false;
	if (stage.accepted_output_artifact_id) return true;
	if (!stage.current_execution_id) return false;
	const state = stage.state || "";
	return state === "COMPLETED" || state === "AWAITING_APPROVAL";
}

/** Whether the stage result page may be opened from orchestration. */
export function stagePageOpenable(
	path: AgentStagePath | "migration_execution",
	stages: Array<{
		path?: string;
		stage?: string;
		state?: string;
		current_execution_id?: string | null;
		accepted_output_artifact_id?: string | null;
	}>,
	handoffs?: Array<{
		from_stage?: string;
		to_stage?: string;
		status?: string;
	}>,
): boolean {
	if (path === "migration_execution") return true;
	const stage = stages.find((s) => s.path === path);
	if (path === "target_design") {
		if (!profileMappingHandoffReady(stages, handoffs)) return false;
		// TD result page only after an output exists — not READY / AWAITING_INPUT.
		return stageHasProducedOutput(stage);
	}
	return stageResultAvailable(stage);
}
