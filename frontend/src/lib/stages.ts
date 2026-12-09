export type StageDef = {
	type: string;
	path: string;
	name: string;
	short: string;
	agent: string;
	output: string;
	brief: string;
};

export const STAGES: StageDef[] = [
	{
		type: "DISCOVERY",
		path: "discovery",
		name: "Discovery",
		short: "Discovery",
		agent: "discovery-agent",
		output: "discovery-output.v1",
		brief:
			"Read Classic inventory for both VMs and pin the discovery artifact.",
	},
	{
		type: "SOURCE_DESIGN",
		path: "source_design",
		name: "Source Design",
		short: "Source",
		agent: "source-design-agent",
		output: "source-design-output.v1",
		brief: "Build the Classic design from the Discovery pin.",
	},
	{
		type: "PROFILE_MAPPING",
		path: "profile_mapping",
		name: "Profile Mapping",
		short: "Mapping",
		agent: "profile-mapping-agent",
		output: "profile-mapping-output.v1",
		brief: "Map each source profile to a VPC compute target.",
	},
	{
		type: "TARGET_DESIGN",
		path: "target_design",
		name: "Target Design",
		short: "Target",
		agent: "target-design-agent",
		output: "target-design-output.v1",
		brief: "Propose VPC, subnet, SG policy, and two VSI shapes.",
	},
	{
		type: "MIGRATION_EXECUTION",
		path: "migration_execution",
		name: "Migration Execution",
		short: "Migration Execution",
		agent: "migration-execution-agent",
		output: "migration-execution-output.v1",
		brief:
			"Prepare Terraform for 1 VPC, 1 subnet, 1 SG, and 2 VSIs. Provision needs ACTION approval.",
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
