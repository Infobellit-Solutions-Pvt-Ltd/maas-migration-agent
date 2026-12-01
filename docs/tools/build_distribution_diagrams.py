#!/usr/bin/env python3
"""Draw fixed-layout, editable SVG diagrams and export high-resolution PNGs."""
from html import escape
from pathlib import Path
import cairosvg

OUT = Path(__file__).resolve().parents[1] / "diagrams"
BLUE, AMBER, GRAY = "#315275", "#AD7133", "#838B95"


class Diagram:
    def __init__(self, height):
        self.parts = [f'<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="{height}" viewBox="0 0 1200 {height}">',
                      '<defs>' + ''.join(f'<marker id="arrow-{color[1:]}" markerWidth="9" markerHeight="9" refX="8" refY="4.5" orient="auto"><path d="M0 0L9 4.5L0 9Z" fill="{color}"/></marker>' for color in (BLUE, AMBER, GRAY)) + '</defs>',
                      '<rect width="1200" height="100%" fill="white"/>']

    def text(self, x, y, lines, size=20, color=BLUE, bold=False, anchor="middle"):
        self.parts.append(f'<text x="{x}" y="{y}" text-anchor="{anchor}" fill="{color}" font-family="DejaVu Sans, sans-serif" font-size="{size}" font-weight="{700 if bold else 400}">')
        for i, line in enumerate(lines):
            self.parts.append(f'<tspan x="{x}" dy="{0 if i == 0 else size * 1.25}">{escape(line)}</tspan>')
        self.parts.append('</text>')

    def box(self, x, y, w, h, lines, kind="local"):
        fill, stroke = {"local": ("#EDF3FC", "#89A4C7"), "core": ("#DBE9FF", "#3364A5"), "external": ("#FFF2E3", "#CB9964"), "future": ("#F5F6F7", GRAY)}[kind]
        self.parts.append(f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="12" fill="{fill}" stroke="{stroke}" stroke-width="2"/>')
        self.text(x + w / 2, y + h / 2 - (len(lines) - 1) * 13 + 7, lines, 21, "#213A54")

    def boundary(self, x, y, w, h, label, color="#89A4C7"):
        self.parts.append(f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="18" fill="none" stroke="{color}" stroke-width="2"/>')
        self.text(x + 20, y + 29, [label], 18, color, True, "start")

    def arrow(self, path, dashed=False, color=BLUE):
        self.parts.append(f'<path d="{path}" fill="none" stroke="{color}" stroke-width="2.5" marker-end="url(#arrow-{color[1:]})"' + (' stroke-dasharray="9 7"' if dashed else '') + '/>')

    def label(self, x, y, lines, color=BLUE, size=19):
        # White backing keeps crossing lines out of text, without hiding endpoints.
        width = max(len(line) for line in lines) * size * .58 + 16
        height = len(lines) * size * 1.25 + 8
        self.parts.append(f'<rect x="{x - width / 2}" y="{y - size}" width="{width}" height="{height}" rx="3" fill="white"/>')
        self.text(x, y, lines, size, color)

    def save(self, name):
        svg = "\n".join(self.parts + ['</svg>'])
        (OUT / f"{name}.svg").write_text(svg, encoding="utf-8")
        cairosvg.svg2png(bytestring=svg.encode(), write_to=str(OUT / f"{name}.png"), scale=2)


def distribution():
    d = Diagram(1110)
    d.box(50, 10, 360, 75, ["Operator browser", "Local UI assets / fonts"])
    d.box(800, 10, 350, 75, ["Install / update sources", "Or offline artifacts"], "future")
    d.boundary(20, 150, 440, 490, "CUSTOMER LINUX HOST")
    d.box(50, 205, 360, 125, ["Go backend + worker", "Eino v0.9.22 Compose", "LOCAL graph / snapshot tools"], "core")
    d.box(50, 500, 360, 100, ["Local monitoring", "Prometheus / Grafana", "Tempo / Loki / Alloy"])
    d.boundary(770, 150, 410, 490, "LOCAL / PRIVATE SERVICES")
    d.box(800, 205, 350, 100, ["PostgreSQL", "Configured database host"])
    d.box(800, 500, 350, 100, ["RackWare MMM", "Configured HTTPS endpoint"])
    d.boundary(20, 870, 1160, 215, "PUBLIC INTERNET — DEFAULT ENDPOINTS", "#CB9964")
    d.box(50, 940, 360, 105, ["api.groq.com", "Remote model inference"], "external")
    d.box(800, 940, 350, 105, ["api.softlayer.com", "IBM Classic discovery"], "external")
    d.arrow("M230 85V205")
    d.label(230, 119, ["C1  Same-origin API / UI", "HTTP locally; remote ingress uses HTTPS"])
    d.arrow("M410 237H800")
    d.label(605, 160, ["C5  PostgreSQL / configured port", "State / approvals / checkpoints", "Credential ciphertext; configured TLS"], size=16)
    d.arrow("M410 305H670V550H800")
    d.label(605, 394, ["C6  HTTPS / configured port", "Register / verify when requested", "Name, region, IBM key; MMM auth"], size=17)
    d.arrow("M130 330V500")
    d.label(132, 375, ["C7  OTLP HTTP :4318", "Safe traces if enabled", "JSON logs → journal"], size=18)
    d.arrow("M360 500V330")
    d.label(366, 454, ["C8  HTTP :9091", "Metric scrape"], size=18)
    d.arrow("M50 52H5V550H50")
    d.label(235, 664, ["C2  Browser → configured Grafana link", "Loopback HTTP :3000; dashboard access"], size=18)
    d.arrow("M975 85V110H440V205", True, GRAY)
    d.label(680, 113, ["C9  Installation / update only", "Binary, assets, dependencies, images"], GRAY, 18)
    d.arrow("M410 330H485V790H230V940", color=AMBER)
    d.label(280, 757, ["C3  HTTPS :443 / openai/v1", "Prompt, inventory facts, tool results", "Groq key authenticates request"], AMBER)
    d.arrow("M410 280H720V790H975V940", color=AMBER)
    d.label(930, 757, ["C4  HTTPS :443 / rest/v3.1", "Account / inventory reads", "IBM IAM key in Basic auth"], AMBER)
    d.save("distribution-connectivity")


def credentials():
    d = Diagram(1170)
    d.box(45, 10, 350, 75, ["Operator", "Protected input / review"])
    d.boundary(20, 185, 790, 920, "LOCAL BACKEND")
    d.box(45, 245, 350, 90, ["Authenticated API / services", "Validation + version checks"])
    d.box(45, 470, 350, 95, ["Encrypted credential rows", "AES-256-GCM", "Key outside database"])
    d.box(45, 700, 350, 95, ["Classic / MMM adapters", "Plaintext only in memory", "for provider requests"])
    d.box(45, 975, 350, 95, ["Saved inventory snapshot", "Scoped read-only tools", "List / resource details"])
    d.box(450, 245, 330, 90, ["Eino Compose graph", "No raw credential input"], "core")
    d.box(450, 975, 330, 95, ["Validate findings / evidence", "Persist human-review gate", "No migration authorization"])
    d.box(845, 465, 325, 100, ["api.groq.com", "Remote LLM", "HTTPS :443"], "external")
    d.box(845, 700, 325, 95, ["IBM Classic / MMM", "Provider requests", "MMM may be private"], "external")
    d.box(845, 975, 325, 95, ["Future migration stages", "Separate implementation", "and authorization"], "future")
    d.arrow("M220 85V245")
    d.label(235, 128, ["L1  Same-origin API", "IBM key / registration input", "Operator bearer token"])
    d.arrow("M220 335V470")
    d.label(220, 378, ["L2  Save ciphertext", "MMM pending before create", "Classic after validation"])
    d.arrow("M220 565V700")
    d.label(220, 610, ["L3  Backend decryption", "Never in model tools"])
    d.arrow("M395 748H845")
    d.label(620, 701, ["L4  HTTPS / configured endpoint", "IBM key; MMM login / session", "Classic reads; MMM add / show"], size=18)
    d.arrow("M220 795V975")
    d.label(220, 854, ["L5  Normalize + redact facts", "Infrastructure still identifiable"])
    d.arrow("M395 290H450")
    d.label(603, 217, ["L6  Local call: discovery ID", "No raw secret"], size=18)
    d.arrow("M505 335V907H350V975")
    d.label(613, 882, ["L7  Local snapshot reads", "Fixed scope; bounded results"], size=18)
    d.arrow("M780 290H1010V465", color=AMBER)
    d.label(1000, 339, ["L8  HTTPS :443 request", "Prompt + selected VM facts", "Tool definitions / results", "Groq key: request auth"], AMBER, 18)
    d.arrow("M845 520H680V335", color=AMBER)
    d.label(642, 578, ["L9  HTTPS response", "Tool proposals / findings / usage"], AMBER, 18)
    d.arrow("M585 335V975")
    d.label(620, 805, ["L10  Validate schema / evidence", "Pause for durable review"], size=18)
    d.arrow("M780 1025H820V45H395")
    d.label(650, 121, ["L11  Same-origin API / UI", "Findings, blockers, VM selection, review"], size=18)
    d.arrow("M780 1045H845", True, GRAY)
    d.label(991, 1118, ["L12  Proposed handoff only", "Migration execution not implemented"], GRAY, 18)
    d.save("llm-credential-boundaries")


if __name__ == "__main__":
    distribution()
    credentials()
