# UI selection demos

Static HTML references for the operator console. The live console is the bun app in [`../frontend`](../frontend). It calls the Orchestrator API. These HTML files still do not call IBM, Terraform, or MMM.

Shareable UI plan: [UI_Plan.md](UI_Plan.md)

Selected console: [../frontend](../frontend) on `http://localhost:3000`. Static Idea 1 reference: [idea-1-pipeline-console.html](idea-1-pipeline-console.html).

Open [index.html](index.html) to review the unused alternatives.

| File | Idea | Layout |
|---|---|---|
| [../frontend](../frontend) | Guided pipeline console, live API | A — Orchestration only; fifth stage is Migration Execution |
| [idea-1-pipeline-console.html](idea-1-pipeline-console.html) | Guided pipeline console, static demo | A — same layout, demo data |
| [idea-2-approval-centre.html](idea-2-approval-centre.html) | Approval centre | B — inbox, decision, audit |
| [idea-3-layered-board.html](idea-3-layered-board.html) | Two-layer operations board | C — Orchestration above Execution |

The live console follows the Orchestration slice: create two VMs, run five agents, Guided or Autonomous, handoffs, and history. Terraform, MMM, and `READY` stay later work.
