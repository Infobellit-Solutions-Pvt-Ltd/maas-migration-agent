# **MAAS MIGRATION PLATFORM** 

## **Orchestration Layer & Migration Execution Layer** 

Phase 1 Architecture and Technical Design 

_Version 1.2  |  01 December 2026  |  Status: Design baseline (A/B confirmed; Archify-ready)_ 

Design objective: evolve the existing Go-based MaaS migration application into a durable, tenant-isolated, approval-governed, two-VM migration workflow with five coordinated agents and deterministic execution services. 

## **Document Control** 

|**Property**|**Value**|
|---|---|
|Document|Orchestration Layer & Migration Execution Layer —<br>Phase 1 Design|
|Version/date|1.2/01 December 2026|
|Status<br>i|Architecture baseline based on decisions 1–96, review<br>resolutions R1–R9,and confirmed decisions A/B|
|Implementation language|Go|
|Agent framework|CloudWeGo Eino|
|Persistence|PostgreSQL as the solepersistence system|
|Target workflow|Two-VM migration from IBM Classic to IBM Cloud VPC<br>usingMMM|
|Execution modes|Guided and Autonomous; selected once per project and<br>immutable for thatproject<br>i|
|Operator interface|Dedicated operator console backed by Orchestration<br>APIs|
|Audience|Engineering, architecture, security, QA and release<br>reviewers|



## **Revision and Decision Notes** 

This document consolidates the architecture decisions made during the design discussion. It distinguishes (1) verified current-repository facts, (2) decisions explicitly selected for the future architecture, and (3) proposed implementation contracts/examples. The examples are normative design proposals, not claims that these tables, APIs or structs already exist. 

- Decision 92 supersedes the earlier guided-only decision: both Guided and Autonomous modes are in Phase 1. 

- Decision 93 defines Autonomous as automatic progression through validated agent stages, while provisioning, MMM migration initiation and cutover remain explicitly approval-gated. 

- Decision 94 fixes execution mode for the lifetime of a project. Switching modes is deferred. 

- Decision 95 confirms invalid agent output stops the workflow and requires operator intervention; no autonomous self-correction/re-execution. 

- Decisions 90–91 define tenant-wide incident freeze and platform-administrator release. These are included as a cross-cutting security control. 

- Review resolution R1: Guided requires human stage approval; Autonomous advances after schema/policy acceptance only. Protected mutations always require action approval. 

- Review resolution R2: Migration Execution Agent owns readiness validation workflow; deterministic Go tools execute checks. 

- Review resolution R3: Migration Execution Agent owns cutover coordination and reporting; Orchestrator enforces approval; Cutover Integration Service executes. 

- Review resolution R4: Diagnosis is a Migration Execution Agent sub-capability, not a sixth agent. 

- Review resolution R5: Unsupported changes use a PostgreSQL-backed engineering escalation workflow; external ticketing is deferred. 

- Review resolution R6: Operator visibility is delivered by a dedicated operator console, not Grafana and not the current loopback workspace alone. 

- Review resolution R7: A concrete Phase 1 role × permission matrix is part of this design. 

- Review resolution R8: Target Design authors security-group policy; Migration Execution implements the approved policy in Terraform. 

- Review resolution R9: Cutover Integration Service remains an adapter abstraction; the concrete external cutover provider is still to be designed. 

- Decision A (confirmed): Cutover is still to be designed. Phase 1 keeps the CutoverProvider adapter and a mock provider for workflow/recovery testing; production cutover is a later design/integration item. 

- Decision B (confirmed): Discovery must collect application port/protocol and VM-to-VM communication requirements before Target Design authors the security-group policy. 

## **1. Executive Summary** 

The Phase 1 target is a durable orchestration and migration execution system for a project containing two VMs. Five agents participate in a strictly ordered workflow: Discovery → Source Design → Profile Mapping → Target Design → Migration Execution. A central Orchestrator owns project state, agent execution state, approvals, authorization decisions, handoffs and workflow transitions. Agents propose structured outputs; they do not own workflow state and cannot authorize their own actions. 

The system supports two project-level execution modes. Guided mode requires an operator approval after every stage before the next stage can begin. Autonomous mode automatically advances through successful, schema-valid and policy-eligible agent stages within the project's pre-authorized scope. In both modes, high-impact external actions—Terraform provisioning, MMM migration initiation and cutover—require explicit operator approval bound to the exact action and immutable payload version. Autonomous mode does not expand permissions and does not allow agents to approve their own external actions. 

The Migration Execution Agent owns the migration lifecycle workflow: Terraform preparation and execution coordination, MMM initiation and monitoring coordination, failure diagnosis and recovery recommendations, readiness validation coordination, cutover proposal and outcome interpretation. Deterministic Go tools and integration services perform cloud, MMM, validation and cutover operations behind a centralized Go Tool Gateway. Credentials never enter agent context. PostgreSQL is the durable system of record for workflow state, approvals, artifacts, attempts, observations, locks, escalations, audit history and reports. 

Operators interact through a dedicated operator console backed by Orchestration APIs. Grafana remains engineering/operations observability and is not the primary approval or migration-workflow interface. The architecture uses at-least-once background task delivery with idempotency and reconciliation rather than claiming exactly-once execution across PostgreSQL and external systems. Uncertain external outcomes block conflicting work until actual state is established. 

## **2. Scope and Non-Goals** 

### **2.1 Phase 1 scope** 

- Maintain project context for a two-VM migration and persist each agent stage output and execution history. 

- Coordinate all five agents in the defined sequence and track every handoff. 

- Provide Guided and Autonomous project modes with distinct stage progression rules. 

- Enforce RBAC (concrete role × permission matrix), tenant data isolation, credential separation and engineer escalation for unsupported changes. 

- Provide a dedicated operator console showing project status, per-VM migration status, stage/handoff history, approvals, recovery and reports. 

- Generate Terraform for one VPC, one subnet, one security group (implementing approved Target Design policy) and two VSIs; present the proposed plan for review and provision only after approval and within approved scope. 

- Initiate MMM migration independently for each VM, monitor each migration, diagnose failures (as an MEA sub-workflow) and support controlled operator-approved retries. 

- Own readiness validation for both VSIs: Migration Execution Agent coordinates boot, connectivity and application checks executed by deterministic Go tools; present readiness and recovery information. 

- Coordinate cutover: prepare proposal and interpret outcome; Orchestrator enforces eligibility and approval; Cutover Integration Service executes via a configured provider adapter. 

- Produce saved stage outputs, reviewed Terraform, migration status, approval history and validation reports. 

- Demonstrate the complete two-VM workflow for Phase 1 release acceptance, noting that production cutover depends on identifying the real cutover provider. 

### **2.2 Explicit non-goals / deferred** 

- Changing execution mode during an active project; mode switching is deferred to a later release. 

- Unrestricted autonomous infrastructure changes, autonomous approval, or autonomous cutover. 

- An external workflow engine, message broker or separate object store; PostgreSQL is used for durable tasks and artifacts. 

- Automatic retries of failed or uncertain external mutations. Retries are operator-directed. 

- Automatic rollback of cutover or migration operations. 

- Direct agent-to-agent communication or direct agent access to IBM Cloud/MMM. 

- Adding MCP as the internal tool transport. The chosen internal interface is native Go; Eino agents call tools through the Go Tool Gateway. 

- A sixth Diagnosis Agent. Diagnosis is a Migration Execution Agent sub-capability. 

- External ticketing (Jira/ServiceNow) as a Phase 1 dependency; internal escalation records may later link to tickets. 

- Treating the current loopback chat workspace as the final multi-tenant operator interface. 

- Claiming a specific production cutover system/API until that provider is identified and verified. 

- Expanding Discovery beyond inventory plus the Phase 1 communication evidence required for securitygroup policy (ports/protocols and VM-to-VM paths). Broader dependency graph or deep application introspection remains separately scoped. 

## **3. Current-State Baseline and Target-State Delta** 

### **3.1 Verified current application** 

The supplied MMA_doc.md describes the current maas-migration-agent repository. It is a Go module using Go 1.26.5 and CloudWeGo Eino v0.9.22 Compose graphs. Current Discovery, Source Design, Profile Mapping and Target Design stages use fixed graphs and deterministic Go rules; the current design path does not call an LLM. The local workspace is a loopback net/http server, while individual CLI commands execute one stage and exit. Saved files form the handoff between command invocations. 

|**Current component**|**Verified behavior/ limitation**|
|---|---|
|Discovery|**i i**<br>Reads IBM Classic inventory and Resource Controller<br>service-instance registration. Credential remains in<br>integration service, outside the Eino graph. Ten<br>inventory categories; several detailed<br>dependency/network categories are not collected.|
|Source Design|Builds local topology and Draw.io artifact; does not call<br>IBM.|
|Profile Mapping|Uses embedded workbook catalogs (94 VSI rows, 214<br>bare-metal rows); proposals require review.|
|Target Design|Produces two VPC design options and SVG/report<br>artifacts. Security policy is deferred (D5/D6); a diagram<br>does not mean traffic is allowed. Phase 1 target requires<br>Target Design to author security-group policy.|
|Landing-zone capture|Captures a local request; does not call IBM or prove that<br>captured names still match design.|
|Terraform provision|Optional CLI flow uses isolated IBM CLI home, Terraform<br>init/validate/plan and exact apply plus plan SHA-256<br>confirmation. Existing allowlist creates VPC, subnet,<br>address prefix and deny-all network ACL. It does not<br>create VSIs or migrate workloads. Phase 1 expands the<br>reviewed allowlist to VPC, subnet, security group and<br>two VSIs.|
|MMM|Current active stage commands do not call the retained<br>MMM client. Root rmm/, services/, handlers/ and<br>models/ are retained reference code, not part of the<br>active stagepath.|
|Persistence/security|i<br>No database and no authenticated approval service in<br>current build. Files are local outputs, generally mode<br>0600;Terraform state is not served to browser.|



### **3.2 Target-state additions** 

The target architecture adds PostgreSQL-backed multi-tenant workflow state, authenticated approval and authorization services, durable task dispatch, versioned artifact storage, five-agent orchestration, a dedicated operator console, engineering escalation records, dedicated MMM/cutover/validation integrations, per-VM migration records, deterministic validation tools, recovery controls, audit history and reporting. These are proposed capabilities and must not be represented as already implemented. 

### **3.3 MMM evidence boundary** 

The supplied repository inspection indicates a retained reference RMM client can submit host sync and receive an MMM jobid, and can observe a migration using host/wave/log queries. The reference code is not wired into current stage commands. No webhook/callback, MMM-side idempotency key or cancellation operation was found in the inspected code. The app-level migration reference has idempotency for its own API, but that does not make the external MMM command exactly-once. Appliance durability and live appliance behavior remain unverified. Therefore the design uses polling, per-VM job tracking and reconciliation before any retry after an uncertain submission. 

## **4. Architecture Overview** 

Operator Console (authenticated) | v Authentication + Tenant Context + RBAC PDP | v Orchestrator (authoritative workflow owner) |-- Project / mode / stage state |-- Approval & policy evaluation 

- |-- Agent execution coordinator (Eino) 

- |-- Handoff validation and persistence 

- |-- Engineering escalation records |-- PostgreSQL task dispatcher | +--> Discovery Agent +--> Source Design Agent +--> Profile Mapping Agent +--> Target Design Agent +--> Migration Execution Agent |-- Terraform / MMM / Diagnosis / Validation / Cutover workflows v 

Go Tool Gateway | +--> IBM Integration Service (Classic / VPC / Terraform) +--> MMM Integration Service +--> Validation Tools (boot / connectivity / service / application) +--> Cutover Integration Service -> CutoverProvider adapter 

#### Other deterministic services: Reporting Service 

#### PostgreSQL: workflow, approvals, artifacts, tasks, attempts, locks, 

observations, escalations, audit, snapshots and reports. 

Observability: Fluent Bit collector -> OpenTelemetry metrics/traces/logs; Prometheus/Grafana/Loki. 

### **4.1 Architectural ownership** 

|**Component**|**Owns**<br>l|**Must not do**|
|---|---|---|
|Orchestrator|Project/workflow state, mode, stage<br>progression, approvals, agent<br>execution records, handoffs,<br>escalations, task creation and<br>recoverydecisions<br>i|Delegate authority to agents; infer<br>success from an agent's claim<br>without validation<br>i|
|Agents<br>i i|Reasoning, stage-specific<br>proposal/report generation,<br>workflow coordination within their<br>stage,interpretation of evidence<br>i  l|Change authoritative state, approve<br>actions, hold credentials or bypass<br>Tool Gateway<br>i|
|Migration Execution Agent|Migration lifecycle workflows:<br>Terraform coordination, MMM<br>coordination, diagnosis, readiness<br>validation coordination, cutover<br>proposal and outcome<br>interpretation|Approve cutover or mutations;<br>execute cloud/MMM/cutover calls<br>directly; override deterministic tool<br>results|
|Tool Gateway|Central enforcement at tool<br>boundary; tenant, actor, agent,<br>scope, approval and lock checks;<br>audit invocation|Implement cloud business<br>workflows itself or expose raw<br>credentials|
|IBM / MMM / Cutover integration<br>services|Deterministic external API calls,<br>credential use, request validation,<br>response normalization and<br>reconciliation|Make workflow progression or<br>approval decisions|
|Validation tools|Deterministic boot, connectivity,<br>service and application observations|Let an agent override failed<br>mandatorychecks|
|PostgreSQL|Durable system of record including<br>escalations|Be treated as an exactly-once<br>coordinator for external side effects|
|Operator console<br>i|i<br>Operator-facing project, approval,<br>VM status,escalation and report UX|f<br>Replace Grafana for infra telemetry;<br>bypass API authorization<br>t i|
|Reporting Service|Build reproducible PDF/JSON reports<br>frompersisted snapshots|Use agent-written narrative as<br>authoritative evidence|



### **4.2 Design principles** 

- Centralized orchestration with decentralized specialist reasoning, not decentralized workflow ownership. 

- Distinguish capability ownership, technical execution and approval authority. 

- Strict, versioned contracts at every agent boundary. 

- Human approval is a separate authorization event, not a prompt instruction. 

- External mutations are executed by deterministic Go integrations, never directly by an agent. 

- Every important artifact and approval is versioned and bound to a checksum. 

- At-least-once task delivery; idempotent processing; reconcile before replaying uncertain external operations. 

- Per-VM execution and validation state, with a project-level aggregate for cutover. 

- Least-privilege context and tools; credentials stay inside integration services. 

- Operational telemetry is separate from business execution and audit history. 

## **5. Project and Workflow Model** 

### **5.1 Project context** 

A project represents one customer tenant's migration engagement. For Phase 1 it has exactly two selected source VMs, each represented by a stable internal resource record. The project contains source inventory snapshot references, selected VM identities, design outputs, mapping results, target design (including security-group policy), Terraform artifact versions, provisioning attempts, two independent migration records, validation reports, cutover records, approvals, escalations and final reports. 

### **5.2 Project execution mode** 

In Guided mode, the Orchestrator must wait for explicit operator approval before advancing to the next stage. In Autonomous mode, the Orchestrator may automatically advance after successful schema validation and policy checks, provided the next stage remains within the project's pre-authorized scope. All protected external mutations remain subject to explicit action approval. 

|**Control**<br>i|**Guided**|**Autonomous**|
|---|---|---|
|Stage output schema validation<br>i|Required|Required|
|Stage eligibility/policyvalidation<br>t|Required|Required|
|Human approval after everystage<br>i|Required|Not required|
|Automatic progression to next valid<br>stage|No|Yes|
|Terraformprovisioningapproval<br>i ii|Required|Required|
|MMM migration initiation approval|Required|Required|
|Cutover approval<br>i|Required|Required|
|Unauthorized action blocked|Yes|Yes|



Two approval kinds must not be conflated: (1) stage acceptance — whether an agent's output is schemavalid and policy-eligible for handoff; (2) human stage approval — whether an operator has explicitly reviewed and approved that output. Guided requires both. Autonomous uses stage acceptance for progression and still requires human action approvals for protected mutations. 

Mode is selected at project creation and immutable for that project's lifecycle in Phase 1. A new project can select a different mode. Switching mid-project is deferred. The selected mode is configuration, not an authorization grant. 

### **5.3 Stage state model** 

|**State**|**Meaning**|
|---|---|
|NOT_STARTED|Stage has not been scheduled.|
|READY|Required predecessor output is accepted and the stage<br>can be scheduled.|
|RUNNING|Agent execution is active.<br>t|
|OUTPUT_SUBMITTED|Agent has submitted a candidate output; it is not yet<br>trusted.|



|VALIDATION_FAILED|Output failed schema or invariant validation.|
|---|---|
|AWAITING_APPROVAL|Valid output is awaitingstage approval in Guided mode.|
|APPROVED|Operator approved the exact stage output version.|
|COMPLETED|Stage is accepted and eligible for downstream<br>progression.|
|FAILED|Execution failed;operator review is required.|
|BLOCKED_ESCALATION|Unsupported change or engineering escalation blocks<br>progression until resolved.|
|RECOVERY_REQUIRED|An external outcome or resource state is uncertain;<br>affected operations are blocked.|



The state machine is authoritative in Orchestrator. Agents may submit completion payloads but cannot write stage state directly. In Autonomous mode, successful schema and policy validation is sufficient for stage progression; this does not mean the operator has approved external actions. 

### **5.4 Stage progression** 

Project created (mode fixed) 

- -> Discovery 

- -> Source Design 

- -> Profile Mapping 

- -> Target Design (includes security-group policy authoring) 

- -> Migration Execution 

- -> Target provisioning approval + execution 

- -> Per-VM MMM migration approval + execution 

- -> Per-VM readiness validation (MEA-owned; tools execute) 

- -> Project cutover proposal (MEA) 

- -> Project cutover approval (operator via Orchestrator) 

- -> Cutover execution (Cutover Integration Service) 

- -> Post-cutover verification 

- -> Project COMPLETED 

The five-agent sequence remains the logical stage order. Validation, provisioning, polling, diagnosis and cutover are MEA-coordinated activities executed by deterministic services and tools under Orchestrator authority. 

## **6. Agent Responsibilities and Contracts** 

|**Agent**|**Responsibilities**|**Inputs**|**Outputs**|
|---|---|---|---|
|Discovery Agent|Interpret collected source<br>inventory, identify<br>evidence gaps, normalize<br>findings and produce<br>discovery-stage result.<br>Collection remains in<br>deterministic IBM<br>integration service. Must<br>collect application<br>port/protocol and VM-to-<br>VM communication|Project scope, source<br>inventory snapshot,<br>selected VM identities,<br>discovery policy version.|Versioned discovery<br>result, resource/evidence<br>references including<br>required<br>traffic/communication<br>evidence, warnings,<br>blockers, completeness<br>and source snapshot hash.|



||requirements needed for<br>later security-group policy<br>authoring.|||
|---|---|---|---|
|Source Design Agent|Create source<br>topology/design from<br>accepted discovery<br>evidence.|Accepted discovery output<br>and source snapshot<br>references.|Source design artifact,<br>topology, relationships,<br>assumptions, unresolved<br>evidence and artifact<br>checksum.|
|Profile Mapping Agent|Map source compute<br>profiles to target catalog<br>candidates; expose<br>confidence and review<br>requirements.|Accepted source design,<br>catalog<br>version/fingerprint,<br>selected VM set.|Per-VM mapping proposal,<br>catalog fingerprint,<br>rationale, exclusions and<br>review flags.|
|Target Design Agent|Generate target<br>VPC/network design<br>options and requirements;<br>author proposed security-<br>group policy from<br>Discovery-collected<br>port/protocol and VM-to-<br>VM communication<br>evidence; identify<br>unsupported<br>security/network<br>requirements and raise<br>engineering escalations<br>when evidence is<br>insufficient. Must not<br>invent permissive rules<br>when Discovery traffic<br>evidence is missing.|Accepted source design<br>(including<br>communication/traffic<br>evidence), accepted<br>profile mapping, target<br>requirements and IBM<br>region/zone context.|Target design,<br>network/resource<br>specification, security-<br>group policy artifact,<br>Terraform input model,<br>blockers, escalations.|
|Migration Execution Agent|Own migration lifecycle<br>workflows: Terraform<br>preparation/coordination,<br>MMM<br>initiation/monitoring<br>coordination, diagnosis<br>and recovery<br>recommendations,<br>readiness validation<br>coordination, cutover<br>proposal and outcome<br>interpretation. Does not<br>approve actions or call<br>protected APIs directly.|Approved stage outputs,<br>approved security-group<br>policy, scoped resource<br>data, approved tool set,<br>migration observations<br>and validation tool results.|Terraform proposal<br>metadata, execution<br>interpretation, diagnosis<br>report, per-VM readiness<br>report, cutover<br>proposal/outcome<br>interpretation and<br>required approvals.|



### **6.1 Migration Execution Agent internal workflows** 

Phase 1 keeps exactly five agents. Diagnosis is not a sixth agent. Within Migration Execution Agent, distinct execution types/sub-workflows share the same agent identity but have their own schemas and history: 

Migration Execution Agent | +-- Migration Workflow 

+-- Diagnosis Workflow +-- Validation Workflow +-- Cutover Workflow 

### **6.2 Common agent execution envelope** 

{ 

"schema_version": "agent-execution.v1", "execution_id": "uuid", "project_id": "uuid", "tenant_id": "uuid", "stage": "DISCOVERY", "agent_id": "discovery-agent", "workflow_type": "STAGE|DIAGNOSIS|VALIDATION|CUTOVER", "attempt": 1, "execution_mode": "GUIDED", "input_artifact_refs": ["artifact-uuid"], "context_ref": "context-snapshot-uuid", "allowed_tool_profile": "discovery-readonly.v1", "deadline": "RFC3339 timestamp", "trace_id": "trace-id" 

} 

Tenant and actor identifiers in this envelope are trusted only when populated by the Orchestrator from authenticated context. Agents cannot override them. Do not pass API keys, passwords, tokens, private keys or Terraform state into the envelope. 

### **6.3 Common agent result envelope** 

{ 

"schema_version": "agent-result.v1", "execution_id": "uuid", "agent_id": "discovery-agent", "status": "COMPLETED", "output_schema": "discovery-output.v1", "output_artifact_ref": "artifact-uuid", "output_sha256": "hex", "summary": "short operator-facing summary", "warnings": [], "blockers": [], "escalation_refs": [], "evidence_refs": [], "started_at": "RFC3339 timestamp", "completed_at": "RFC3339 timestamp" } 

The Orchestrator verifies the execution identity, tenant, stage, schema version, artifact ownership, checksum, required fields and domain invariants before accepting the output. Invalid output is rejected, 

retained for audit, and the execution is FAILED. It is not automatically sent back to the agent for selfcorrection. An operator must review and explicitly authorize another execution attempt. 

### **6.4 Handoff envelope** 

{ "schema_version": "stage-handoff.v1", "handoff_id": "uuid", "project_id": "uuid", "from_stage": "DISCOVERY", "to_stage": "SOURCE_DESIGN", "source_execution_id": "uuid", "source_output_artifact_id": "uuid", "source_output_version": 1, "source_output_sha256": "hex", "contract_schema": "discovery-output.v1", "validation_status": "VALID", "stage_approval_id": "uuid-or-null", "created_at": "RFC3339 timestamp" } 

Handoffs are Orchestrator-mediated. The downstream agent receives only approved/accepted artifacts and its stage-scoped context. No direct agent-to-agent calls are allowed. In Autonomous mode stage_approval_id may be null when human stage approval was not required; stage acceptance still requires Orchestrator validation. 

## **7. Approval and Authorization Model** 

### **7.1 Approval types** 

|**Approval type**|**Required when**|**Scope**|
|---|---|---|
|Stage approval<br>i|Every stage in Guided mode|Exact stage output version and<br>checksum.<br>i|
|Action approval|Terraform provisioning, MMM<br>migration initiation,<br>remediation/mutating action where<br>applicable,cutover<br>t|Exact action, target resource/VM<br>scope, payload version/checksum,<br>approver and timestamp.<br>i  i|
|Retry approval|Operator requests a retry after a<br>failed attempt or after reconciliation<br>establishes safe retry eligibility|Specific logical operation and new<br>attempt payload; reuse only when<br>immutable payload is identical and<br>existing approval explicitly covers<br>retry.|
|Cutover approval|Both VMs have READY pre-cutover<br>validation and consolidated proposal<br>is available|Project-level cutover payload and<br>both VM readiness evidence<br>references.|



### **7.2 Approval binding** 

An approval is bound to project, tenant, action, target scope, exact payload version, payload SHA-256, approver identity, approval timestamp and approval type. A payload change invalidates the approval for 

the changed payload. An approval may be reused for a retry only when the payload is byte-for-byte/semantically immutable as defined by canonical serialization and the approval explicitly covers that retry. The system must reconcile external state before attempting a retry after an uncertain outcome. 

### **7.3 Policy decision and enforcement** 

A centralized authorization component is the policy decision point. Enforcement occurs at API, Orchestrator, worker and Tool Gateway/integration boundaries. Agents can request actions but cannot authorize themselves. Every mutating Tool Gateway invocation queries PostgreSQL for the authoritative approval record; if the approval database is unavailable, the operation fails closed. Read-only access may continue only where authorization can still be established safely. 

### **7.4 RBAC and tenant isolation** 

All tenant-owned rows carry tenant_id. PostgreSQL Row-Level Security (RLS) enforces tenant isolation at the database boundary. Tenant identity must be derived from authenticated request/worker context, never from agent-supplied input. Every worker transaction must set tenant context and clear/reset it safely before a pooled connection is reused. 

#### **Phase 1 roles:** 

- Project Operator — initiates and monitors migration projects, reviews outputs and requests actions. 

- Approver — approves stage outputs and protected actions within authorized scope. 

- Tenant Administrator — manages tenant users, roles and project access. 

- Engineer — investigates unsupported configurations and resolves engineering escalations. 

- Platform Administrator — manages platform-level operations and tenant-wide security incidents. 

- Read-only Auditor — views authorized project records, approvals and execution history. 

Legend for the matrix below: ✓ allowed, — not allowed, S only within assigned scope. S* means only when the platform administrator has explicitly been granted the relevant approval authority under governance policy. Administrative access must not automatically imply permission to approve customer business actions. 

|**Operation**|**Operator**|**Approver**|**Tenant**<br>**Admin**|**Engineer**|**Platform**<br>**Admin**|**Auditor**|
|---|---|---|---|---|---|---|
|Create<br>migration<br>project|✓|—|✓|—|✓|—|
|View project<br>status|S|S|S|S|✓|S|
|Review agent<br>output|S|S|S|S|✓|S|
|Approve<br>stage output|—|S|—|—|S*|—|
|Approve<br>Terraform<br>provisioning|—|S|—|—|S*|—|
|Approve<br>MMM<br>initiation|—|S|—|—|S*|—|
|Approve|—|S|—|—|S*|—|



|cutover|||||||
|---|---|---|---|---|---|---|
|Request<br>controlled<br>retry|✓|S|—|S|✓|—|
|Resolve<br>engineering<br>escalation|—|—|—|S|✓|—|
|Manage<br>tenant users<br>and roles<br>t|—|—|S|—|✓|—|
|Lift tenant-<br>wide security<br>freeze|—|—|—|—|✓|—|
|View audit<br>history|S|S|S|S|✓|S|



#### **Enforcement rules:** 

- An agent is not a human role and cannot approve its own actions. 

- Tenant administrators do not automatically gain access to other tenants. 

- Project operators cannot modify the authorization policy. 

- Engineers can resolve technical issues but cannot bypass action approvals. 

- Auditors cannot mutate workflow or infrastructure. 

- Platform administrators can manage platform security, but customer action approval remains governed by explicit delegated authority. 

Identity-provider integration and user provisioning are implementation details specified during build; the role × permission matrix above is a Phase 1 design requirement and must be testable. 

### **7.5 Credential boundary** 

- IBM/SoftLayer and MMM credentials are stored and retrieved only by trusted integration services. 

- Credentials must not be included in agent prompts, Eino state, tool results, artifact JSON, logs, traces or browser responses. 

- Tool Gateway passes scoped operation parameters to integrations; integrations resolve credentials internally. 

- Logs redact authorization headers, tokens, passwords, private keys, API keys, Terraform sensitive values and sensitive source inventory fields. 

- Terraform state and sensitive plan material are never exposed to the browser or agent context. 

## **8. Tool Gateway and Eino Integration** 

### **8.1 Internal tool model** 

The chosen internal tool interface is native Go. Eino agents receive narrowly scoped tool definitions backed by Go interfaces. The Tool Gateway is the only route to protected operations. MCP is not added as an internal runtime transport in Phase 1. 

type ToolRequest struct { TenantID      string ProjectID     string ExecutionID   string AgentID       string ToolName      string ResourceIDs   []string PayloadRef    string PayloadSHA256 string Arguments     json.RawMessage } type ToolResult struct { InvocationID string Status       string ResultRef    string ErrorCode    string } type Tool interface { Name() string InputSchema() []byte Invoke(ctx context.Context, req ToolRequest) (ToolResult, error) } type ToolGateway interface { Invoke(ctx context.Context, req ToolRequest) (ToolResult, error) 

} 

The snippet is an interface sketch, not a complete production API. In production, tenant and actor identity should be carried in a trusted authorization context rather than trusted from an agent-constructed request. The Gateway resolves identity and permissions from the Orchestrator execution record. 

### **8.2 Gateway enforcement sequence** 

1. Authenticate caller/service identity and resolve trusted tenant/project/execution context. 

2. Verify agent is currently executing an authorized stage/workflow for the project. 

3. Check tool allowlist and stage-scoped permissions. 

4. Validate resource scope and acquire the resource lock for conflicting operations. 

5. For mutations, load and validate the approval record against action, scope, payload version and checksum. 

6. Reject mutations if approval storage is unavailable or any check fails. 

7. Dispatch to the appropriate deterministic integration service or validation tool. 

8. Persist invocation request metadata, outcome, evidence reference and audit event; never persist secrets. 

9. Release lock only when operation state is known safe; otherwise preserve recovery block. 

### **8.3 Tool permission profiles** 

|**Profile**|**Allowed examples**|**Forbidden examples**|
|---|---|---|
|**i**<br>Discovery read-only|Read Classic inventory, Resource|Provision, modify, delete, migrate,|
||Controller registrations,source|cutover.|



||metadata.|i  i|
|---|---|---|
|Design read-only<br>i|Read accepted<br>inventory/design/mapping artifacts<br>and local catalogs.|Cloud mutation or credential<br>retrieval.|
|Migration prepare|Build Terraform input from<br>approved design/security-group<br>policy, inspect approved artifacts,<br>prepare MMM request, inspect<br>status.|Direct Terraform apply, direct MMM<br>host sync, cutover.|
|Validation tools|Boot, connectivity, service and<br>application check tools for scoped<br>VSIs.<br>i|Modify infrastructure, invent check<br>outcomes, approve readiness.|
|Diagnosis read-only|Read MMM observations/logs,<br>provisioning outcomes, VSI state,<br>connectivityand application checks.|Modify infrastructure, retry, change<br>status, alter approved artifacts.|
|Approved mutation|A single exact approved<br>provisioning/migration/remediation<br>/cutover action through the<br>correspondingservice.|Any action outside approved<br>payload, scope or version.|



## **9. Persistence and Data Model** 

PostgreSQL is the sole persistence system. Relational columns/tables hold workflow state, approvals, attempts, handoffs, escalations and metadata; JSONB holds structured agent inputs/outputs and validation results; BYTEA stores binary artifacts such as Terraform files, diagrams and PDF reports. Large artifact bytes are not copied into every report snapshot; snapshots reference immutable artifact versions. 

### **9.1 Core entities** 

|**Entity / table(proposed)**|**Key fields andpurpose**|
|---|---|
|tenants|id,status, policy_version;tenant boundaryroot.|
|users / memberships / roles|identity mapping and tenant-scoped roles; backed by<br>external identity provider where available.|
|projects|id, tenant_id, project_version, status, execution_mode,<br>source_scope,target_scope,created_by.|
|project_vms|id, tenant_id, project_id, source_vm_id, target_vsi_id,<br>per-VM lifecycle state.|
|stages<br>i|id, project_id, stage_type, state, current_execution_id,<br>accepted_output_artifact_id.<br>l|
|agent_executions<br>i|id, project_id, stage_id, agent_id, workflow_type,<br>attempt_no, state, schema versions, input/output refs,<br>timestamps,errors.|
|artifacts|id, tenant_id, project_id, kind, version, content_type,<br>sha256, size, storage_kind, bytea/jsonb payload,<br>created_by.|
|handoffs|id, project_id, from/to stage, source execution,<br>artifact/version/checksum,approval ref,status.|
|approvals|id, tenant_id, project_id, approval_type, action,<br>resource_scope, payload_version, payload_sha256,<br>approver,status,timestamp.|
|engineering_escalations|i<br>id, tenant_id, project_id, source_stage, affected<br>resources,category,description,reason,evidence,|



|t|proposed_resolution, assigned role, status,<br>engineer_decision,resolution artifact.<br>t i|
|---|---|
|tasks / task_attempts|durable work queue and per-attempt execution history;<br>lease owner,expiry,status,errors.|
|resource_locks|tenant_id, resource_id, owner, lease expiry,<br>fencing_token,associated execution/operation.|
|migration_records / migration_attempts|one logical migration per VM, multiple immutable<br>attempts,MMMjob IDper attempt.|
|migration_observations|tt<br>observation ID, vendor raw status/evidence, normalized<br>status,conflict information,observed_at.|
|validation_runs / validation_checks|l i<br>per-VM readiness and post-cutover checks, status,<br>evidence and report refs; tool results are authoritative<br>observations.|
|cutover_records / cutover_attempts|i<br>project-level cutover proposal, approval, provider<br>operation id,result and reconciliation.|
|audit_events|actor, tenant, action, target, decision, reason,<br>correlation IDs,timestamp.|
|report_snapshots / report_versions / report_attempts|ii<br>consistent snapshot, immutable PDF/JSON outputs and<br>generation history.|



### **9.2 Artifact model** 

Every artifact is immutable once accepted. New content creates a new version. Store canonical SHA-256, schema/version, tenant/project/stage/execution provenance, creation timestamp and sensitivity classification. Store structured content as JSONB and binary content as BYTEA. Artifact references are tenant-scoped and authorization-checked on every read. Terraform state and sensitive plan material require stricter access than operator-facing plans/reports. Security-group policy artifacts are versionmatched to target design and Terraform payloads. 

### **9.3 Project versioning** 

Increment project_version on meaningful business-state changes: stage completion/output acceptance, handoff acceptance, provisioning outcomes, migration attempt creation/outcome, diagnosis/recovery records, validation outcomes, approval decisions, escalation create/resolve and cutover/post-cutover outcomes. Routine polling timestamps, monitoring counters and low-level telemetry do not increment project_version. 

### **9.4 Report snapshot consistency** 

When generating a report, construct a consistent report-ready snapshot in a read-only PostgreSQL REPEATABLE READ transaction, recording project_version and snapshot timestamp. Persist JSONB snapshot plus references to source rows/artifact versions. Generate PDF and JSON from that snapshot only. Every report generation creates a new immutable report version; failed generation attempts are retained. Report generation runs as an independent background task and never blocks migration progression. 

## **10. Durable Background Execution** 

### **10.1 Task queue** 

Use a PostgreSQL-backed task queue. Workers claim pending tasks transactionally with row locking (for example, SELECT … FOR UPDATE SKIP LOCKED), commit the claim, then perform network calls outside the database transaction. The system provides at-least-once task execution, not exactly-once external effects. 

### **10.2 Task lifecycle** 

|**State**|**Meaning**|
|---|---|
|PENDING|Task is eligible to be claimed.<br>i|
|RUNNING|Worker owns a valid lease and is executing.<br>i|
|WAITING_EXTERNAL|External system accepted a long-running operation; task<br>haspersisted external ID and awaits monitoring.<br>t|
|RETRY_PENDING|Operator explicitlyrequested another attempt.<br>i|
|COMPLETED|Task outcome is confirmed andpersisted.<br>i|
|FAILED|Known failure;no automatic retry.|
|RECOVERY_REQUIRED|Outcome is uncertain or resource state cannot be safely<br>established.|



### **10.3 Lease and worker recovery** 

A worker owns a renewable task lease. A separate Go goroutine renews the lease and detects ownership loss; loss signals cancellation to the execution goroutine. Cancellation does not prove an external call stopped. Long-running external work is split into initiation and monitoring tasks rather than holding a worker while waiting for the external operation. Each task has separate execution-attempt records. Worker crashes are recovered through lease expiry and reconciliation. 

### **10.4 Retry policy** 

No automatic retries for business mutations. A failed attempt is preserved; an operator reviews diagnostics and explicitly requests a new attempt. Before retrying an uncertain external operation, query the external system and reconcile actual state. Reuse approval only for the same immutable approved payload when the approval explicitly covers the retry. 

### **10.5 Resource locks and fencing** 

Use PostgreSQL-backed resource locks with renewable lease and monotonically increasing fencing token. Conflicting operations on the same VM/resource are rejected or deferred; independent resources can proceed concurrently within configured limits. The component performing a protected operation must enforce the fencing token where possible. A PostgreSQL lock alone cannot prevent an already-issued external IBM/MMM request from continuing. 

If a worker loses a lock, it stops issuing new calls and cancels local work. In-flight external operations are detached and monitored by external operation ID. If the external state cannot be reconciled, mark RECOVERY_REQUIRED and block the resource. Release of a blocked resource requires explicit operator approval after evidence is presented. 

## **11. Migration Execution Layer** 

### **11.1 Target provisioning** 

The Migration Execution Agent prepares and explains the Terraform proposal, converting the approved Target Design and approved security-group policy into Terraform configuration. A deterministic Go Terraform integration service validates the request and plan against an allowlist, stores the exact plan/artifact and computes its checksum. The Orchestrator presents the proposed changes to the operator (via the operator console) and obtains an action approval bound to the plan version/checksum, target scope and resource list. The Tool Gateway revalidates approval and scope immediately before execution. 

The Phase 1 target resource set is one VPC, one subnet, one security group and two VSIs. This is broader than the existing repository's currently documented allowlist, which only creates a VPC, subnet, address prefix and deny-all network ACL and does not create VSIs. The future Terraform module and plan policy must be extended and reviewed; do not assume current templates already implement the target set. Existing checkout documentation also notes the vsi-landing-zone-2 template directory is absent from that checkout. 

### **11.2 Provisioning workflow** 

Target Design accepted (includes security-group policy) 

- -> Generate Terraform inputs conforming to approved policy 

- -> Terraform fmt/init/validate/plan (isolated execution environment) 

- -> Parse plan and enforce resource/action allowlist 

- -> Reject plans that add permissions beyond approved security-group policy 

- -> Persist immutable plan + checksum + review summary 

- -> Operator reviews exact plan in operator console 

- -> Approval record bound to plan checksum/scope 

- -> Tool Gateway revalidates approval 

- -> Terraform apply 

- -> Persist outputs and external resource IDs 

- -> Reconcile / verify VPC, subnet, security group, VSI-1, VSI-2 

Any plan change after approval invalidates that approval. Provisioning is not considered complete merely because Terraform exits successfully; persisted resource IDs and actual cloud state must be reconciled. Interrupted/uncertain apply becomes RECOVERY_REQUIRED and is reconciled before another apply. 

### **11.3 Security-group policy authorship and implementation** 

Target Design Agent authors the proposed security-group policy from application/network requirements and Discovery evidence. Migration Execution Agent consumes that approved policy and ensures Terraform conforms to it. The Orchestrator ensures policy and Terraform artifacts are approved and version-matched. Validation tools later verify required communication paths actually work. 

|**Component**|**Responsibility**<br>i|
|---|---|
|Target Design Agent<br>i i|Determine required communication paths and propose<br>security-group rules; escalate when evidence is<br>insufficient. Must not silently generatepermissive rules.|
|Migration Execution Agent|Convert the approved policy into Terraform<br>configuration and validateproposed rules against the|



||approvedpolicyartifact.|
|---|---|
|Orchestrator|i<br>Ensure policy and Terraform artifacts are approved and<br>version-matched.|
|Terraform Integration Service|Enforce permitted resource/action scope and execute<br>the approvedplan.|
|Validation tools|Verifythat required communicationpaths actuallywork.|



#### **Phase 1 security-policy principles:** 

- No unrestricted inbound access from the internet. 

- No unrestricted inbound access between all project resources. 

- Permit only explicitly required application communication. 

- Restrict administrative access to approved management sources. 

- Keep the security-group policy associated with the target design and its version. 

- Any policy modification after approval requires a new design/payload version and applicable approval. 

- Do not hardcode arbitrary port numbers in the architecture; ports/protocols come from Discovery evidence. 

- Decision B (confirmed): Discovery collects application port/protocol and VM-to-VM communication requirements before Target Design authors security-group policy. 

- If Discovery cannot establish required traffic, Target Design flags a blocker or engineering escalation rather than inventing broad allow rules. 

|**Traffic**|**Phase 1policy**|
|---|---|
|**fi**<br>Internet → VSI|Deny by default; only explicitly justified public entry<br>points|
|VSI-1 → VSI-2|Allow onlyif application dependencyrequires it|
|VSI-2 → VSI-1|i<br>Allow onlyif application dependencyrequires it|
|Management → VSI|Restricted to approved management sources and<br>requiredports|
|VSI → required external services|Onlyrequired destinations andports|
|Unspecified traffic|ii<br>Denybydefault|



### **11.4 MMM integration service** 

A dedicated Go MMM Integration Service owns MMM credentials, request validation, migration initiation, observation polling and normalization. Migration Execution Agent does not call MMM directly. The Orchestrator validates approval and authorization; the integration service executes the external operation. 

### **11.5 Per-VM migration model** 

Create one logical migration record per VM. Each retry creates a new immutable migration attempt with its own MMM job ID, request payload/checksum, timestamps, status observations, logs/evidence references and diagnostic report references. There is no assumed MMM multi-VM batch ID. VM-1 and VM-2 are initiated and monitored independently, while the overall project remains blocked from cutover until both are READY. 

### **11.6 MMM submission safety** 

- Persist the logical migration and attempt before calling MMM. 

- Require explicit approval bound to the exact per-VM request payload and source/target scope. 

- Submit once through the integration service and persist returned MMM jobid immediately. 

- An MMM accepted response means the job was accepted, not that migration completed. 

- If submission times out or the response is lost before jobid persistence, do not resubmit host sync blindly. Reconcile via available host/job observations; if unresolved, mark RECOVERY_REQUIRED and block that VM. 

- Do not claim MMM supports idempotency keys or cancellation based on the inspected code. 

### **11.7 Monitoring and status normalization** 

Use periodic polling through the existing ObserveMigration(sourceName, jobID) capability where supported. Default polling interval is 30 seconds and configurable. A bounded worker pool polls due migrations; PostgreSQL row locking with SKIP LOCKED prevents duplicate polling across service instances. Poll schedule and last observation state are persisted. 

|**Normalized migration status**|**Meaning / handling**<br>i|
|---|---|
|PENDING|Request accepted/created but execution not yet<br>observed as running.|
|RUNNING|MMM indicates active work.<br>li|
|UNKNOWN|Unrecognized or conflicting evidence; non-terminal,<br>continuepollingand blockprogression.|
|SUCCEEDED|Recognized successful terminal outcome; terminal and<br>immutable.|
|FAILED|Recognized failed terminal outcome; terminal and<br>immutable;create diagnosis workflow under MEA.|



Keep migration execution status separate from monitoring health. Monitoring health is HEALTHY or DEGRADED based on successful observation freshness and consecutive polling failures. A polling failure does not mean the migration failed. Preserve last known migration status and expose last_polled_at, last_successful_observation_at, consecutive_poll_failures and last_poll_error. Alert after a configurable consecutive-failure threshold; continue polling. 

If wave and log evidence conflict on terminal status, normalize to UNKNOWN, preserve both raw observations and conflict details, alert for operator review and continue polling. UNKNOWN remains nonterminal; raise a duration-based alert if it persists beyond a configurable threshold. Terminal SUCCEEDED/FAILED states are not automatically regressed by later observations; retain later conflicting evidence for audit. 

### **11.8 Orchestrator notification** 

After persisting a normalized observation, MMM Integration Service notifies the Orchestrator when normalized migration status changes. Each notification carries a stable observation ID. Orchestrator validates and persists the observation before acknowledging. Duplicate notifications are idempotently acknowledged without applying twice. Failed notifications remain pending and are retried on subsequent polling cycles. Detailed progress/log observations remain in the integration service store even when normalized status has not changed. 

### **11.9 Diagnosis and controlled retry (MEA sub-workflow)** 

A confirmed migration FAILED status automatically creates a diagnosis workflow under the Migration Execution Agent. The agent receives read-only migration observations/logs, approved Terraform artifacts, provisioning results and approved diagnostic tool access. The stage/action context pre-authorizes a predefined read-only diagnostic allowlist; the Gateway rejects any tool outside that profile. 

{ 

"schema_version": "diagnosis-report.v1", 

"failure_summary": "string", "symptoms": ["string"], "evidence_refs": ["artifact-or-observation-id"], "probable_root_cause": "string", "root_cause_confidence": 0.0, "recommended_actions": ["string"], "required_approvals": ["string"], "classification": "RETRY_CANDIDATE | OPERATOR_ACTION_REQUIRED | ENGINEERING_ESCALATION | INSUFFICIENT_EVIDENCE" 

} 

Diagnosis is advisory. Orchestrator determines retry eligibility by checking actual external state, current attempt, approval, immutable payload version, resource lock and authorization. The operator explicitly approves the retry. A retry creates a new attempt under the same logical per-VM migration record. Latest successful attempt determines the logical migration outcome; previous failed attempts and reports remain immutable. ENGINEERING_ESCALATION creates an engineering escalation record rather than a sixth agent. 

## **12. Validation, Readiness and Cutover** 

### **12.1 Validation ownership** 

Migration Execution Agent owns the readiness validation workflow and decides which approved checks need to be run. Deterministic Go validation tools execute the actual checks. The agent interprets the results and prepares the readiness report. The Orchestrator persists the report and controls workflow progression. An LLM must not decide whether a TCP connection succeeded, whether a VSI is running, or whether an application health endpoint returned success; those are deterministic tool observations. The agent must not fabricate or override tool results. 

|**Component**<br>i i|**Role**<br>i l|
|---|---|
|Migration Execution Agent|Owns the validation workflow and readiness report.|
|Boot Check Tool<br>i|Checks VSIpower state and boot status.|
|Connectivity Check Tool|Checks required network paths and endpoint<br>reachability.<br>i|
|Service Check Tool<br>i|Checks required services and application health.<br>i|
|Readiness evaluation (MEA)|Interprets deterministic results and generates the per-<br>VM readiness report.<br>l|
|Orchestrator|Persists the report and controls workflowprogression.|



### **12.2 Per-VM readiness checks** 

|**Check category**|**Example evidence**|**Rule**|
|---|---|---|
|Boot / power<br>i|VSI power state and boot<br>completion signal|Must establish expected<br>running/booted state.<br>i|
|Network connectivity|Reachability to required endpoints<br>and intended networkpath|Required connectivity checks must<br>pass.|
|Required services<br>i|Service availability/port/process<br>health<br>ii|Required services must respond<br>within defined timeout.<br>i|
|Application health|Application-specific health endpoint<br>or approved smoke test|Required application checks must<br>pass.|



Each VM has its own validation run and report. A VM is READY only when every mandatory check passes. Outcomes: READY, NOT_READY, INCONCLUSIVE. INCONCLUSIVE is used when timeout, dependency unavailability or missing evidence prevents a reliable conclusion. The Orchestrator only treats READY as cutover-eligible. 

### **12.3 Validation failure** 

NOT_READY or INCONCLUSIVE automatically creates a diagnosis workflow under Migration Execution Agent. The agent investigates with read-only tools and recommends corrective actions. Operator approval is required before any mutating remediation. After approved remediation, rerun affected validation checks. A validation failure does not automatically trigger a new migration attempt. 

### **12.4 Cutover ownership and workflow** 

Cutover responsibility is split by ownership, execution and authority: 

|**Responsibility**|**Owner**<br>i i|
|---|---|
|Prepare cutover proposal and present<br>readiness/recoveryevidence|Migration Execution Agent|
|Decide whether cutover is eligible and enforce approval<br>policy|Orchestrator|
|Give explicit approval|Authorized operator(Approver role)<br>i|
|Execute cutover<br>i|Cutover Integration Service via CutoverProvider adapter|
|Persist execution outcome and audit history|Orchestrator / PostgreSQL<br>i i|
|Interpret outcome for the operator|Migration Execution Agent|



10. Migration Execution Agent verifies that both VM readiness reports are available. 

11. It prepares a cutover proposal containing both VM outcomes, migration history, outstanding issues and recovery information. 

12. Orchestrator checks that both VMs are READY. 

13. Orchestrator presents the proposal to the authorized operator in the operator console. 

14. Operator explicitly approves the exact cutover payload. 

15. Orchestrator authorizes the Cutover Integration Service. 

16. The integration service executes the external cutover operation through the configured provider. 

17. The result is returned and persisted. 

18. Migration Execution Agent interprets the outcome and presents it to the operator. 

19. Post-cutover verification is initiated. 

Cutover is a project-level action. It can be proposed only when both VM migration outcomes are confirmed and both per-VM pre-cutover validations are READY. One project-level cutover approval authorizes that exact payload. On timeout or uncertain result, mark the cutover attempt RECOVERY_REQUIRED and reconcile actual external state before any retry. If outcome remains uncertain, keep workflow blocked and escalate. If execution is confirmed failed after it started, record FAILED, create diagnosis and require operator-directed recovery. No automatic rollback. 

### **12.5 Cutover provider boundary** 

Migration transfers workload/data from source VM to target VSI. Readiness validation establishes that the target VSI is operational. Cutover switches intended workload/service traffic or operational ownership to the target environment. Post-cutover verification confirms the target is serving the workload correctly through the intended path. 

Decision A (confirmed): cutover is still to be designed. Do not assume MMM performs cutover merely because it performs migration. The Cutover Integration Service remains an abstraction with a Go provider interface so the real integration can be added later without changing the Orchestrator or Migration Execution Agent. 

type CutoverRequest struct { ProjectID       string ApprovalID      string PayloadRef      string PayloadSHA256   string SourceResources []string TargetResources []string } type CutoverResult struct { OperationID string Status      string EvidenceRef string } type CutoverProvider interface { Execute(ctx context.Context, req CutoverRequest) (*CutoverResult, error) Observe(ctx context.Context, operationID string) (*CutoverResult, error) } 

Phase 1 boundary: define the service boundary and contract; implement a test/mock provider for workflow and recovery testing; do not claim production cutover execution is complete. Designing and integrating the real cutover mechanism is a subsequent design item. The provider must support reconciliation. If the external system cannot establish whether cutover happened, the project remains RECOVERY_REQUIRED and must not blindly retry. 

### **12.6 Post-cutover verification** 

After successful cutover, project status becomes CUTOVER_COMPLETED_PENDING_VERIFICATION, not COMPLETED. Reuse the MEA-owned validation workflow with a separate post-cutover verification stage and deterministic tools. Re-run boot, network and required-service checks and add cutover-specific intended-path and destination application-access checks. If verification fails or is inconclusive, create 

diagnosis and require operator-approved corrective action; rerun affected checks. Mark project COMPLETED only after mandatory post-cutover checks pass. 

## **13. Security, Isolation, Escalation and Recovery** 

### **13.1 Tenant isolation** 

- All tenant-owned records include tenant_id and are protected by PostgreSQL RLS. 

- API and background-worker context are both tenant-scoped; workers must not rely on an agentprovided tenant ID. 

- Cross-tenant reads/writes are denied by default and tested at repository/database level. 

- Artifact, report, approval, escalation, log and trace access must enforce tenant authorization; opaque UUIDs are not authorization. 

### **13.2 Engineering escalation workflow** 

Unsupported changes are referred to engineers through a PostgreSQL-backed engineering escalation workflow. External ticketing connectors are deferred; each escalation has a stable identifier that can later link to an external ticket. No Phase 1 SLA is invented without an established engineering process. 

20. An agent encounters a requirement or proposed change outside its supported capabilities. 

21. It identifies the unsupported change and provides the reason. 

22. The Orchestrator validates and records the escalation. 

23. An engineering investigation item is created in PostgreSQL. 

24. The item is assigned to an authorized engineering role. 

25. An engineer reviews the evidence and records a decision. 

26. The Orchestrator keeps the affected stage blocked until the engineer's decision is resolved and any required operator approval is obtained. 

|**Field**<br>i|**Purpose**<br>ii|
|---|---|
|escalation_id|Unique identifier<br>i|
|tenant_id|Customer isolation<br>i|
|project_id|Associated migrationproject|
|source_stage<br>f|Agent/stage that raised it<br>f|
|affected_resource_ids|VM or target resources affected<br>ii|
|category<br>i|Unsupported configuration, network requirement,<br>security policy,integration limitation,etc.|
|description|What cannot be handled|
|reason|Whyit is unsupported<br>ii|
|evidence_refs<br>i|Relevant artifacts,logs and observations<br>i|
|proposed_resolution|Agent's recommendation,if available|
|assigned_engineering_role|Responsible engineering group<br>i|
|status|Escalation lifecycle<br>ii|
|engineer_decision<br>ii|Resolution or rejection<br>i|
|resolution_artifact_ref|Supportingengineeringdecision or revised design|



OPEN 

| v 

ASSIGNED 

| v UNDER_REVIEW | +----> NEEDS_INFORMATION | +----> RESOLVED | +----> REJECTED 

RESOLVED does not automatically authorize an infrastructure change. If the resolution modifies an approved design or Terraform payload, the affected artifact must be versioned, validated and approved again under the applicable policy. 

### **13.3 Resource concurrency and fencing** 

Use per-resource locks for VMs and other shared target resources. Controlled concurrency is permitted for independent resources, subject to per-agent and system-wide limits. Conflicting operations on the same resource are serialized. Lock ownership is auditable. Fencing tokens prevent a stale local worker from committing where the protected component validates the token; external systems that cannot validate fencing require reconciliation and conservative blocking. 

### **13.4 Unreconciled external state** 

If an external operation cannot be reconciled, mark the operation RECOVERY_REQUIRED, preserve last known state and all evidence, block conflicting operations on the affected resource and create an operator/engineering investigation task. Unknown state is never permission to retry. Once reconciliation evidence establishes actual state, present it to an operator; explicit operator approval is required to release the blocked resource. 

### **13.5 Tenant-wide execution freeze** 

The selected incident policy is tenant-level freeze: suspend new mutating operations for the affected tenant, including provisioning, migration, remediation and cutover. Preserve records and allow only safe read-only monitoring where authorization remains valid. Only an authorized platform administrator may lift the freeze after investigation; record identity, reason and timestamp. 

## **14. Operator Console** 

Phase 1 delivers a dedicated operator console backed by the Orchestration APIs. The current loopback chat workspace is not assumed to be sufficient for authenticated multi-tenant, approval-governed, two-VM migration operations. Grafana remains an engineering/operations observability interface and must not become the primary interface for operator approvals or migration workflow management. 

#### **Console capabilities:** 

- Project overview — lifecycle, execution mode, current stage and overall migration status. 

- Agent execution and handoffs — five-agent sequence, stage outputs, execution attempts, validation errors and handoff history. 

- Per-VM migration status — independent VM-1 and VM-2 migration, monitoring and readiness views. 

- Approval centre — pending stage approvals, Terraform plan review, migration initiation and cutover approvals. 

- Recovery and engineering escalations — failure reports, diagnostic evidence, retry proposals and unresolved engineering items. 

- Reports and audit history — PDF/JSON reports, approval records, artifacts and complete project history. 

The console reuses the Go backend APIs. Frontend technology choice is an implementation detail, provided the console implements the workflows above and enforces authenticated RBAC. 

## **15. Reporting and Audit** 

### **15.1 Final report** 

A deterministic Go Reporting Service generates PDF and JSON from persisted PostgreSQL snapshot data, not from an agent-authored summary. Include project and per-VM summary; discovery and design outputs; profile mapping; security-group policy; Terraform plan and provisioning result; MMM attempts, job IDs, statuses and observations; diagnosis and recovery history; pre-cutover validation; cutover proposal, approval and outcome; post-cutover verification; escalations; complete stage, handoff and approval history. 

### **15.2 Report lifecycle** 

Reports may be generated at major milestones and on manual request: target provisioning completion, both VM migration outcomes established, pre-cutover validation completion, confirmed cutover outcome, post-cutover verification completion and project completion. Each generation captures a consistent snapshot and creates an immutable report version. PDF and JSON derive from the same snapshot. Report generation failures are isolated background tasks and do not block migration. 

### **15.3 Audit events** 

Audit records should include actor/service identity, tenant/project, action, target resource, decision (allow/deny), reason, approval reference, payload checksum/version, execution/attempt IDs, correlation/trace IDs and timestamp. Audit history is business evidence and must not be replaced by Loki logs or traces. Do not log secrets or sensitive payloads. 

## **16. Observability** 

|**Signal**|**Technology**|**Use**<br>i|
|---|---|---|
|Metrics|Prometheus|Queue depth, task duration, worker<br>lease loss, agent execution outcome,<br>stage latency, MMM poll<br>success/failure, migration duration,<br>validation outcome, approval wait<br>time, lock contention, escalation<br>age.|
|Dashboards|Grafana|Engineering/ops view: queue health,<br>integration health,worker health,|



|||migration monitoring health and<br>release KPIs. Not the operator<br>approval console.|
|---|---|---|
|Logs|Loki|Structured service logs with<br>tenant/project/execution/attempt<br>correlation IDs; redaction<br>mandatory.|
|Traces|OpenTelemetry|Trace API/console request →<br>Orchestrator → Eino execution →<br>Tool Gateway → integration/tool →<br>external call; propagate trace<br>context.|
|Collector|Fluent Bit|Host telemetry collector (one<br>process per host, or one sidecar<br>per service container). Tails JSON<br>logs, optionally receives OTLP on<br>127.0.0.1:4318, redacts/buffers,<br>and routes to Loki (logs),<br>Prometheus scrape/export path<br>(metrics), and OpenTelemetry<br>backends (traces/metrics).<br>Application code does not wait<br>on Fluent Bit.|



### **16.1 Fluent Bit role** 

Status: design only. Runtime wiring is out of scope until a later implementation step. Fluent Bit is the host telemetry collector for logs, metrics, and traces. PostgreSQL remains the durable store for project state, approvals, history, and audit. Prometheus, Grafana, Loki, and OpenTelemetry remain the observability backends and visualization stack. 

Channel roles: PostgreSQL audit_events/executions/observations own operator history and recovery; application JSON logs support runtime troubleshooting; Fluent Bit collects, redacts, buffers, and routes telemetry; Prometheus/Grafana/Loki/OpenTelemetry provide metrics, dashboards, logs, and traces. Diagnosis continues to read persisted observations and artifacts. GET /v1/projects/{id}/history continues to read PostgreSQL. The five agents run in-process, so they share the host collector. 

### **16.2 Placement and log contract** 

Processes write JSON logs to stdout or a dedicated log file. Fluent Bit tails that stream. Optional application OTLP traces/metrics may also be exported to Fluent Bit on 127.0.0.1:4318. Fluent Bit then forwards into the Prometheus/Grafana/Loki/OpenTelemetry stack. Application code does not wait on Fluent Bit. 

Each log line is one JSON object with correlation fields reused from envelopes and APIs: ts, level, msg, service, event, tenant_id, project_id, stage, execution_id, attempt, trace_id, request_id, and outcome. Carry the same trace_id from the HTTP request through the agent envelope and Tool Gateway call. Carry request_id from X-Request-Id. Keep msg and event as bounded codes. Record hashes and ids; leave artifact payloads, tool arguments, Terraform state, and vendor bodies out of the log line. 

### **16.3 Fluent Bit pipeline** 

Pipeline design: Input — tail on service JSON logs or systemd journal, plus optional opentelemetry input on 127.0.0.1:4318 for traces and metrics. Parse — JSON parser so level, trace_id, stage, and execution_id become 

fields. Enrich — add service.name, environment, and host. Filter — drop debug in production; drop any record that still contains IBM_API_KEY, Authorization, Terraform state, or PEM material. Buffer — filesystem storage with a dedicated storage.path. Output — route logs toward Loki, metrics toward the Prometheus path, and traces/metrics via OpenTelemetry (OTLP) to the collector/backends that Grafana visualizes. Local development may also write stdout or a file. 

Bind Fluent Bit listeners to loopback. Give the collector its own credential; do not reuse the migration IBM_API_KEY. Keep metric labels bounded: service, stage, tool, status, workflow_type. Trace span order: API/console request → Orchestrator → Eino execution → Tool Gateway → integration/tool → external call; propagate trace context. 

### **16.4 Security and rollout** 

Telemetry is best effort. A Fluent Bit or backend outage does not fail a stage, approval, or MMM poll. Credentials stay out of logs. Application redaction is the first control; Fluent Bit filtering is the second control. Inventory, diagrams, Terraform plans, and readiness reports stay in PostgreSQL as business records. Exporting telemetry off the host is a new network boundary and requires TLS plus an explicit destination allowlist. Treat tenant_id, project_id, and correlation ids as sensitive operational metadata and restrict who can query the log backend. 

Design rollout order: (1) JSON logs with trace_id and request_id, collected by Fluent Bit into Loki; (2) metrics for stage, Gateway, and provider calls into Prometheus with Grafana dashboards; (3) traces exported as OTLP to Fluent Bit on 127.0.0.1:4318 and onward through OpenTelemetry. Implementation of this pipeline is deferred. 

Fluent Bit plus Prometheus/Grafana/Loki/OpenTelemetry are technical observability. Fluent Bit is the host collector and redaction/buffering path; Prometheus, Grafana, Loki, and OpenTelemetry remain the metrics, dashboards, logs, and traces stack. PostgreSQL workflow records, approval history and audit events are the durable business execution history. Do not use high-cardinality tenant IDs as unrestricted Prometheus labels; use logs/traces and controlled dashboard filters for per-project detail. Audit history must not be replaced by Loki logs or traces. 

## **17. API and Service Boundary Sketch** 

The following routes are illustrative internal/API contracts. Exact URL naming and authentication protocol can be finalized during implementation without changing the architecture. 

|**API/ command**|**Purpose**<br>i|
|---|---|
|POST /v1/projects|Create project; choose execution_mode once; bind<br>tenant and two-VM source scope.|
|GET /v1/projects/{id}|Readproject status and selected mode.|
|GET /v1/projects/{id}/stages|List stage states,outputs and approval waits.|
|POST /v1/projects/{id}/stages/{stage}/approve<br>ii|Approve exact stage output version/checksum in Guided<br>mode.|
|POST /v1/projects/{id}/actions/{action}/approve|Approve exact<br>provisioning/migration/remediation/cutoverpayload.<br>t i|
|POST /v1/projects/{id}/tasks/{task}/retry|Operator requests a retry after eligibility/reconciliation<br>checks.<br>i|
|GET /v1/projects/{id}/vms|Read independentper-VM migration and readiness|



||status.<br>f t|
|---|---|
|GET /v1/projects/{id}/history<br>i|Read stage, handoff, attempt, approval and audit<br>history.<br>i|
|GET/v1/projects/{id}/escalations|List engineeringescalations for theproject.|
|POST /v1/projects/{id}/escalations/{id}/decision|Engineer records resolution/rejection/needs-<br>information.<br>i|
|POST /v1/projects/{id}/reports|Request immutable report generation from a consistent<br>snapshot.|



## **18. Key Failure Scenarios and Required Behavior** 

|**Failure scenario**|**Required behavior**<br>i|
|---|---|
|Agent output invalid / schema mismatch|Reject output, persist errors, mark execution FAILED,<br>block downstream stage; operator review and explicit<br>retryapproval.|
|Agent process crashes|Task lease expires; new worker may claim; preserve<br>attempt history;reconcile side effects before continuing.|
|PostgreSQL approval validation unavailable|Fail closed for all mutations; do not use cached<br>approval.<br>i     l|
|Worker loses task/resource lease|Cancel local execution, stop new calls, reconcile in-flight<br>external work; stale worker cannot commit under<br>fencing policy.|
|Terraform apply timeout<br>i|Mark RECOVERY_REQUIRED; inspect actual IBM state;<br>do not blindlyreapply.|
|MMM submit timeout before jobid persisted|Do not resubmit host sync; reconcile by available<br>host/job observations;block VM if unresolved.<br>i|
|MMM polling failure|Preserve last known migration status, mark monitoring<br>degraded as appropriate, retry at next interval; do not<br>mark migration failed.|
|MMM wave/log conflict<br>i|Normalize UNKNOWN, preserve both pieces of<br>evidence,alert,continuepolling,blockprogression.<br>l  ii|
|MMM migration FAILED<br>fi fi|Create MEA diagnosis workflow; read-only investigation;<br>operator-approved retryonly.<br>i|
|Unsupported change / insufficient traffic evidence|Create engineering escalation; keep stage<br>BLOCKED_ESCALATION until resolved and re-approved<br>as needed.|
|One VM READY, other NOT_READY/INCONCLUSIVE<br>i|Keep per-VM distinction; block project cutover until<br>both READY.|
|Cutover timeout / unknown provider outcome|RECOVERY_REQUIRED; reconcile actual cutover state;<br>no blind retry.|
|Post-cutover verification fails|Keep CUTOVER_COMPLETED_PENDING_VERIFICATION;<br>diagnose;operator-approved correction;rerun checks.|
|Report generation fails|i<br>Record independent report attempt; allow<br>regeneration;never block migration workflow.<br>i   f|
|Tenant-wide security incident|Freeze tenant mutations; preserve evidence; platform<br>administrator required to lift freeze.|



## **19. Phase 1 End-to-End Acceptance Criteria** 

Phase 1 release acceptance is end-to-end, not merely independent acceptance of the two layers. Demonstrate the full two-VM workflow in a controlled environment with test accounts and safe cloud scope. 

- Create a tenant-scoped project with exactly two source VMs and immutable Guided or Autonomous mode. 

- Demonstrate all five agents in sequence, with versioned input/output schemas, persisted execution history and validated handoffs. 

- Demonstrate Guided mode waits for each stage approval; demonstrate Autonomous mode advances after valid stage/policy acceptance without a separate human stage approval. 

- Demonstrate invalid agent output blocks downstream progression in both modes and requires operator-directed retry. 

- Demonstrate RBAC enforcement using the Phase 1 role matrix, PostgreSQL RLS tenant isolation and negative cross-tenant tests. 

- Demonstrate credentials are absent from agent context, artifacts, logs, traces and browser responses. 

- Demonstrate operator console views for project status, stage/handoff history, per-VM migration status, approvals and escalations. 

- Generate Terraform for one VPC, one subnet, one security group implementing approved Target Design policy, and two VSIs; show plan summary and exact checksum to operator. 

- Demonstrate provisioning cannot execute without valid action approval and that payload changes invalidate approval. 

- Demonstrate both VMs have independent MMM job IDs, attempts, status observations and histories. 

- Demonstrate 30-second configurable polling, monitoring degradation handling, UNKNOWN/conflict behavior and recovery after worker restart. 

- Demonstrate a failed migration creates an MEA diagnosis report and a retry requires reconciliation plus explicit operator approval. 

- Demonstrate engineering escalation create/assign/resolve flow for unsupported changes, with stage blocked until resolution. 

- Demonstrate MEA-owned readiness validation using deterministic tools for boot, connectivity, service and application checks; one VM's readiness cannot mask the other's failure. 

- Demonstrate cutover is blocked unless both VMs are READY; MEA prepares proposal; operator approves; Cutover Integration Service executes via configured provider (mock acceptable for workflow proof; production provider identification is a release dependency). 

- Demonstrate uncertain cutover is reconciled before retry and post-cutover verification gates project completion. 

- Demonstrate immutable PDF and JSON reports, stage outputs, Terraform artifacts, migration status, approvals, handoffs, escalations and validation evidence. 

- Demonstrate task/worker recovery, resource locking, fencing behavior, RECOVERY_REQUIRED blocking and auditability. 

### **19.1 Release evidence** 

Release review should receive: architecture diagram; schema/API contract bundle; role matrix tests; test results (unit, integration, race and security/RLS tests); two-VM end-to-end execution record; sample 

immutable PDF and JSON reports; Terraform plan and approval evidence; MMM observation timeline; perVM validation reports; escalation samples; audit extract; cutover provider status (mock vs identified production provider); and known limitations/operational runbook. 

## **20. Implementation Workstreams and Suggested Sequence** 

|**Workstream**<br>i|**Deliverables**|**Dependency**|
|---|---|---|
|A. Foundation<br>i|PostgreSQL schema, tenant context,<br>RLS, project/version model, artifact<br>store,escalations,audit events.<br>i|First.|
|B. Orchestration core|Project creation/mode, stage state<br>machine, Eino execution adapters,<br>agent execution records, output<br>validation,handoffpersistence.|A.<br>i|
|C. Approval & Tool Gateway|RBAC/policy service with role matrix,<br>approval binding/checksum,<br>gateway, tool profiles, credential<br>boundary.|A; before external mutations.<br>i|
|D. Durable workers|Task queue, leases/heartbeat,<br>attempts, resource locks/fencing,<br>cancellation/reconciliation hooks.|A; supports all integrations.|
|E. Agent stage adapters|Five agent contracts and stage-<br>specific inputs/outputs; MEA sub-<br>workflows; guided/autonomous<br>progression.<br>i|B, C.|
|F. Operator console|Authenticated console for<br>project/VM status, approvals,<br>handoffs,escalations and reports.|B, C.|
|G. Terraform/IBM integration<br>i|Plan generation/validation, allowlist<br>for VPC/subnet/security group/two<br>VSIs, policy conformance, approval-<br>gated applyand reconciliation.<br>ii|C, D, E.|
|H. MMM integration|Per-VM initiation, job ID persistence,<br>polling, notification, status<br>normalization, MEA diagnosis and<br>controlled retry.|C, D, E.|
|I. Validation/cutover|MEA-owned validation workflow<br>with Go tools; cutover<br>proposal/approval; CutoverProvider<br>adapter + mock; post-cutover<br>verification.|G, H.|
|J. Reporting/observability|ii<br>Snapshot-based PDF/JSON;<br>Fluent Bit collection;<br>Prometheus/Grafana/Loki/OTel<br>dashboards and correlation.|A–I progressively.|
|K. Release hardening|End-to-end, security, recovery,<br>concurrency, data isolation and<br>Phase 1 review.|All.|



## **21. Risks, Assumptions and Open Implementation Work** 

|**Item**<br>i|**Status/ treatment**<br>i|
|---|---|
|MMM appliance capabilities|Repository inspection found pull polling and job IDs in<br>retained reference code; webhook, cancellation, MMM<br>idempotency and appliance job durability are unverified.<br>Validate against the actual appliance/version before<br>production.|
|Terraform target resources|i<br>Current documented plan allowlist does not include<br>security group or VSI creation. Phase 1 needs an<br>expanded reviewed Terraform module andplanpolicy.|
|Security-group requirements evidence|RESOLVED (Decision B): Discovery collects application<br>port/protocol and VM-to-VM communication<br>requirements before Target Design authors least-<br>privilege security-group policy. Missing traffic evidence<br>is a blocker or engineering escalation, not a reason for<br>permissive rules.|
|Cutover provider|RESOLVED (Decision A): Cutover is still to be designed.<br>Keep CutoverProvider adapter and mock for Phase 1<br>workflow/recovery testing. Do not invent an<br>IBM/MMM/DNS API. Production cutover design and<br>integration are deferred.|
|Agent model/provider|Current design path does not call an LLM; retained Groq<br>constructor is unused. The future model/provider,<br>prompts, structured-output strategy and model<br>evaluation are implementation choices, not verified<br>current capabilities.|
|Go/Eino version alignment|i<br>Current repository uses Go 1.26.5 and Eino v0.9.22.<br>Validate dependency compatibility when adding server,<br>database and agent runtime components.|
|Tenant incident freeze|i<br>Selected in decisions 90–91; retained as cross-cutting<br>securitycontrol.|
|Two-VM scale|Phase 1 explicitly targets two VMs. Concurrency controls<br>should be safe for multi-project use but no broader<br>throughput target is assumed.|
|External ticketing|Deferred. Internal escalation IDs are stable for future<br>linkage.|



## **22. Reference Basis and Provenance** 

Current-state facts in this document are derived from the supplied MMA_doc.md and the supplied Archify architecture.html artifact (repository revision shown by Archify as dc07a26; verified against the pinned local Git revision, remote access not checked). That diagram remains the current-build view. The Phase 1 target System Architecture for the Orchestration and Migration Execution layers is rendered with Archify 3.3.1 from maas-migration-agent/docs/diagrams/orchestration-migration-architecture.json to orchestrationmigration-architecture.html. 

Agentic design framing is informed by the supplied Packt book, Building Agentic AI Systems (2025), particularly its coverage of coordinator/worker/delegator patterns, agent roles and communication, workflow sequencing, context management, trust, user control and safety. The design applies these 

concepts conservatively: a central coordinator owns workflow and policy, specialist agents have bounded roles, and human approval remains explicit for high-impact external actions. 

MMM-specific statements are based on the repository inspection findings supplied during the design discussion. The inspection did not include live appliance validation. Future architecture decisions are based on the 96 decisions confirmed in the conversation plus review resolutions R1–R9; they are design decisions, not existing code behavior. 

## **Appendix A — Illustrative status summary** 

Project: project_status: MIGRATION_IN_PROGRESS execution_mode: AUTONOMOUS  # immutable for project Stage summary: DISCOVERY: COMPLETED SOURCE_DESIGN: COMPLETED PROFILE_MAPPING: COMPLETED TARGET_DESIGN: COMPLETED MIGRATION_EXECUTION: RUNNING VM summary: vm-1: migration_status: SUCCEEDED monitoring_status: HEALTHY readiness: READY vm-2: migration_status: UNKNOWN monitoring_status: DEGRADED readiness: INCONCLUSIVE Cutover: eligibility: BLOCKED reason: both VMs must be READY Escalations: open_count: 0 

## **Appendix B — Core invariants** 

- An agent output is untrusted until validated and persisted by the Orchestrator. 

- No agent can advance a stage, approve an action or mutate authoritative workflow state. 

- Autonomous mode automates stage progression only after schema/policy acceptance; it does not bypass action approvals. 

- An approval applies only to its exact immutable action payload and authorized scope. 

- No protected mutation executes when approval validation is unavailable. 

- No credentials are exposed to agents or user-facing artifacts. 

- No uncertain external mutation is blindly replayed. 

- Migration status and monitoring health are separate dimensions. 

- UNKNOWN and INCONCLUSIVE are not success. 

- Both VMs must be READY before cutover can be approved. 

- Migration Execution Agent owns readiness and cutover coordination workflows; deterministic tools/services execute observations and external mutations; operators approve. 

- Diagnosis is an MEA sub-capability, not a sixth agent. 

- Unsupported changes create engineering escalations and block progression until resolved. 

- Target Design authors security-group policy; MEA implements approved policy only. 

- Project completion requires successful post-cutover verification. 

- Historical attempts, approvals, handoffs, observations, escalations and reports remain auditable and immutable. 

## **Appendix C — Review resolutions incorporated in v1.1** 

|**#**|**Topic**|**Resolution**|**Impact**|
|---|---|---|---|
|R1|Autonomous stage<br>approval|**i**<br>Automatic stage<br>progression after<br>validation; protected<br>actions still require<br>approval|Clarification|
|R2|Readiness checks|MEA owns workflow;<br>deterministic Go tools<br>execute checks|Responsibility correction|
|R3|Cutover ownership|MEA coordinates and<br>reports; Orchestrator<br>controls approval;<br>integration service<br>executes|Responsibility clarification|
|R4|Diagnosis Agent|Diagnosis is an MEA sub-<br>capability, not a sixth<br>agent|Simplification|
|R5|Engineer referral|Internal PostgreSQL-<br>backed escalationqueue|New workflow detail|
|R6|Operator interface|Dedicated operator<br>console backed byGo APIs|Architecture addition|
|R7|RBAC|Concrete role-permission<br>matrix included|Security detail|
|R8|Security group|Target Design authors<br>policy; MEA implements<br>approvedpolicy<br>i|Responsibility correction<br>i|
|R9 / A|Cutover provider|Cutover still to be<br>designed; Phase 1 uses<br>adapter + mock only|Deferred production<br>integration|
|B|SG traffic evidence|Discovery collects<br>ports/protocols and VM-<br>to-VM paths before Target<br>Design authors SGpolicy|Discovery scope extension|



