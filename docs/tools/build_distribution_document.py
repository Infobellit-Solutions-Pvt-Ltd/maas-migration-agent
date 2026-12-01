#!/usr/bin/env python3
"""Build the customer document and Markdown companion; run from any directory.

Requires python-docx and CairoSVG. Rendering to PDF is a separate LibreOffice step.
No application configuration, credentials, runtime data, or network calls are read.
"""
from pathlib import Path
import subprocess

from docx import Document
from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.shared import Inches, Pt, RGBColor

ROOT = Path(__file__).resolve().parents[2]
DOCS = ROOT / "docs"
STEM = "MaaS-Migration-Platform-Distribution-Security-AI-Architecture"
TITLE = "MaaS Migration Platform"
SUBTITLE = "Distribution, Security and AI Architecture"
DATE = "9 November 2026"

# Each entry is one deliberately composed page. R = repository, S = official source.
PAGES = [
    ("Customer architecture brief", [
        ("lead", "What runs locally. What connects outside. What data leaves."),
        ("p", "MaaS is an application bundle intended for customer-managed Linux. The Go backend runs its Eino Compose discovery graph locally; the current model integration sends inference requests to Groq. IBM Classic discovery uses the public SoftLayer API by default."),
        ("callout", "Local agent framework ≠ local model inference. Eino is a Go library inside the backend, not an external orchestration service. Groq remains an external data-processing boundary."),
        ("h", "Three facts for a security review"),
        ("bullet", "Default public runtime destinations are api.groq.com and api.softlayer.com over HTTPS/443. RackWare may be private. PostgreSQL and supplied monitoring do not inherently require public internet access."),
        ("bullet", "IBM and RackWare credentials stay outside model prompts. Inventory facts can still include hostnames, private/public IPs, account and resource identifiers, OS details, and network metadata."),
        ("bullet", "Eino v0.9.22 is intended to be locally vendored for the release build and compiled into the backend. This repository currently has no vendor/ directory; vendoring remains a release requirement. [R1, S1]"),
        ("h", "How to read this document"),
        ("p", "Pages 2–3 describe connectivity; page 4 lists distribution contents; pages 5–6 explain AI and credential boundaries; pages 7–8 describe controls and current workflow behavior; page 9 assigns operational responsibilities; page 10 lists evidence and verification limits."),
        ("h", "Status and scope"),
        ("p", "This is a source-reviewed architecture description, not a network-test certificate or production certification. “Current” means present in inspected code/configuration. “Release requirement” means work still needed for distribution. “Future” means not an available migration stage."),
        ("p", "The enterprise component, responsibility, and lifecycle presentation follows the style of Red Hat documentation. It does not imply Red Hat endorsement, certification, equivalent support, or a RHEL compatibility commitment. [S5, S6]"),
        ("small", "Audience: customer security, infrastructure, and platform operations teams. Revision 1.0 • " + DATE),
    ]),
    ("01 / Outbound connectivity", [
        ("p", "The table describes configured application paths. Internet access depends on endpoint placement; it does not follow from the presence of an agent framework. [R2–R5]"),
        ("table", (["Component or activity", "Destination", "Public internet required?"], [
            ["Eino framework / graph", "Inside Go backend", "No framework download or hosted orchestration at runtime."],
            ["LLM inference", "api.groq.com · HTTPS/443", "Yes with current Groq integration."],
            ["IBM Classic discovery", "api.softlayer.com · HTTPS/443", "Yes with current default endpoint."],
            ["RackWare registration / verification", "Configured MMM endpoint · HTTPS", "Depends on appliance location; private network is supported."],
            ["PostgreSQL", "Configured database host / port", "No public requirement; local or private network."],
            ["Metrics, logs, traces", "Local Prometheus, Loki, Tempo, Alloy, Grafana", "Local in supplied configuration. Remote trace export changes this."],
            ["Browser UI", "Application origin; configured Grafana link", "No external CDN. Fonts and assets are locally bundled."],
            ["Dependencies / images / OS downloads", "Build repositories, registries, OS repositories", "Build/install/update only. Supply offline artifacts to avoid site downloads."],
        ])),
        ("h", "Network policy implications"),
        ("p", "Allow outbound HTTPS to the two default public API hostnames for current discovery and AI analysis. Also allow only the configured database, MMM, and optional telemetry destinations. Hostname allowlisting, proxy behavior, and DNS/IP changes must be validated in the customer network; this document supplies no fixed provider IP allowlist."),
        ("p", "DNS resolution, time synchronization, certificate trust, OS updates, and host-management agents are customer-host responsibilities. Their traffic is separate from application calls. Provider-side IBM token exchange or RackWare cloud access is also outside this backend’s observed network boundary."),
        ("callout", "Blocking public internet prevents the current Groq analysis path and default IBM discovery path. Vendoring Eino alone does not create an air-gapped deployment."),
        ("small", "Evidence basis: code and supplied configuration only. No packet capture, firewall-log audit, or live destination verification was performed for this document."),
    ]),
    ("02 / Distribution and connectivity", [
        ("image", ("distribution-connectivity", "Figure 1. Current runtime connectivity and the intended offline distribution path.")),
        ("small", "Legend for both figures: blue = customer/local components; amber = external provider boundary. Solid arrows = implemented runtime path (some are conditional). Dashed arrows = installation/update or proposed capability. Arrows show request/data direction; responses are implicit unless drawn."),
        ("h", "Read the trust boundaries"),
        ("p", "Eino stays inside the Go process. PostgreSQL and MMM may run on the same host or elsewhere on a private network. The diagram uses private placement for illustration; the configured endpoint determines the actual boundary. The operator browser may be on a separate workstation. [R2–R5]"),
        ("p", "Monitoring containers use host networking with loopback listeners. Browser access to loopback Grafana requires local access, a secure tunnel, or customer-managed HTTPS ingress. A configured Grafana link does not proxy metrics through the application. [R5, R7]"),
        ("p", "C9 represents the release requirement to deliver prebuilt artifacts or preloaded dependencies/images. No runtime framework fetch is needed by the compiled backend. A future remote collector or model endpoint would require a new egress and data review. [R1, S1]"),
    ]),
    ("03 / What the distribution contains", [
        ("p", "The repository contains the components below. A customer-ready archive/installer with an inventory and integrity metadata remains release work; these are intended bundle contents, not a claim that an RPM, DEB, or bootable appliance already exists."),
        ("table", (["Intended bundle item", "Repository evidence / purpose"], [
            ["Compiled Go backend", "cmd/server and internal/; API, discovery worker, Eino Compose graph, business rules, provider clients."],
            ["Production UI assets", "web/ Vite build; TypeScript UI, local fonts/assets; served when WEB_DIR is configured."],
            ["Discovery prompt", "prompts/discovery.md; controlled system instructions loaded from a local file."],
            ["Database migration", "migrations/001_initial.sql; explicitly applied before startup."],
            ["Integration clients", "IBM Classic, Groq-compatible model adapter, RackWare MMM; compiled into backend."],
            ["Service / configuration guidance", "deploy/systemd/migration-agent.service.example and environment-variable documentation; customer supplies secrets."],
            ["Optional monitoring", "deploy/monitoring/; version-pinned Compose services, local configs, dashboard and alert rules."],
            ["Offline build/release materials", "Required: vendored Go dependencies, notices/licenses, approved assets/images and integrity inventory. Not completed by this document."],
        ])),
        ("h", "Customer prerequisites and external dependencies"),
        ("p", "Provide Linux/systemd, PostgreSQL, approved network access, valid provider access, and protected configuration. Optional monitoring requires Docker Engine and Compose. Remote browser use requires customer-managed HTTPS ingress. Go/Node toolchains are build-time prerequisites, not required merely to serve prebuilt backend/UI artifacts. [R1, R2, R5, R7]"),
        ("h", "Pinned code versus release acceptance"),
        ("p", "go.mod pins Go 1.26.5, Eino v0.9.22, and the Eino OpenAI-compatible adapter v0.1.13. Vendoring copies dependency source for reproducible/offline builds; Eino is compiled into the executable. It does not include model weights. Binary linking, target Linux compatibility, licenses, image availability, and offline installation must be verified for each actual release. [R1, S1, S2]"),
    ]),
    ("04 / How the LLM is used", [
        ("p", "The discovery agent uses a local Compose graph with a bounded model/tool loop. An Eino BaseChatModel is injected through its constructor; the configured implementation calls Groq’s OpenAI-compatible endpoint. There is no separate hosted Eino service. [R3, R6, S2, S3]"),
        ("table", (["Data boundary", "What crosses it"], [
            ["Backend → Groq", "System prompt, inventory category summary, initially up to ten VM records; tool definitions and selected local tool results on later turns."],
            ["Inventory facts → model", "Potentially hostnames, public/private IPs, account/resource IDs, OS/version, CPU/memory/storage, datacenter, VLAN/subnet/network details."],
            ["Groq → backend", "Proposed tool calls, structured findings, and provider-reported token usage. Backend validates accepted output."],
            ["Excluded from model input", "IBM API key, RackWare password/session token, credential-store plaintext, database connection string, and operator bearer token."],
            ["Backend → Groq authentication", "Groq API key in provider authentication. This is a provider credential, not prompt content."],
        ])),
        ("h", "Local tools, external inference"),
        ("p", "list_inventory and get_resource_details execute locally over the saved discovery snapshot. The model proposes calls; backend code checks names/arguments and enforces graph-owned discovery scope. Tools expose no credential retrieval, shell execution, provisioning, or migration submission. Their results may be sent back to Groq. [R6]"),
        ("h", "Data approval before deployment"),
        ("p", "Credential redaction is not infrastructure anonymization. Customers must approve this metadata leaving their environment and review provider processing terms, regional requirements, and retention policies. This document makes no zero-retention, training-use, or data-residency guarantee."),
        ("callout", "Local inference would require a separately assessed model adapter/configuration, hosting capacity, capability tests, and a revised data-flow review. Current environment loading selects Groq credentials/model only; it does not expose a local-model switch. [R2, R3]"),
    ]),
    ("05 / LLM and credential boundaries", [
        ("image", ("llm-credential-boundaries", "Figure 2. Credentials reach provider adapters; inventory facts reach the external model.")),
        ("small", "Same legend as Figure 1. L12 is future capability only. Provider boxes are outside the backend trust boundary; the configured MMM appliance can be private."),
        ("h", "Credential flow in plain language"),
        ("p", "The API accepts protected input. Classic validation uses the IAM key with literal Basic-auth username apikey, then saves connection metadata and encrypted credentials. MMM registration saves encrypted credentials and a pending record before one create submission. The backend decrypts only when a provider operation needs the secret. Plaintext exists in backend memory and provider requests, never in model-facing snapshot tools. [R3, R4, R8, S4]"),
        ("p", "Graph input carries references rather than raw credentials. The backend validates model findings against allowed output/evidence and pauses for persisted human review. Checkpoints record progress; they do not authorize migration. This document does not claim that all graph/checkpoint payloads are application-encrypted or that metadata is non-sensitive. [R6, R8, R9]"),
    ]),
    ("06 / Security controls and limits", [
        ("table", (["Control present in code", "Security meaning / limit"], [
            ["Credential encryption", "AES-256-GCM, random nonces, record-bound associated data, externally supplied 32-byte key and explicit key version. Credential rows are encrypted; this is not full-database or disk encryption. [R8]"],
            ["API authentication", "One configured operator bearer token; constant-time digest comparison. Browser keeps token in memory and clears it on logout/unauthorized responses. No implemented SSO, per-user RBAC, or tenant isolation claim. [R7]"],
            ["Transport boundaries", "Classic/MMM require HTTPS; MMM supports customer CA configuration. Database TLS follows DATABASE_URL. Default application listener is loopback HTTP; customer ingress must protect remote access. [R2–R4]"],
            ["UI / HTTP hardening", "Same-origin requests, restrictive static-asset CSP, no-referrer/nosniff headers, rooted asset serving without directory listings. Public static assets do not bypass API authentication. [R7]"],
            ["Model authority", "Read-only scoped tools; strict tool-name/argument checks; bounded outputs; findings/evidence validation. Inventory is treated as untrusted data, not authority to run instructions. [R6, R9]"],
            ["Durable review", "Expected versions and current evidence/hash checks; stored review decisions reloaded after graph resume. Discovery approval is not migration kickoff permission. [R8, R9]"],
        ])),
        ("h", "Execution limits"),
        ("p", "Configured defaults are 30-second provider requests, ten-minute active discovery execution, at most four model calls, eight tool calls, a 16,000-token budget, and a 64-KiB model-input bound. Tool results are capped at 32 KiB; inventory tool pages at 20 records. Byte-based reservations limit requests; actual token accounting uses reported usage, and missing/invalid usage stops analysis. These are execution safeguards, not a monetary billing guarantee. [R2, R6]"),
        ("h", "Controls requiring customer or release work"),
        ("p", "RackWare login credentials and the Groq key are backend configuration; credential-row encryption does not encrypt environment files. Host hardening, database/disk/backup encryption, key custody/rotation, ingress/firewall policy, signing/SBOM, and formal security validation require separate controls. No FIPS, SOC 2, ISO 27001, Red Hat certification, or penetration-test result is asserted."),
    ]),
    ("07 / Current workflow and human control", [
        ("h", "Implemented discovery sequence"),
        ("p", "An operator signs in, starts a workflow, supplies an IBM Cloud IAM API key, and creates a validated source connection. The backend queues discovery, collects inventory, runs bounded AI analysis, and pauses for human review. The current start-workflow UI deliberately skips RackWare registration. MMM configuration is still required by startup configuration. [R2, R7, R9]"),
        ("p", "Inventory categories cover virtual guests, hardware, VLANs, subnets, and network storage. Completeness and evidence gaps remain visible. A source-access-unverified finding does not mean the API key failed: workload login/access testing is a separate concern. No guest/SSH access test is claimed by inventory collection. [R3, R9]"),
        ("h", "Review and recovery"),
        ("bullet", "The operator selects exactly two eligible VMs and reviews current evidence and blockers. Approve discovery, request changes, or cancel discovery are explicit decisions bound to current persisted state."),
        ("bullet", "The UI exposes the inventory tab after saved approval. API authorization and server-side validation remain authoritative. Conflicting edits require refreshed state; stale approvals are not silently reused."),
        ("bullet", "The graph pauses for human review rather than holding a live model request open. A checkpoint write failure remains an execution failure. Durable business authorization is rechecked after resume. [R6–R9]"),
        ("h", "Standalone RackWare registration"),
        ("p", "Registration accepts name, region, and IBM API key; IBM provider selection is internal. The service records encrypted pending intent, sends clouduser add once, then reads clouduser show. Success requires matching name/provider/region and CLOUDUSER_STATE_READY. RegisteredAt is the first local confirmed-ready time, not a claimed vendor creation timestamp. [R4, R8]"),
        ("p", "Uncertain results retain the local ID and remain pending. Explicit verification performs read-only reconciliation, never creation replay. A read-only lookup can refresh an expired MMM session once. Cancellation, request deadlines, and expected-version checks still apply."),
        ("callout", "Source design, profile mapping, target design, and migration execution are future stages, shown as unavailable. Discovery approval does not provision resources, prepare a source, pause an application, or submit a migration."),
    ]),
    ("08 / Operations, ownership and lifecycle", [
        ("table", (["Responsibility", "Application / supplier", "Customer"], [
            ["Linux and ingress", "Service example; loopback defaults; orderly shutdown", "Patch OS; harden service account; HTTPS ingress; host firewall/DNS/time/trust."],
            ["Database and recovery", "Schema, credential ciphertext, version checks, graph recovery state", "Operate PostgreSQL; TLS/access controls; encrypted backups; restore tests; retention."],
            ["Secrets and identities", "Keep secrets outside model payloads; safe API errors", "Issue least-privilege keys; protect config/key; rotate/revoke; restrict operator token access."],
            ["Data and AI use", "Bound prompts/tools; validate findings; require review", "Approve outbound metadata and Groq terms; classify stored inventory; staff human review."],
            ["Monitoring", "Local configs, safe metrics/traces/logs, dashboards, alert rules", "Operate containers/storage; Grafana access; journal permissions; route/respond to alerts."],
            ["Release lifecycle", "Required: versioned artifacts, inventory, advisories, upgrade guidance", "Approve/test updates; patch host/database/images; validate rollback and recovery."],
        ])),
        ("h", "Local observability"),
        ("p", "JSON slog output goes to the service journal; Alloy selects this service and sends logs to local Loki. Prometheus scrapes loopback :9091; traces use local Tempo :4318 when configured; Grafana uses local datasources. Metric labels are bounded; correlation IDs are logs/trace fields. Credentials, prompts, responses, tool arguments, connection strings, and raw provider errors are excluded from application telemetry. [R5, R10]"),
        ("p", "Defaults: info logging, 127.0.0.1:9091 metrics, tracing disabled until an endpoint is supplied. HTTPS remote trace export is configurable and requires a new boundary review. Export uses a bounded queue and deadlines; monitoring outages must not block workflow execution. Loki/Tempo reporting and Grafana analytics/update/plugin fetch settings are disabled in supplied configuration. This is configuration evidence, not a universal no-egress guarantee."),
        ("h", "Lifecycle commitments to establish"),
        ("p", "Before customer release, publish the tested OS/database matrix, component/license inventory, hashes/signing policy, vulnerability handling, update cadence, migration/backup procedure, support contact, and end-of-support dates. Red Hat lifecycle/security documentation informs this structure only; no equivalent support period is promised. The supplied service is a user-unit example, not a complete boot-time installation policy. [R1, R5, S5, S6]"),
    ]),
    ("09 / Evidence and verification", [
        ("p", "Reviewed against repository code and supplied configuration on " + DATE + ". References identify implementation evidence, not a claim that every behavior was exercised live. Companion evidence details and arrow mapping are in distribution-verification.md."),
        ("h", "Repository evidence"),
        ("ref", "R1 · go.mod; vendor/ absence; deploy/debian/ scaffold. Version pins and incomplete release packaging."),
        ("ref", "R2 · internal/config/config.go; internal/app/app.go. Defaults, required settings, dependency wiring, server/worker startup."),
        ("ref", "R3 · internal/model/client.go; internal/integrations/classic/discovery.go. Groq endpoint and IBM REST/auth/inventory fields."),
        ("ref", "R4 · internal/integrations/mmm/{client,cloud_user}.go; internal/clouduser/service.go. RackWare transport, commands, readiness/reconciliation."),
        ("ref", "R5 · deploy/monitoring/; deploy/systemd/migration-agent.service.example. Local destinations, image pins, service settings."),
        ("ref", "R6 · internal/agents/discovery.go; internal/tools/discovery.go; prompts/discovery.md. Compose topology, model inputs/tools/limits."),
        ("ref", "R7 · internal/api/{server,static}.go; web/src/{api,main}.ts; web/src/pages/{start,detail}.ts. Authentication, local UI, review UX."),
        ("ref", "R8 · internal/postgres/store.go; migrations/001_initial.sql. Credentials, versions, state and checkpoint persistence."),
        ("ref", "R9 · internal/migration/service.go; internal/workflow/discovery.go. Selection, evidence, review and approved handoff."),
        ("ref", "R10 · internal/observability/{logging,tracing,http,eino,metrics,storage}.go. Safe metadata, local collection and bounded export."),
        ("h", "Official references"),
        ("link", ("S1 · Go module vendoring", "https://go.dev/ref/mod#vendoring")),
        ("link", ("S2 · Eino BaseChatModel interface · v0.9.22", "https://github.com/cloudwego/eino/blob/v0.9.22/components/model/interface.go")),
        ("link", ("S3 · Groq OpenAI compatibility", "https://console.groq.com/docs/openai")),
        ("link", ("S4 · IBM / SoftLayer API authentication", "https://sldn.softlayer.com/article/authenticating-softlayer-api/")),
        ("link", ("S5 · Red Hat security update policy", "https://access.redhat.com/security/lifecycle-security-update-policy")),
        ("link", ("S6 · Red Hat Enterprise Linux lifecycle", "https://access.redhat.com/support/policy/updates/errata")),
        ("h", "Verification limits"),
        ("p", "Both diagram arrow sets were checked against source/configuration. The generated document was rendered and its pages inspected. No live IBM, Groq, or RackWare calls, packet captures, offline installation, penetration tests, compatibility certification, or packaging/vendoring changes form part of this documentation task. Examples contain no customer secrets, addresses, or resource IDs."),
    ]),
]


def shade(cell, fill):
    props = cell._tc.get_or_add_tcPr()
    item = OxmlElement("w:shd")
    item.set(qn("w:fill"), fill)
    props.append(item)


def link(paragraph, label, url):
    rel = paragraph.part.relate_to(url, "http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink", is_external=True)
    element = OxmlElement("w:hyperlink")
    element.set(qn("r:id"), rel)
    run = OxmlElement("w:r")
    props = OxmlElement("w:rPr")
    color = OxmlElement("w:color")
    color.set(qn("w:val"), "245AB0")
    props.append(color)
    run.append(props)
    text = OxmlElement("w:t")
    text.text = label
    run.append(text)
    element.append(run)
    paragraph._p.append(element)


def build():
    import sys
    subprocess.run([sys.executable, str(DOCS / "tools" / "build_distribution_diagrams.py")], check=True)
    doc = Document()
    section = doc.sections[0]
    section.page_width, section.page_height = Inches(8.27), Inches(11.69)
    section.top_margin, section.bottom_margin = Inches(.66), Inches(.62)
    section.left_margin, section.right_margin = Inches(.68), Inches(.68)
    section.header_distance, section.footer_distance = Inches(.28), Inches(.28)
    styles = doc.styles
    normal = styles["Normal"]
    normal.font.name, normal.font.size = "DejaVu Sans", Pt(9.5)
    normal.font.color.rgb = RGBColor.from_string("263A51")
    normal.paragraph_format.space_after = Pt(7)
    normal.paragraph_format.line_spacing = 1.12
    for name, size in (("Title", 30), ("Subtitle", 16), ("Heading 1", 21), ("Heading 2", 12)):
        styles[name].font.name = "DejaVu Sans"
        styles[name].font.size = Pt(size)
        styles[name].font.color.rgb = RGBColor.from_string("163858")
    styles["Heading 2"].paragraph_format.space_before = Pt(12)
    styles["Heading 2"].paragraph_format.space_after = Pt(5)
    hp = section.header.paragraphs[0]
    hp.text = "MAAS  /  CUSTOMER ARCHITECTURE                                      DISTRIBUTION • SECURITY • AI"
    hp.runs[0].font.size = Pt(7)
    hp.runs[0].font.color.rgb = RGBColor.from_string("57708F")
    footer = section.footer.paragraphs[0]
    footer.alignment = WD_ALIGN_PARAGRAPH.RIGHT
    footer.add_run("MaaS Migration Platform  |  " + DATE + "  |  ").font.size = Pt(7)
    field = OxmlElement("w:fldSimple")
    field.set(qn("w:instr"), "PAGE")
    footer._p.append(field)
    doc.core_properties.title = TITLE + " — " + SUBTITLE
    doc.core_properties.subject = "Customer distribution, outbound connectivity, AI data boundaries and security responsibilities"
    doc.core_properties.author = "MaaS Migration Platform"
    md = [f"# {TITLE} — {SUBTITLE}", "", f"Revision 1.0 · {DATE}", ""]
    for index, (heading, blocks) in enumerate(PAGES):
        if index:
            doc.add_page_break()
        else:
            doc.add_paragraph(TITLE, "Title")
            doc.add_paragraph(SUBTITLE, "Subtitle")
        doc.add_heading(heading, 1)
        md += [f"## {heading}", ""]
        for kind, value in blocks:
            if kind == "table":
                headers, rows = value
                table = doc.add_table(rows=1, cols=len(headers))
                table.autofit = False
                widths = [2.05, 4.85] if len(headers) == 2 else [1.63, 2.26, 3.01]
                if index == 8:
                    widths = [1.22, 2.7, 2.98]
                for col, width in zip(table.columns, widths):
                    col.width = Inches(width)
                for i, text in enumerate(headers):
                    cell = table.rows[0].cells[i]
                    cell.width = Inches(widths[i])
                    cell.text = text
                    shade(cell, "193B5A")
                    for run in cell.paragraphs[0].runs:
                        run.bold = True
                        run.font.color.rgb = RGBColor(255, 255, 255)
                repeat = OxmlElement("w:tblHeader")
                table.rows[0]._tr.get_or_add_trPr().append(repeat)
                for rownum, row in enumerate(rows):
                    cells = table.add_row().cells
                    for i, text in enumerate(row):
                        cells[i].width = Inches(widths[i])
                        cells[i].text = text
                        shade(cells[i], "F0F4FA" if rownum % 2 == 0 else "FFFFFF")
                    no_split = OxmlElement("w:cantSplit")
                    cells[0]._tc.getparent().get_or_add_trPr().append(no_split)
                for row in table.rows:
                    for cell in row.cells:
                        for para in cell.paragraphs:
                            para.paragraph_format.space_before = Pt(5)
                            para.paragraph_format.space_after = Pt(5)
                            para.paragraph_format.line_spacing = 1.08
                            for run in para.runs:
                                run.font.size = Pt(8.5)
                doc.add_paragraph().paragraph_format.space_after = Pt(0)
                md += ["| " + " | ".join(headers) + " |", "| " + " | ".join(["---"] * len(headers)) + " |"]
                md += ["| " + " | ".join(row) + " |" for row in rows] + [""]
            elif kind == "image":
                name, caption = value
                p = doc.add_paragraph()
                p.alignment = WD_ALIGN_PARAGRAPH.CENTER
                # Bound both dimensions to leave room for the explanation below.
                import struct
                png = DOCS / "diagrams" / (name + ".png")
                width, height = struct.unpack(">II", png.read_bytes()[16:24])
                actual_width = min(6.88, 6.15 * width / height)
                shape = p.add_run().add_picture(str(png), width=Inches(actual_width))
                shape._inline.docPr.set("descr", caption + " Editable source and full-resolution exports accompany this document.")
                cap = doc.add_paragraph(caption)
                cap.paragraph_format.space_after = Pt(6)
                for run in cap.runs:
                    run.font.size, run.italic = Pt(8), True
                md += [f"![{caption}](diagrams/{name}.svg)", ""]
            elif kind == "link":
                label, url = value
                para = doc.add_paragraph()
                para.paragraph_format.space_after = Pt(3)
                link(para, label, url)
                md += [f"[{label}]({url})", ""]
            else:
                para = doc.add_heading(value, 2) if kind == "h" else doc.add_paragraph(value, "List Bullet" if kind == "bullet" else None)
                if kind in ("small", "ref"):
                    para.paragraph_format.space_after = Pt(4)
                    for run in para.runs:
                        run.font.size = Pt(8 if kind == "small" else 8.3)
                if kind in ("callout", "lead"):
                    for run in para.runs:
                        run.bold = True
                        run.font.color.rgb = RGBColor.from_string("245AB0")
                    if kind == "callout":
                        shd = OxmlElement("w:shd")
                        shd.set(qn("w:fill"), "EAF1FC")
                        para._p.get_or_add_pPr().append(shd)
                        para.paragraph_format.space_before = Pt(6)
                        para.paragraph_format.space_after = Pt(10)
                md += [("### " if kind == "h" else "- " if kind == "bullet" else "> " if kind == "callout" else "") + value, ""]
    doc.save(DOCS / (STEM + ".docx"))
    (DOCS / "distribution-architecture.md").write_text("\n".join(md), encoding="utf-8")
    print("Generated DOCX, Markdown, and diagram SVG/PNG exports.")


if __name__ == "__main__":
    build()
