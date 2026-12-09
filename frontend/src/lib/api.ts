export type ApiErrorBody = {
	message: string;
	code: string;
	request_id?: string;
	details?: Array<{ field: string; issue: string }>;
};

export class ApiError extends Error {
	status: number;
	code: string;
	requestId?: string;
	details: Array<{ field: string; issue: string }>;

	constructor(status: number, body: ApiErrorBody) {
		super(body.message || `HTTP ${status}`);
		this.status = status;
		this.code = body.code || "unknown";
		this.requestId = body.request_id;
		this.details = body.details ?? [];
	}

	issue(field?: string): string | undefined {
		if (!field) return this.details[0]?.issue;
		return this.details.find((d) => d.field === field)?.issue;
	}
}

const orchestratorBase =
	import.meta.env.VITE_ORCHESTRATOR_API_URL?.replace(/\/$/, "") ||
	"http://127.0.0.1:8090";

export type SessionHeaders = {
	tenantId: string;
	actorId: string;
	token?: string;
};

export type TokenResponse = {
	token: string;
	token_type: string;
	expires_in: number;
	tenant_id: string;
	actor_id: string;
	roles: string[];
};

export type ProjectView = {
	id: string;
	tenant_id: string;
	name?: string;
	status: string;
	execution_mode: string;
	project_version: number;
	current_stage?: string;
	vms: VmView[];
};

export type VmView = {
	id: string;
	source_vm_id: string;
	target_vsi_id?: string;
	state: string;
	migration_status?: string;
	monitoring_status?: string;
	readiness?: string;
};

export type StageView = {
	stage: string;
	state: string;
	state_version: number;
	current_execution_id: string | null;
	accepted_output_artifact_id: string | null;
};

export type ExecutionView = {
	execution_id: string;
	stage: string;
	agent_id: string;
	attempt_no: number;
	trigger: string;
	state: string;
	outcome: string | null;
	validation_verdict: string | null;
	output_artifact_id: string | null;
	output_artifact_version?: number;
	output_sha256: string | null;
	output_schema: string | null;
	summary: string | null;
	started_at: string;
	completed_at: string | null;
	stage_output?: unknown;
};

export type HandoffView = {
	schema_version: string;
	handoff_id: string;
	project_id: string;
	from_stage: string;
	to_stage: string;
	source_execution_id: string;
	source_output_artifact_id: string;
	source_output_version: number;
	source_output_sha256: string;
	contract_schema: string;
	validation_status: string;
	stage_approval_id: string | null;
	status: string;
	created_at: string;
};

export type ApprovalView = {
	id: string;
	approval_type: string;
	stage?: string;
	action?: string;
	resource_scope?: string[];
	artifact_id: string;
	payload_version: number;
	payload_sha256: string;
	status: string;
	created_at: string;
};

export type ActionApproveRequest = {
	payload_ref: string;
	payload_sha256: string;
	resource_scope: string[];
	payload_version?: number;
	comment?: string;
};

export type ActionApprovalView = {
	approval_id: string;
	action: string;
	status: string;
	artifact_id: string;
};

export type TerraformExecuteResult = {
	status: string;
	approval_id?: string;
	vpc_id?: string;
	subnet_id?: string;
	security_group_id?: string;
	mode?: string;
	instances?: Array<{ source_vm_id: string; name: string; id: string }>;
};

export type AuditView = {
	id: string;
	actor: string;
	action: string;
	target?: string;
	decision?: string;
	created_at: string;
};

export type HistoryView = {
	project: ProjectView;
	stages: StageView[];
	executions: ExecutionView[];
	handoffs: HandoffView[];
	approvals: ApprovalView[];
	audit: AuditView[];
};

export type CreateProjectRequest = {
	name: string;
	execution_mode: "GUIDED" | "AUTONOMOUS";
	source_vm_ids: [string, string];
	target_region: string;
	target_zone: string;
};

export type ApproveRequest = {
	artifact_id: string;
	artifact_version: number;
	artifact_sha256: string;
};

export type StartResult = {
	execution_id: string;
	attempt_no: number;
	stage: string;
	state: string;
};

async function parseError(res: Response): Promise<ApiError> {
	try {
		const body = (await res.json()) as ApiErrorBody;
		return new ApiError(res.status, body);
	} catch {
		return new ApiError(res.status, {
			message: res.statusText || `HTTP ${res.status}`,
			code: "unknown",
		});
	}
}

export async function apiFetch<T>(
	session: SessionHeaders,
	path: string,
	init: RequestInit = {},
): Promise<T> {
	const headers = new Headers(init.headers);
	if (!headers.has("Accept")) headers.set("Accept", "application/json");
	if (init.body && !headers.has("Content-Type")) {
		headers.set("Content-Type", "application/json");
	}
	if (session.token) {
		headers.set("Authorization", `Bearer ${session.token}`);
	}
	const res = await fetch(`${orchestratorBase}${path}`, { ...init, headers });
	if (!res.ok) throw await parseError(res);
	if (res.status === 204) return undefined as T;
	return (await res.json()) as T;
}

export async function mintLocalToken(
	tenantId: string,
	actorId: string,
	roles: string[],
): Promise<TokenResponse> {
	const res = await fetch(`${orchestratorBase}/v1/auth/token`, {
		method: "POST",
		headers: {
			Accept: "application/json",
			"Content-Type": "application/json",
		},
		body: JSON.stringify({
			tenant_id: tenantId,
			actor_id: actorId,
			roles,
		}),
	});
	if (!res.ok) throw await parseError(res);
	return (await res.json()) as TokenResponse;
}

export function createProject(
	session: SessionHeaders,
	input: CreateProjectRequest,
) {
	return apiFetch<ProjectView>(session, "/v1/projects", {
		method: "POST",
		body: JSON.stringify(input),
	});
}

export function getProject(session: SessionHeaders, projectId: string) {
	return apiFetch<ProjectView>(session, `/v1/projects/${projectId}`);
}

export function listVMs(session: SessionHeaders, projectId: string) {
	return apiFetch<{ vms: VmView[] }>(session, `/v1/projects/${projectId}/vms`);
}

export function listStages(session: SessionHeaders, projectId: string) {
	return apiFetch<{ stages: StageView[] }>(
		session,
		`/v1/projects/${projectId}/stages`,
	);
}

export function listHandoffs(session: SessionHeaders, projectId: string) {
	return apiFetch<{ handoffs: HandoffView[] }>(
		session,
		`/v1/projects/${projectId}/handoffs`,
	);
}

export function getHistory(session: SessionHeaders, projectId: string) {
	return apiFetch<HistoryView>(session, `/v1/projects/${projectId}/history`);
}

export function listExecutions(
	session: SessionHeaders,
	projectId: string,
	stagePath: string,
) {
	return apiFetch<{ executions: ExecutionView[] }>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/executions`,
	);
}

export function startStage(
	session: SessionHeaders,
	projectId: string,
	stagePath: string,
) {
	return apiFetch<StartResult>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/start`,
		{ method: "POST", body: "{}" },
	);
}

export function retryStage(
	session: SessionHeaders,
	projectId: string,
	stagePath: string,
) {
	return apiFetch<StartResult>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/retry`,
		{ method: "POST", body: "{}" },
	);
}

export type ResumePlan = {
	resume_from_stage?: string;
	actions: Array<{ stage: string; action: string; detail?: string }>;
	applied: boolean;
};

export function resumeProject(
	session: SessionHeaders,
	projectId: string,
	apply: boolean,
) {
	return apiFetch<ResumePlan>(session, `/v1/projects/${projectId}/resume`, {
		method: "POST",
		body: JSON.stringify({ apply }),
	});
}

export type EscalationView = {
	id: string;
	project_id: string;
	source_stage: string;
	category: string;
	description: string;
	reason: string;
	status: string;
	engineer_decision?: string;
	proposed_resolution?: string;
};

export function listEscalations(session: SessionHeaders, projectId: string) {
	return apiFetch<{ escalations: EscalationView[] }>(
		session,
		`/v1/projects/${projectId}/escalations`,
	);
}

export function approveStage(
	session: SessionHeaders,
	projectId: string,
	stagePath: string,
	pin: ApproveRequest,
) {
	return apiFetch<StartResult>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/approve`,
		{ method: "POST", body: JSON.stringify(pin) },
	);
}

export function approveAction(
	session: SessionHeaders,
	projectId: string,
	action: string,
	body: ActionApproveRequest,
) {
	return apiFetch<ActionApprovalView>(
		session,
		`/v1/projects/${projectId}/actions/${action}/approve`,
		{ method: "POST", body: JSON.stringify(body) },
	);
}

export function executeAction(
	session: SessionHeaders,
	projectId: string,
	action: string,
	body: ActionApproveRequest,
) {
	return apiFetch<TerraformExecuteResult>(
		session,
		`/v1/projects/${projectId}/actions/${action}/execute`,
		{ method: "POST", body: JSON.stringify(body) },
	);
}

export function orchestratorUrl() {
	return orchestratorBase;
}
