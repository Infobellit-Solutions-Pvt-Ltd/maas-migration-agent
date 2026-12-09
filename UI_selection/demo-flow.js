/* Static demo state for the Phase 1 operator flow. No backend calls. */
window.DemoFlow = (function () {
  const stages = [
    { id: "discovery", name: "Discovery", short: "Discover", agent: "discovery-agent", output: "discovery-output.v1", brief: "Capture Classic inventory, dependencies, and communication requirements." },
    { id: "source_design", name: "Source Design", short: "Source", agent: "source-design-agent", output: "source-design-output.v1", brief: "Build the source topology from the pinned discovery artifact." },
    { id: "profile_mapping", name: "Profile Mapping", short: "Profiles", agent: "profile-mapping-agent", output: "profile-mapping-output.v1", brief: "Map Classic profiles onto VPC instance profiles." },
    { id: "target_design", name: "Target Design", short: "Target", agent: "target-design-agent", output: "target-design-output.v1", brief: "Propose VPC, subnet, security group policy, and two VSIs." },
    { id: "migration_execution", name: "Migration Execution", short: "Migration Execution", agent: "migration-execution-agent", output: "migration-execution-output.v1", brief: "Prepare Terraform, MMM requests, diagnosis, and readiness." }
  ];

  function now() {
    return new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  }

  function blank() {
    return {
      created: false,
      name: "customer-a-2vm",
      tenant: "tenant-acme",
      region: "us-south",
      zone: "us-south-1",
      mode: "GUIDED",
      status: "CREATED",
      current: "discovery",
      stages: Object.fromEntries(stages.map((s, i) => [s.id, i === 0 ? "READY" : "NOT_STARTED"])),
      vms: [
        { id: "pvm-1", source: "vm-111", target: "vsi-1", profile: "bx2-4x16", migration: "NOT_STARTED", monitor: "UNKNOWN", ready: "NOT_STARTED" },
        { id: "pvm-2", source: "vm-222", target: "vsi-2", profile: "bx2-2x8", migration: "NOT_STARTED", monitor: "UNKNOWN", ready: "NOT_STARTED" }
      ],
      pending: null,
      provisioned: false,
      history: [{ time: now(), text: "Project draft ready. Mode is fixed for the project lifetime." }],
      approvals: [],
      escalations: []
    };
  }

  function log(state, text) {
    state.history.unshift({ time: now(), text: text });
  }

  function create(state, name, mode) {
    state.created = true;
    state.name = name || "customer-a-2vm";
    state.mode = mode;
    state.status = "IN_PROGRESS";
    log(state, "Created two-VM project " + state.name + " in " + mode + " mode.");
  }

  function startStage(state, id) {
    if (!state.created || state.stages[id] !== "READY") return;
    state.current = id;
    state.stages[id] = "RUNNING";
    log(state, "Orchestrator started " + id + " with an execution envelope. Agents do not call each other.");
    const stage = stages.find((s) => s.id === id);
    state.pending = {
      kind: state.mode === "GUIDED" ? "STAGE" : "ACCEPT",
      stage: id,
      artifact: stage.output + "#1",
      sha: "a3f1c8e29d17b0aa91c4e62f9c2e",
      summary: stage.brief
    };
    state.stages[id] = state.mode === "GUIDED" ? "AWAITING_APPROVAL" : "COMPLETED";
    if (state.mode === "AUTONOMOUS") {
      log(state, id + " accepted by system validation. Handoff written with stage_approval_id = null.");
      advance(state, id);
      if (state.stages.migration_execution === "COMPLETED" && !state.provisioned && !(state.pending && state.pending.action === "terraform_apply")) {
        queueProvision(state);
      } else if (!(state.pending && state.pending.kind === "ACTION")) {
        state.pending = null;
      }
    } else {
      log(state, id + " output is valid. Guided mode waits for exact artifact approval.");
    }
  }

  function approveStage(state) {
    if (!state.pending || state.pending.kind !== "STAGE") return;
    const id = state.pending.stage;
    state.approvals.unshift({ type: "STAGE", stage: id, artifact: state.pending.artifact });
    state.stages[id] = "COMPLETED";
    log(state, "Approver pinned " + state.pending.artifact + " / " + state.pending.sha + ". Handoff written.");
    state.pending = null;
    advance(state, id);
    if (id === "migration_execution") queueProvision(state);
  }

  function advance(state, id) {
    const i = stages.findIndex((s) => s.id === id);
    const next = stages[i + 1];
    if (!next) return;
    state.stages[next.id] = "READY";
    state.current = next.id;
    log(state, "Handoff " + id + " → " + next.id + " pins artifact id, version, and sha256.");
    if (state.mode === "AUTONOMOUS") startStage(state, next.id);
  }

  function queueProvision(state) {
    state.current = "migration_execution";
    state.pending = {
      kind: "ACTION",
      action: "terraform_apply",
      artifact: "terraform-plan#1",
      sha: "91bbc0e4a17d04aa",
      summary: "Apply creates 1 VPC, 1 subnet, 1 security group, and 2 VSIs. Mutation waits for action approval."
    };
    log(state, "Migration Execution prepared Terraform. Apply still needs action approval in both modes.");
  }

  function approveAction(state) {
    if (!state.pending || state.pending.kind !== "ACTION") return;
    if (state.pending.action === "terraform_apply") {
      state.approvals.unshift({ type: "ACTION", action: "terraform_apply" });
      state.provisioned = true;
      log(state, "Terraform apply approved. Tool Gateway would create 1 VPC, 1 subnet, 1 SG, 2 VSIs.");
      state.pending = {
        kind: "ACTION",
        action: "mmm_initiate",
        scope: "pvm-1",
        artifact: "mmm-request-vm1#1",
        sha: "44c0aa91d12de8f0",
        summary: "Start MMM for vm-111. Data plane stays on the approved request checksum."
      };
      log(state, "VM-1 MMM start is waiting for action approval.");
      return;
    }
    if (state.pending.action === "mmm_initiate") {
      const vm = state.vms.find((v) => v.id === state.pending.scope);
      state.approvals.unshift({ type: "ACTION", action: "mmm_initiate", scope: vm.id });
      vm.migration = "SUCCEEDED";
      vm.monitor = "HEALTHY";
      vm.ready = "READY";
      log(state, vm.source + " migrated and readiness checks returned READY.");
      if (vm.id === "pvm-1") {
        state.pending = {
          kind: "ACTION",
          action: "mmm_initiate",
          scope: "pvm-2",
          artifact: "mmm-request-vm2#1",
          sha: "77aa31c0e019bb42",
          summary: "Start MMM for vm-222 after VM-1 reached READY."
        };
        log(state, "VM-2 MMM start is waiting for action approval.");
      } else {
        state.pending = null;
        state.status = "COMPLETED";
        log(state, "Both VMs READY. Phase 1 project COMPLETED. Cutover is out of scope.");
      }
    }
  }

  function tone(status) {
    if (status === "COMPLETED" || status === "READY" || status === "SUCCEEDED" || status === "HEALTHY") return "ok";
    if (status === "AWAITING_APPROVAL" || status === "READY" || status === "RUNNING" || status === "IN_PROGRESS") return "warn";
    return "plain";
  }

  function vmProgress(vm, provisioned) {
    if (vm.ready === "READY") return 100;
    if (vm.migration === "SUCCEEDED") return 80;
    if (provisioned) return 55;
    return 12;
  }

  function nextAction(state) {
    if (!state.created) return "Create the two-VM project to open the operator path.";
    if (state.status === "COMPLETED") return "Phase 1 is complete. Both VMs are READY.";
    if (state.pending && state.pending.kind === "STAGE") return "Review the exact artifact pin, then grant stage approval.";
    if (state.pending && state.pending.kind === "ACTION" && state.pending.action === "terraform_apply") return "Terraform apply is a protected mutation. Approve the plan checksum.";
    if (state.pending && state.pending.kind === "ACTION") return "MMM start needs action approval for " + state.pending.scope + ".";
    if (state.stages[state.current] === "READY") return "Start the READY stage. The Orchestrator issues the execution envelope.";
    return "Waiting for the next eligible action.";
  }

  return { stages, blank, create, startStage, approveStage, approveAction, tone, vmProgress, nextAction };
})();
