import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	createContext,
	type ReactNode,
	useCallback,
	useContext,
	useEffect,
	useMemo,
	useState,
} from "react";
import {
	ApiError,
	type AuditView,
	approveStage,
	type CreateProjectRequest,
	createProject,
	createTenant,
	type DecisionView,
	type EscalationView,
	type ExecutionView,
	getStage,
	type HandoffView,
	importInventoryFile,
	importRVTools,
	listAllStages,
	listAudit,
	listDecisions,
	listEscalations,
	listExecutions,
	listHandoffs,
	listStageArtifacts,
	type ProjectSnapshot,
	rerunStage,
	runStage,
	type StageView,
	synthesizeProject,
} from "./api";
import { inventoryUploadForPath } from "./inventoryFiles";
import {
	type ConsoleSession,
	clearProject,
	loadSession,
	saveSession,
} from "./session";
import {
	type AgentStagePath,
	STAGES,
	stageByPath,
	stageByType,
} from "./stages";

export type CreateProjectInput = CreateProjectRequest & {
	inventoryFile?: File | null;
};

type ConsoleValue = {
	session: ConsoleSession;
	project?: ProjectSnapshot;
	stages: StageView[];
	handoffs: HandoffView[];
	escalations: EscalationView[];
	decisions: DecisionView[];
	audit: AuditView[];
	current?: StageView;
	currentExec?: ExecutionView;
	currentExecs: ExecutionView[];
	pinArtifactVersion?: number;
	loading: boolean;
	busy: boolean;
	error: string | null;
	refresh: () => Promise<void>;
	newProject: () => void;
	create: (input: CreateProjectInput) => Promise<void>;
	startCurrent: () => Promise<void>;
	retryCurrent: () => Promise<void>;
	approveCurrent: (acknowledgedGaps?: string[]) => Promise<void>;
};

const ConsoleContext = createContext<ConsoleValue | null>(null);

function errorMessage(err: unknown) {
	if (err instanceof ApiError) {
		const detail = err.details.map((d) => `${d.field}: ${d.issue}`).join(" · ");
		return detail ? `${err.message} (${detail})` : err.message;
	}
	if (err instanceof Error) return err.message;
	return "request failed";
}

function requireProjectId(id?: string) {
	if (!id) throw new Error("no project");
	return id;
}

function retryUnlessUnauthorized(count: number, err: Error) {
	return count < 1 && !(err instanceof ApiError && err.status === 401);
}

function pickCurrent(stages: StageView[], project?: ProjectSnapshot) {
	if (project?.current_stage) {
		const match = stages.find((s) => s.stage === project.current_stage);
		if (match) return match;
	}
	return (
		stages.find((s) => s.state !== "COMPLETED" && s.state !== "NOT_STARTED") ??
		stages.find((s) => s.state !== "COMPLETED") ??
		stages[0]
	);
}

export function ConsoleProvider({ children }: { children: ReactNode }) {
	const queryClient = useQueryClient();
	const [session, setSession] = useState<ConsoleSession>(() => loadSession());
	const [actionError, setActionError] = useState<string | null>(null);

	const projectId = session.projectId;
	const enabled = Boolean(projectId && session.tenantId && session.userId);

	const bootTenant = useCallback(async () => {
		try {
			const tok = await createTenant("Tenant Administrator");
			setSession((prev) => {
				const next = {
					...prev,
					tenantId: tok.tenant_id,
					userId: tok.user_id,
					token: tok.token,
				};
				saveSession(next);
				return next;
			});
			setActionError(null);
		} catch (err) {
			const msg = errorMessage(err);
			setActionError(msg);
		}
	}, []);

	useEffect(() => {
		const storedToken =
			typeof localStorage !== "undefined"
				? localStorage.getItem("maas-orchestrator-token")
				: "";
		if (session.tenantId && session.userId && (session.token || storedToken))
			return;
		void bootTenant();
	}, [session.tenantId, session.userId, bootTenant]);

	const stagesQuery = useQuery({
		queryKey: ["stages", session.tenantId, projectId],
		enabled,
		queryFn: () => listAllStages(session, requireProjectId(projectId)),
		retry: retryUnlessUnauthorized,
	});

	const stages = stagesQuery.data ?? [];
	const project = synthesizeProject(session, stages);
	const current = pickCurrent(stages, project);
	const currentPath = (current?.path ?? "discovery") as AgentStagePath;

	const handoffsQuery = useQuery({
		queryKey: ["handoffs", session.tenantId, projectId],
		enabled,
		queryFn: () => listHandoffs(session, requireProjectId(projectId)),
		retry: retryUnlessUnauthorized,
	});
	const auditQuery = useQuery({
		queryKey: ["audit", session.tenantId, projectId],
		enabled,
		queryFn: () => listAudit(session, requireProjectId(projectId)),
		retry: retryUnlessUnauthorized,
	});
	const decisionsQuery = useQuery({
		queryKey: ["decisions", session.tenantId, projectId],
		enabled,
		queryFn: () => listDecisions(session, requireProjectId(projectId), "OPEN"),
		retry: retryUnlessUnauthorized,
	});
	const escalationsQuery = useQuery({
		queryKey: ["escalations", session.tenantId, projectId],
		enabled,
		queryFn: () => listEscalations(session, requireProjectId(projectId)),
		retry: retryUnlessUnauthorized,
	});
	const currentExecQuery = useQuery({
		queryKey: ["executions", session.tenantId, projectId, currentPath],
		enabled: enabled && Boolean(current),
		queryFn: () =>
			listExecutions(session, requireProjectId(projectId), currentPath),
		retry: retryUnlessUnauthorized,
	});

	const invalidate = useCallback(async () => {
		await queryClient.invalidateQueries();
	}, [queryClient]);

	const createMutation = useMutation({
		mutationFn: async (input: CreateProjectInput) => {
			let active = session;
			if (!active.tenantId || !active.userId) {
				const tok = await createTenant("Tenant Administrator");
				active = {
					...active,
					tenantId: tok.tenant_id,
					userId: tok.user_id,
				};
			}
			const { inventoryFile, ...body } = input;
			const created = await createProject(active, body);
			if (body.collection_preference === "IMPORT") {
				if (!inventoryFile)
					throw new Error("inventory file required for IMPORT");
				const upload = await inventoryUploadForPath(
					body.platform,
					inventoryFile,
				);
				const disc = await getStage(active, created.project_id, "discovery");
				const opts = {
					expected_stage_version: disc.state_version,
					then_rerun: false,
					reason: upload.reason,
				};
				if (upload.endpoint === "rvtools") {
					await importRVTools(active, created.project_id, inventoryFile, opts);
				} else {
					await importInventoryFile(active, created.project_id, inventoryFile, {
						...opts,
						account_id: body.account_id,
					});
				}
			}
			const stored: ConsoleSession = {
				...active,
				projectId: created.project_id,
				projectName: body.name,
				executionMode: body.execution_mode,
				collection: body.collection_preference,
				platform: body.platform,
				accountRef: body.account_ref,
				accountId: body.account_id,
				sourceVmIds: body.source_vm_ids,
			};
			saveSession(stored);
			setSession(stored);
			return created;
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const startMutation = useMutation({
		mutationFn: async () => {
			if (!projectId) throw new Error("no project");
			const def = stageByPath(currentPath);
			if (!def?.agentsApi)
				throw new Error("Migration Execution is not on agents API");
			return runStage(session, projectId, currentPath);
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const retryMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !current) throw new Error("no project");
			const def = stageByPath(currentPath);
			if (!def?.agentsApi)
				throw new Error("Migration Execution is not on agents API");
			return rerunStage(session, projectId, currentPath, {
				expected_stage_version: current.state_version,
				reason: "console retry",
			});
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const approveMutation = useMutation({
		mutationFn: async (acknowledgedGaps?: string[]) => {
			if (!projectId || !current) throw new Error("no project");
			const def = stageByPath(currentPath);
			if (!def?.agentsApi)
				throw new Error("Migration Execution is not on agents API");
			// Fresh list — diagram replace bumps output id/sha; cached exec pin → conflict.
			const executions = await listExecutions(session, projectId, currentPath);
			const exec =
				executions.find(
					(e) => e.execution_id === current.current_execution_id,
				) ?? executions[executions.length - 1];
			if (!exec?.output_artifact_id) {
				throw new Error("current stage has no artifact pin");
			}
			const arts = await listStageArtifacts(session, projectId, currentPath);
			const meta = arts.find((a) => a.id === exec.output_artifact_id);
			if (!meta?.id || !meta.sha256 || !meta.version) {
				throw new Error("output artifact version/sha missing");
			}
			return approveStage(session, projectId, currentPath, {
				artifact_id: meta.id,
				artifact_version: meta.version,
				artifact_sha256: meta.sha256,
				...(acknowledgedGaps
					? { selections: { acknowledged_gaps: acknowledgedGaps } }
					: {}),
			});
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const loadError = [
		stagesQuery.error,
		handoffsQuery.error,
		auditQuery.error,
		decisionsQuery.error,
		escalationsQuery.error,
		currentExecQuery.error,
	].find(Boolean);

	const currentExecs = currentExecQuery.data ?? [];
	const currentExec =
		currentExecs.find(
			(e) => e.execution_id === current?.current_execution_id,
		) ?? currentExecs[currentExecs.length - 1];

	const value = useMemo<ConsoleValue>(
		() => ({
			session,
			project,
			stages,
			handoffs: handoffsQuery.data ?? [],
			escalations: escalationsQuery.data ?? [],
			decisions: decisionsQuery.data ?? [],
			audit: auditQuery.data ?? [],
			current,
			currentExec,
			currentExecs,
			loading: enabled && stagesQuery.isLoading,
			busy:
				createMutation.isPending ||
				startMutation.isPending ||
				retryMutation.isPending ||
				approveMutation.isPending,
			error: actionError || (loadError ? errorMessage(loadError) : null),
			refresh: async () => {
				if (!session.tenantId || !session.userId) {
					await bootTenant();
					return;
				}
				await invalidate();
			},
			newProject: () => {
				const next = clearProject(session);
				setSession(next);
				setActionError(null);
				queryClient.clear();
			},
			create: async (input) => {
				await createMutation.mutateAsync(input);
			},
			startCurrent: async () => {
				await startMutation.mutateAsync();
			},
			retryCurrent: async () => {
				await retryMutation.mutateAsync();
			},
			approveCurrent: async (acknowledgedGaps?: string[]) => {
				await approveMutation.mutateAsync(acknowledgedGaps);
			},
		}),
		[
			session,
			project,
			stages,
			handoffsQuery.data,
			escalationsQuery.data,
			decisionsQuery.data,
			auditQuery.data,
			current,
			currentExec,
			currentExecs,
			enabled,
			stagesQuery.isLoading,
			createMutation.isPending,
			startMutation.isPending,
			retryMutation.isPending,
			approveMutation.isPending,
			actionError,
			loadError,
			invalidate,
			bootTenant,
			queryClient,
			createMutation,
			startMutation,
			retryMutation,
			approveMutation,
		],
	);

	return (
		<ConsoleContext.Provider value={value}>{children}</ConsoleContext.Provider>
	);
}

export function useConsole() {
	const value = useContext(ConsoleContext);
	if (!value) throw new Error("useConsole requires ConsoleProvider");
	return value;
}

export { STAGES, stageByType };
