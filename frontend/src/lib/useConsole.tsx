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
	approveAction,
	approveStage,
	type CreateProjectRequest,
	createProject,
	type EscalationView,
	executeAction,
	type ExecutionView,
	getHistory,
	getProject,
	type HandoffView,
	type HistoryView,
	listEscalations,
	listExecutions,
	listHandoffs,
	listStages,
	listVMs,
	mintLocalToken,
	type ProjectView,
	retryStage,
	type StageView,
	startStage,
	type VmView,
} from "./api";
import {
	CONSOLE_ROLES,
	type ConsoleSession,
	clearProject,
	clearToken,
	loadSession,
	saveSession,
} from "./session";
import { STAGES, stageByType } from "./stages";

type ConsoleValue = {
	session: ConsoleSession;
	project?: ProjectView;
	stages: StageView[];
	vms: VmView[];
	handoffs: HandoffView[];
	escalations: EscalationView[];
	history?: HistoryView;
	current?: StageView;
	currentExec?: ExecutionView;
	loading: boolean;
	busy: boolean;
	error: string | null;
	refresh: () => Promise<void>;
	newProject: () => void;
	create: (input: CreateProjectRequest) => Promise<void>;
	startCurrent: () => Promise<void>;
	retryCurrent: () => Promise<void>;
	approveCurrent: () => Promise<void>;
	approveTerraform: () => Promise<void>;
	provisionTerraform: () => Promise<void>;
	terraformPlan?: {
		artifact_id: string;
		sha256: string;
		version?: number;
		plan_sha256?: string;
	};
	terraformActionGranted: boolean;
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

function pickCurrent(stages: StageView[], project?: ProjectView) {
	if (project?.current_stage) {
		const match = stages.find((s) => s.stage === project.current_stage);
		if (match) return match;
	}
	return (
		stages.find((s) => s.state !== "COMPLETED") ?? stages[stages.length - 1]
	);
}

export function ConsoleProvider({ children }: { children: ReactNode }) {
	const queryClient = useQueryClient();
	const [session, setSession] = useState<ConsoleSession>(() => loadSession());
	const [actionError, setActionError] = useState<string | null>(null);

	const projectId = session.projectId;
	const enabled = Boolean(projectId && session.token);

	useEffect(() => {
		if (session.token) return;
		let cancelled = false;
		void mintLocalToken(session.tenantId, session.actorId, [...CONSOLE_ROLES])
			.then((tok) => {
				if (cancelled) return;
				const next = { ...session, token: tok.token };
				saveSession(next);
				setSession(next);
				setActionError(null);
			})
			.catch((err) => {
				if (!cancelled) setActionError(errorMessage(err));
			});
		return () => {
			cancelled = true;
		};
	}, [session]);

	const projectQuery = useQuery({
		queryKey: ["project", session.tenantId, projectId],
		enabled,
		queryFn: () => getProject(session, requireProjectId(projectId)),
		retry: retryUnlessUnauthorized,
	});
	const stagesQuery = useQuery({
		queryKey: ["stages", session.tenantId, projectId],
		enabled,
		queryFn: async () =>
			(await listStages(session, requireProjectId(projectId))).stages,
		retry: retryUnlessUnauthorized,
	});
	const vmsQuery = useQuery({
		queryKey: ["vms", session.tenantId, projectId],
		enabled,
		queryFn: async () =>
			(await listVMs(session, requireProjectId(projectId))).vms,
		retry: retryUnlessUnauthorized,
	});
	const handoffsQuery = useQuery({
		queryKey: ["handoffs", session.tenantId, projectId],
		enabled,
		queryFn: async () =>
			(await listHandoffs(session, requireProjectId(projectId))).handoffs,
		retry: retryUnlessUnauthorized,
	});
	const historyQuery = useQuery({
		queryKey: ["history", session.tenantId, projectId],
		enabled,
		queryFn: () => getHistory(session, requireProjectId(projectId)),
		retry: retryUnlessUnauthorized,
	});
	const escalationsQuery = useQuery({
		queryKey: ["escalations", session.tenantId, projectId],
		enabled,
		queryFn: async () =>
			(await listEscalations(session, requireProjectId(projectId))).escalations,
		retry: retryUnlessUnauthorized,
	});

	const stages = stagesQuery.data ?? [];
	const current = pickCurrent(stages, projectQuery.data);
	const currentPath = current ? stageByType(current.stage).path : "discovery";

	const currentExecQuery = useQuery({
		queryKey: ["executions", session.tenantId, projectId, currentPath],
		enabled: enabled && Boolean(current),
		queryFn: async () =>
			(await listExecutions(session, requireProjectId(projectId), currentPath))
				.executions,
		retry: retryUnlessUnauthorized,
	});

	useEffect(() => {
		if (!session.token) return;
		const unauthorized = [
			projectQuery.error,
			stagesQuery.error,
			vmsQuery.error,
			handoffsQuery.error,
			historyQuery.error,
			escalationsQuery.error,
			currentExecQuery.error,
		].some((err) => err instanceof ApiError && err.status === 401);
		if (!unauthorized) return;
		const next = clearToken(session);
		setSession(next);
		setActionError(null);
		queryClient.clear();
	}, [
		session,
		projectQuery.error,
		stagesQuery.error,
		vmsQuery.error,
		handoffsQuery.error,
		historyQuery.error,
		escalationsQuery.error,
		currentExecQuery.error,
		queryClient,
	]);

	const invalidate = useCallback(async () => {
		await queryClient.invalidateQueries();
	}, [queryClient]);

	const createMutation = useMutation({
		mutationFn: async (input: CreateProjectRequest) => {
			const tenantId = crypto.randomUUID();
			const tok = await mintLocalToken(tenantId, session.actorId, [
				...CONSOLE_ROLES,
			]);
			const nextSession = {
				...session,
				tenantId,
				token: tok.token,
			};
			const project = await createProject(nextSession, input);
			const stored = { ...nextSession, projectId: project.id };
			saveSession(stored);
			setSession(stored);
			return project;
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const startMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !current) throw new Error("no project");
			return startStage(session, projectId, currentPath);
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
			return retryStage(session, projectId, currentPath);
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const approveMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !current) throw new Error("no project");
			const executions = currentExecQuery.data ?? [];
			const exec = executions[executions.length - 1];
			if (
				!exec?.output_artifact_id ||
				exec.output_artifact_version == null ||
				!exec.output_sha256
			) {
				throw new Error("current stage has no artifact pin");
			}
			return approveStage(session, projectId, currentPath, {
				artifact_id: exec.output_artifact_id,
				artifact_version: exec.output_artifact_version,
				artifact_sha256: exec.output_sha256,
			});
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const loadError = [
		projectQuery.error,
		stagesQuery.error,
		vmsQuery.error,
		handoffsQuery.error,
		historyQuery.error,
		escalationsQuery.error,
		currentExecQuery.error,
	].find(Boolean);

	const vms = vmsQuery.data ?? [];
	const handoffs = handoffsQuery.data ?? [];
	const escalations = escalationsQuery.data ?? [];
	const currentExecs = currentExecQuery.data ?? [];

	const terraformPlan = useMemo(() => {
		const exec = currentExecs[currentExecs.length - 1];
		const out = exec?.stage_output as
			| {
					terraform_plan?: {
						artifact_id?: string;
						sha256?: string;
						version?: number;
						plan_sha256?: string;
					};
			  }
			| undefined;
		const plan = out?.terraform_plan;
		if (!plan?.artifact_id || !plan.sha256) return undefined;
		return {
			artifact_id: plan.artifact_id,
			sha256: plan.sha256,
			version: plan.version,
			plan_sha256: plan.plan_sha256,
		};
	}, [currentExecs]);

	const terraformActionGranted = useMemo(() => {
		if (!terraformPlan) return false;
		const approvals = historyQuery.data?.approvals ?? [];
		return approvals.some(
			(a) =>
				a.approval_type === "ACTION" &&
				a.action === "terraform_apply" &&
				a.status === "GRANTED" &&
				a.artifact_id === terraformPlan.artifact_id &&
				a.payload_sha256.toLowerCase() === terraformPlan.sha256.toLowerCase(),
		);
	}, [historyQuery.data?.approvals, terraformPlan]);

	const approveTerraformMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !terraformPlan || !projectQuery.data) {
				throw new Error("no terraform plan");
			}
			const scope = projectQuery.data.vms.map((v) => v.source_vm_id);
			if (scope.length !== 2) throw new Error("project must have two VMs");
			return approveAction(session, projectId, "terraform_apply", {
				payload_ref: terraformPlan.artifact_id,
				payload_sha256: terraformPlan.sha256,
				payload_version: terraformPlan.version,
				resource_scope: scope,
			});
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const provisionMutation = useMutation({
		mutationFn: async () => {
			if (!projectId || !terraformPlan || !projectQuery.data) {
				throw new Error("no terraform plan");
			}
			const scope = projectQuery.data.vms.map((v) => v.source_vm_id);
			return executeAction(session, projectId, "terraform_apply", {
				payload_ref: terraformPlan.artifact_id,
				payload_sha256: terraformPlan.sha256,
				payload_version: terraformPlan.version,
				resource_scope: scope,
			});
		},
		onSuccess: async () => {
			setActionError(null);
			await invalidate();
		},
		onError: (err) => setActionError(errorMessage(err)),
	});

	const value = useMemo<ConsoleValue>(
		() => ({
			session,
			project: projectQuery.data,
			stages,
			vms,
			handoffs,
			escalations,
			history: historyQuery.data,
			current,
			currentExec: currentExecs[currentExecs.length - 1],
			loading: enabled && (projectQuery.isLoading || stagesQuery.isLoading),
			busy:
				createMutation.isPending ||
				startMutation.isPending ||
				retryMutation.isPending ||
				approveMutation.isPending ||
				approveTerraformMutation.isPending ||
				provisionMutation.isPending,
			error: actionError || (loadError ? errorMessage(loadError) : null),
			refresh: invalidate,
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
			approveCurrent: async () => {
				await approveMutation.mutateAsync();
			},
			approveTerraform: async () => {
				await approveTerraformMutation.mutateAsync();
			},
			provisionTerraform: async () => {
				await provisionMutation.mutateAsync();
			},
			terraformPlan,
			terraformActionGranted,
		}),
		[
			session,
			projectQuery.data,
			projectQuery.isLoading,
			stages,
			stagesQuery.isLoading,
			vms,
			handoffs,
			escalations,
			historyQuery.data,
			current,
			currentExecs,
			enabled,
			createMutation.isPending,
			startMutation.isPending,
			retryMutation.isPending,
			approveMutation.isPending,
			approveTerraformMutation.isPending,
			provisionMutation.isPending,
			actionError,
			loadError,
			invalidate,
			queryClient,
			createMutation,
			startMutation,
			retryMutation,
			approveMutation,
			approveTerraformMutation,
			provisionMutation,
			terraformPlan,
			terraformActionGranted,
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

export { STAGES };
