import type {
	CollectionPreference,
	ConsoleSession,
	MigrationPath,
} from "./session";
import { AGENT_STAGE_PATHS, type AgentStagePath } from "./stages";

export type ApiErrorBody = {
	message?: string;
	issue?: string;
	code?: string;
	request_id?: string;
	details?: Array<{ field: string; issue: string }>;
};

export class ApiError extends Error {
	status: number;
	code: string;
	requestId?: string;
	details: Array<{ field: string; issue: string }>;

	constructor(status: number, body: ApiErrorBody) {
		super(body.message || body.issue || `HTTP ${status}`);
		this.status = status;
		this.code = body.code || body.issue || "unknown";
		this.requestId = body.request_id;
		this.details = body.details ?? [];
	}

	issue(field?: string): string | undefined {
		if (!field) return this.details[0]?.issue;
		return this.details.find((d) => d.field === field)?.issue;
	}
}

const agentsBase =
	import.meta.env.VITE_ORCHESTRATOR_URL?.replace(/\/$/, "") ||
	"http://127.0.0.1:8090";

export type SessionHeaders = Pick<
	ConsoleSession,
	"tenantId" | "userId" | "token"
>;

const tokenKey = "maas-orchestrator-token";

export function rememberToken(token: string) {
	if (typeof localStorage !== "undefined")
		localStorage.setItem(tokenKey, token);
}

function currentToken(session?: SessionHeaders) {
	if (session?.token) return session.token;
	if (typeof localStorage !== "undefined")
		return localStorage.getItem(tokenKey) || "";
	return "";
}

function applyAuth(headers: Headers, session?: SessionHeaders) {
	headers.set("X-MaaS-API", "console");
	const token = currentToken(session);
	if (token) headers.set("Authorization", `Bearer ${token}`);
}

export type StageView = {
	stage: string;
	path: AgentStagePath;
	state: string;
	state_version: number;
	current_execution_id: string | null;
	accepted_output_artifact_id: string | null;
	latest_input_artifact_id: string | null;
	pause_reason?: string;
	open_decisions?: DecisionView[];
};

export type ExecutionView = {
	execution_id: string;
	stage_id: string;
	project_id: string;
	agent_id: string;
	attempt_no: number;
	trigger: string;
	state: string;
	outcome: string | null;
	validation_verdict: string | null;
	output_artifact_id: string | null;
	output_sha256: string | null;
	output_schema: string | null;
	summary: string | null;
	started_at: string | null;
	completed_at: string | null;
};

export type HandoffView = {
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
	selections?: Record<string, unknown>;
	created_at: string;
};

export type AuditView = {
	id: string;
	event_type: string;
	actor_id: string;
	created_at: string;
	payload?: unknown;
};

export type DecisionView = {
	id: string;
	kind: string;
	code: string;
	prompt: string;
	status: string;
	resolvable_by?: string;
	stage_id?: string;
	execution_id?: string;
	answer_schema?: unknown;
};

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

export type CreateProjectRequest = {
	name: string;
	execution_mode: "GUIDED" | "AUTONOMOUS";
	account_ref: string;
	account_id: number;
	source_vm_ids: string[];
	collection_preference: CollectionPreference;
	platform: MigrationPath;
};

export type ApproveRequest = {
	artifact_id: string;
	artifact_version: number;
	artifact_sha256: string;
	selections?: Record<string, unknown> & {
		acknowledged_gaps?: string[];
		profile_intents?: Array<{ resource_id: string; intent: string }>;
	};
};

export type RunResult = {
	execution_id: string;
	attempt_no: number;
	outcome?: string;
	validation_verdict?: string;
	output_artifact_id?: string;
	trigger?: string;
};

export type ProjectSnapshot = {
	id: string;
	name: string;
	tenant_id: string;
	execution_mode: "GUIDED" | "AUTONOMOUS";
	collection: CollectionPreference;
	platform: MigrationPath;
	account_ref: string;
	account_id: number;
	source_vm_ids: string[];
	status: string;
	current_stage?: string;
};

async function parseError(res: Response): Promise<ApiError> {
	try {
		const body = (await res.json()) as ApiErrorBody;
		return new ApiError(res.status, body);
	} catch {
		return new ApiError(res.status, {
			message: res.statusText || `HTTP ${res.status}`,
			issue: "unknown",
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
	const isForm =
		typeof FormData !== "undefined" && init.body instanceof FormData;
	if (init.body && !isForm && !headers.has("Content-Type")) {
		headers.set("Content-Type", "application/json");
	}
	applyAuth(headers, session);
	const res = await fetch(`${agentsBase}${path}`, { ...init, headers });
	if (!res.ok) throw await parseError(res);
	if (res.status === 204) return undefined as T;
	const text = await res.text();
	if (!text) return undefined as T;
	return JSON.parse(text) as T;
}

export function agentsApiUrl() {
	return agentsBase;
}

export async function createTenant(role = "Tenant Administrator") {
	const res = await fetch(`${agentsBase}/v1/tenants`, {
		method: "POST",
		headers: {
			Accept: "application/json",
			"Content-Type": "application/json",
		},
		body: JSON.stringify({ role }),
	});
	if (!res.ok) throw await parseError(res);
	const created = (await res.json()) as {
		tenant_id: string;
		user_id: string;
		token?: string;
	};
	if (created.token) rememberToken(created.token);
	return created;
}

export function createProject(
	session: SessionHeaders,
	input: CreateProjectRequest,
) {
	return apiFetch<{ project_id: string }>(session, "/v1/projects", {
		method: "POST",
		body: JSON.stringify(input),
	});
}

type RawStage = {
	stage_type: string;
	state: string;
	state_version: number;
	current_execution_id?: string | null;
	accepted_output_artifact_id?: string | null;
	latest_input_artifact_id?: string | null;
	pause_reason?: string;
	open_decisions?: DecisionView[];
};

function normalizeStage(path: AgentStagePath, raw: RawStage): StageView {
	return {
		stage: raw.stage_type,
		path,
		state: raw.state,
		state_version: raw.state_version,
		current_execution_id: raw.current_execution_id ?? null,
		accepted_output_artifact_id: raw.accepted_output_artifact_id ?? null,
		latest_input_artifact_id: raw.latest_input_artifact_id ?? null,
		pause_reason: raw.pause_reason,
		open_decisions: raw.open_decisions,
	};
}

export function getStage(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
) {
	return apiFetch<RawStage>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}`,
	).then((raw) => normalizeStage(stagePath, raw));
}

export async function listAllStages(
	session: SessionHeaders,
	projectId: string,
): Promise<StageView[]> {
	const stages = await Promise.all(
		AGENT_STAGE_PATHS.map((path) => getStage(session, projectId, path)),
	);
	return stages;
}

type RawExecution = Record<string, unknown>;

function pickStr(raw: RawExecution, ...keys: string[]) {
	for (const k of keys) {
		const v = raw[k];
		if (typeof v === "string" && v) return v;
	}
	return "";
}

function pickNum(raw: RawExecution, ...keys: string[]) {
	for (const k of keys) {
		const v = raw[k];
		if (typeof v === "number") return v;
	}
	return 0;
}

function normalizeExecution(raw: RawExecution): ExecutionView {
	return {
		execution_id: pickStr(raw, "ID", "id", "execution_id"),
		stage_id: pickStr(raw, "StageID", "stage_id"),
		project_id: pickStr(raw, "ProjectID", "project_id"),
		agent_id: pickStr(raw, "AgentID", "agent_id"),
		attempt_no: pickNum(raw, "AttemptNo", "attempt_no"),
		trigger: pickStr(raw, "Trigger", "trigger"),
		state: pickStr(raw, "State", "state"),
		outcome: pickStr(raw, "Outcome", "outcome") || null,
		validation_verdict:
			pickStr(raw, "ValidationVerdict", "validation_verdict") || null,
		output_artifact_id:
			pickStr(raw, "OutputArtifactID", "output_artifact_id") || null,
		output_sha256: pickStr(raw, "OutputSHA256", "output_sha256") || null,
		output_schema: pickStr(raw, "OutputSchema", "output_schema") || null,
		summary: pickStr(raw, "Summary", "summary") || null,
		started_at: pickStr(raw, "StartedAt", "started_at") || null,
		completed_at: pickStr(raw, "CompletedAt", "completed_at") || null,
	};
}

export async function listExecutions(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
) {
	const raw = await apiFetch<RawExecution[]>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/executions`,
	);
	return (Array.isArray(raw) ? raw : []).map(normalizeExecution);
}

export function runStage(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
) {
	return apiFetch<RunResult>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/run`,
		{ method: "POST", body: "{}" },
	);
}

export function rerunStage(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
	body: {
		expected_stage_version?: number;
		input_artifact_version?: number;
		reason?: string;
	} = {},
) {
	return apiFetch<RunResult>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/rerun`,
		{ method: "POST", body: JSON.stringify(body) },
	);
}

export function approveStage(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
	pin: ApproveRequest,
) {
	return apiFetch<unknown>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/approve`,
		{ method: "POST", body: JSON.stringify(pin) },
	);
}

export async function listStageArtifacts(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
) {
	type Meta = {
		ID?: string;
		id?: string;
		Version?: number;
		version?: number;
		SHA256?: string;
		sha256?: string;
		Kind?: string;
		kind?: string;
	};
	const raw = await apiFetch<Meta[]>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/artifacts`,
	);
	return (Array.isArray(raw) ? raw : []).map((a) => ({
		id: a.ID || a.id || "",
		version: a.Version ?? a.version ?? 0,
		sha256: a.SHA256 || a.sha256 || "",
		kind: a.Kind || a.kind || "",
	}));
}

export function getStageResult(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
	executionId: string,
	query = "",
) {
	const q = query ? (query.startsWith("?") ? query : `?${query}`) : "";
	return apiFetch<unknown>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/executions/${executionId}/result${q}`,
	);
}

/** Diagram companion may be application/xml — do not JSON-parse. */
export async function getSourceDesignDiagramXml(
	session: SessionHeaders,
	projectId: string,
	executionId: string,
) {
	const headers = new Headers({ Accept: "*/*" });
	applyAuth(headers, session);
	const res = await fetch(
		`${agentsBase}/v1/projects/${projectId}/stages/source_design/executions/${executionId}/result?companion=diagram`,
		{ headers },
	);
	if (!res.ok) throw await parseError(res);
	return res.text();
}

/** Target-design option diagram companion (`payload_text` SVG). */
export async function getTargetDesignDiagramSvg(
	session: SessionHeaders,
	projectId: string,
	executionId: string,
	optionId?: string,
) {
	const q = new URLSearchParams({ companion: "diagram" });
	if (optionId) q.set("option_id", optionId);
	const body = (await getStageResult(
		session,
		projectId,
		"target_design",
		executionId,
		q.toString(),
	)) as { payload_text?: string; content_type?: string };
	return body.payload_text || "";
}

/** Target-design option draw.io companion (`payload_text` mxfile XML). */
export async function getTargetDesignDrawioXml(
	session: SessionHeaders,
	projectId: string,
	executionId: string,
	optionId?: string,
) {
	const q = new URLSearchParams({ companion: "drawio" });
	if (optionId) q.set("option_id", optionId);
	const body = (await getStageResult(
		session,
		projectId,
		"target_design",
		executionId,
		q.toString(),
	)) as { payload_text?: string };
	return body.payload_text || "";
}

/** Visual-only replace of the Source Design draw.io companion. */
export async function replaceSourceDesignDiagram(
	session: SessionHeaders,
	projectId: string,
	xml: string,
	reason = "ui",
) {
	const headers = new Headers({
		Accept: "application/json",
		"Content-Type": "application/xml",
	});
	applyAuth(headers, session);
	const res = await fetch(
		`${agentsBase}/v1/projects/${projectId}/stages/source_design/diagram?reason=${encodeURIComponent(reason)}`,
		{ method: "PUT", headers, body: xml },
	);
	if (!res.ok) throw await parseError(res);
	return (await res.json()) as {
		diagram_artifact_id?: string;
		diagram_sha256?: string;
		output_artifact_id?: string;
	};
}

/** Visual-only replace of one Target Design option draw.io companion. */
export async function replaceTargetDesignDiagram(
	session: SessionHeaders,
	projectId: string,
	xml: string,
	optionId: string,
	reason = "ui",
) {
	const headers = new Headers({
		Accept: "application/json",
		"Content-Type": "application/xml",
	});
	applyAuth(headers, session);
	const q = new URLSearchParams({ reason });
	if (optionId) q.set("option_id", optionId);
	const res = await fetch(
		`${agentsBase}/v1/projects/${projectId}/stages/target_design/diagram?${q}`,
		{ method: "PUT", headers, body: xml },
	);
	if (!res.ok) throw await parseError(res);
	return (await res.json()) as {
		diagram_artifact_id?: string;
		diagram_sha256?: string;
		output_artifact_id?: string;
		option_id?: string;
	};
}

export function getStageView(
	session: SessionHeaders,
	projectId: string,
	stagePath: "profile_mapping" | "target_design",
	executionId: string,
) {
	return apiFetch<unknown>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/executions/${executionId}/view`,
	);
}

export function editStageInput(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
	body: {
		expected_stage_version: number;
		base_artifact_version: number;
		patch: Record<string, unknown>;
		reason: string;
		then_rerun?: boolean;
	},
) {
	return apiFetch<unknown>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/input`,
		{ method: "PUT", body: JSON.stringify(body) },
	);
}

export async function importInventoryFile(
	session: SessionHeaders,
	projectId: string,
	file: File,
	opts: {
		account_id?: number;
		expected_stage_version?: number;
		then_rerun?: boolean;
		reason?: string;
	} = {},
) {
	const form = new FormData();
	form.append("file", file);
	if (opts.account_id != null)
		form.append("account_id", String(opts.account_id));
	if (opts.expected_stage_version != null) {
		form.append("expected_stage_version", String(opts.expected_stage_version));
	}
	if (opts.then_rerun) form.append("then_rerun", "true");
	if (opts.reason) form.append("reason", opts.reason);
	return apiFetch<{
		import_artifact_id: string;
		input_artifact_version: number;
		stage_state: string;
		state_version: number;
		filename?: string;
	}>(session, `/v1/projects/${projectId}/stages/discovery/import-file`, {
		method: "POST",
		body: form,
	});
}

export async function importRVTools(
	session: SessionHeaders,
	projectId: string,
	file: File,
	opts: {
		expected_stage_version?: number;
		then_rerun?: boolean;
		reason?: string;
	} = {},
) {
	const form = new FormData();
	form.append("file", file);
	if (opts.expected_stage_version != null) {
		form.append("expected_stage_version", String(opts.expected_stage_version));
	}
	if (opts.then_rerun) form.append("then_rerun", "true");
	if (opts.reason) form.append("reason", opts.reason);
	return apiFetch<{
		workbook_artifact_id: string;
		import_artifact_id: string;
		input_artifact_version: number;
		stage_state: string;
		state_version: number;
		filename?: string;
		platform?: string;
	}>(session, `/v1/projects/${projectId}/discovery/rvtools`, {
		method: "POST",
		body: form,
	});
}

function normalizeHandoff(raw: RawExecution): HandoffView {
	return {
		handoff_id: pickStr(raw, "ID", "id", "handoff_id"),
		project_id: pickStr(raw, "ProjectID", "project_id"),
		from_stage: pickStr(raw, "FromStage", "from_stage"),
		to_stage: pickStr(raw, "ToStage", "to_stage"),
		source_execution_id: pickStr(
			raw,
			"SourceExecutionID",
			"source_execution_id",
		),
		source_output_artifact_id: pickStr(raw, "ArtifactID", "artifact_id"),
		source_output_version: pickNum(raw, "Version", "version"),
		source_output_sha256: pickStr(raw, "SHA256", "sha256"),
		contract_schema: pickStr(raw, "ContractSchema", "contract_schema"),
		validation_status: pickStr(raw, "ValidationStatus", "validation_status"),
		stage_approval_id:
			pickStr(raw, "StageApprovalID", "stage_approval_id") || null,
		status: pickStr(raw, "Status", "status"),
		selections: handoffSelections(raw),
		created_at: pickStr(raw, "CreatedAt", "created_at"),
	};
}

function handoffSelections(
	raw: RawExecution,
): Record<string, unknown> | undefined {
	const value = raw.Selections ?? raw.selections;
	if (!value) return undefined;
	if (typeof value === "string") {
		try {
			const parsed = JSON.parse(value) as unknown;
			return parsed && typeof parsed === "object"
				? (parsed as Record<string, unknown>)
				: undefined;
		} catch {
			return undefined;
		}
	}
	if (typeof value === "object") return value as Record<string, unknown>;
	return undefined;
}

export async function listHandoffs(session: SessionHeaders, projectId: string) {
	const raw = await apiFetch<RawExecution[]>(
		session,
		`/v1/projects/${projectId}/handoffs`,
	);
	return (Array.isArray(raw) ? raw : []).map(normalizeHandoff);
}

function normalizeAudit(raw: RawExecution): AuditView {
	return {
		id: pickStr(raw, "ID", "id"),
		event_type: pickStr(raw, "EventType", "event_type", "action"),
		actor_id: pickStr(raw, "ActorID", "actor_id", "actor"),
		created_at: pickStr(raw, "CreatedAt", "created_at"),
		payload: raw.Payload ?? raw.payload,
	};
}

export type ToolInvocationRow = {
	ID?: string;
	ToolName?: string;
	Profile?: string;
	Status?: string;
	ErrorCode?: string;
	DurationMS?: number;
	StartedAt?: string;
};

export function listStageTools(
	session: SessionHeaders,
	projectId: string,
	stagePath: AgentStagePath,
	executionId: string,
) {
	return apiFetch<ToolInvocationRow[]>(
		session,
		`/v1/projects/${projectId}/stages/${stagePath}/executions/${executionId}/tools`,
	);
}

export type PlanRevision = {
	revision_id: string;
	number: number;
	parent_revision_id?: string;
	changed_stage: string;
	change_type?: string;
	reason: string;
	changed_entity_ids?: string[];
	dependency_keys?: string[];
	impacted_stages?: string[];
	preserved_stages?: string[];
	approval_status?: string;
	approval_impacts?: Array<{ stage: string; status: string }>;
	actor?: string;
	created_at?: string;
};

export type FailureRoute = {
	id: string;
	failure_id: string;
	source_stage?: string;
	responsible_stage: string;
	affected_entity_ids?: string[];
	finding_category?: string;
	required_correction?: string;
	suggested_action?: string;
	human_input_required?: boolean;
	escalate?: boolean;
};

export async function listRevisions(
	session: SessionHeaders,
	projectId: string,
) {
	const raw = await apiFetch<{
		revisions?: PlanRevision[];
		failure_routes?: FailureRoute[];
	}>(session, `/v1/projects/${projectId}/revisions`);
	return {
		revisions: raw?.revisions ?? [],
		failure_routes: raw?.failure_routes ?? [],
	};
}

export function compareRevisions(
	session: SessionHeaders,
	projectId: string,
	from: string,
	to: string,
) {
	return apiFetch<{
		from: string;
		to: string;
		changed_stages?: string[];
		changed_entities?: string[];
		impacted_stages?: string[];
		invalidated_approval_stages?: string[];
	}>(
		session,
		`/v1/projects/${projectId}/revisions/${encodeURIComponent(from)}/compare/${encodeURIComponent(to)}`,
	);
}

export function routeFailure(
	session: SessionHeaders,
	projectId: string,
	failureId: string,
	body: {
		source_stage?: string;
		codes?: string[];
		category?: string;
		affected_entity_ids?: string[];
		message?: string;
	},
) {
	return apiFetch<FailureRoute>(
		session,
		`/v1/projects/${projectId}/failures/${encodeURIComponent(failureId)}/route`,
		{ method: "POST", body: JSON.stringify(body) },
	);
}

export function resumeProject(session: SessionHeaders, projectId: string) {
	return apiFetch<unknown>(session, `/v1/projects/${projectId}/resume`, {
		method: "POST",
		body: "{}",
	});
}

export async function listAudit(session: SessionHeaders, projectId: string) {
	const raw = await apiFetch<RawExecution[]>(
		session,
		`/v1/projects/${projectId}/history`,
	);
	return (Array.isArray(raw) ? raw : []).map(normalizeAudit);
}

export async function listDecisions(
	session: SessionHeaders,
	projectId: string,
	status = "OPEN",
) {
	const q = status ? `?status=${encodeURIComponent(status)}` : "";
	const raw = await apiFetch<DecisionView[] | RawExecution[]>(
		session,
		`/v1/projects/${projectId}/decisions${q}`,
	);
	if (!Array.isArray(raw)) return [];
	return raw.map((row) => {
		const r = row as RawExecution;
		return {
			id: pickStr(r, "ID", "id"),
			kind: pickStr(r, "Kind", "kind"),
			code: pickStr(r, "Code", "code"),
			prompt: pickStr(r, "Prompt", "prompt"),
			status: pickStr(r, "Status", "status"),
			resolvable_by: pickStr(r, "ResolvableBy", "resolvable_by") || undefined,
			stage_id: pickStr(r, "StageID", "stage_id") || undefined,
			execution_id: pickStr(r, "ExecutionID", "execution_id") || undefined,
			answer_schema: r.AnswerSchema ?? r.answer_schema,
		} satisfies DecisionView;
	});
}

export function answerDecision(
	session: SessionHeaders,
	projectId: string,
	decisionId: string,
	body: {
		expected_stage_version: number;
		answer: Record<string, unknown>;
		comment?: string;
	},
) {
	return apiFetch<{ status: string }>(
		session,
		`/v1/projects/${projectId}/decisions/${decisionId}/answer`,
		{ method: "POST", body: JSON.stringify(body) },
	);
}

export async function listEscalations(
	session: SessionHeaders,
	projectId: string,
) {
	const raw = await apiFetch<RawExecution[] | { escalations: RawExecution[] }>(
		session,
		`/v1/projects/${projectId}/escalations`,
	);
	const list = Array.isArray(raw)
		? raw
		: Array.isArray(raw.escalations)
			? raw.escalations
			: [];
	return list.map(
		(r) =>
			({
				id: pickStr(r, "ID", "id"),
				project_id: pickStr(r, "ProjectID", "project_id"),
				source_stage: pickStr(r, "SourceStage", "source_stage"),
				category: pickStr(r, "Category", "category"),
				description: pickStr(r, "Description", "description"),
				reason: pickStr(r, "Reason", "reason"),
				status: pickStr(r, "Status", "status"),
				engineer_decision:
					pickStr(r, "EngineerDecision", "engineer_decision") || undefined,
				proposed_resolution:
					pickStr(r, "ProposedResolution", "proposed_resolution") || undefined,
			}) satisfies EscalationView,
	);
}

export function projectStatusFromStages(stages: StageView[]): string {
	if (stages.some((s) => s.state === "BLOCKED_ESCALATION")) {
		return "BLOCKED_ESCALATION";
	}
	if (
		stages.some((s) => s.state === "FAILED" || s.state === "VALIDATION_FAILED")
	) {
		return "FAILED";
	}
	if (stages.every((s) => s.state === "COMPLETED")) return "COMPLETED";
	if (stages.some((s) => s.state !== "NOT_STARTED")) return "IN_PROGRESS";
	return "CREATED";
}

export function synthesizeProject(
	session: ConsoleSession,
	stages: StageView[],
): ProjectSnapshot | undefined {
	if (!session.projectId || !session.projectName || !session.executionMode) {
		return undefined;
	}
	const current =
		stages.find((s) => s.state !== "COMPLETED") ?? stages[stages.length - 1];
	return {
		id: session.projectId,
		name: session.projectName,
		tenant_id: session.tenantId,
		execution_mode: session.executionMode,
		collection: session.collection || "LIVE",
		platform: session.platform === "vmware" ? "vmware" : "classic",
		account_ref: session.accountRef || "",
		account_id: session.accountId || 0,
		source_vm_ids:
			session.sourceVmIds ||
			(session.platform === "vmware" ? [] : ["111", "222"]),
		status: projectStatusFromStages(stages),
		current_stage: current?.stage,
	};
}
