# Current stage documentation

- [Target Design: offline architecture, rules and boundaries](TARGET_DESIGN_AGENT.md)
- [Target Design requirements template](examples/target-design-requirements.json)
- [Current commands and composition](../README.md)

# Historical documentation

The distribution documents below describe the application before the reset to IBM Classic and MMM clients. They are retained as historical references and do not describe the current code or available capabilities. Do not use their application build, deployment, or monitoring instructions for this checkout. See the [current README](../README.md) for the retained clients.

# Distribution and security document

- [Customer Word document](MaaS-Migration-Platform-Distribution-Security-AI-Architecture.docx)
- [Rendered PDF preview](MaaS-Migration-Platform-Distribution-Security-AI-Architecture.pdf)
- [Readable Markdown companion](distribution-architecture.md)
- [Evidence and verification ledger](distribution-verification.md)

The document describes current code separately from intended release contents and future migration stages. It does not implement vendoring, packaging, or local inference.

## Diagrams

Editable vector sources and high-resolution exports:

- [Distribution/connectivity SVG](diagrams/distribution-connectivity.svg) · [PNG](diagrams/distribution-connectivity.png)
- [LLM/credential boundaries SVG](diagrams/llm-credential-boundaries.svg) · [PNG](diagrams/llm-credential-boundaries.png)

The SVGs can be edited in a vector editor. To preserve edits across regeneration, update the corresponding layout/text in [build_distribution_diagrams.py](tools/build_distribution_diagrams.py). Both figures use the same color and line-style legend. Arrow IDs map to code in the evidence ledger.

## Regenerate

Document content and styling live in [build_distribution_document.py](tools/build_distribution_document.py). Generated outputs are overwritten when rebuilding. The generator reads no application environment, secrets or runtime data and makes no network requests. Run it with Python 3, python-docx and CairoSVG; use LibreOffice to render PDF. Tool installation may download dependencies and is separate from application runtime.

An isolated authoring container is provided; it does not start application services:

```bash
docker build -t maas-document-tools -f docs/tools/Dockerfile .
docker run --rm --user "$(id -u):$(id -g)" \
  -e HOME=/tmp/doc-home -v "$PWD:/workspace" -w /workspace \
  maas-document-tools bash -c '
    python3 docs/tools/build_distribution_document.py &&
    libreoffice -env:UserInstallation=file:///tmp/maas-doc-profile \
      --headless --convert-to pdf --outdir docs \
      docs/MaaS-Migration-Platform-Distribution-Security-AI-Architecture.docx
  '
```

Recheck the page count with `pdfinfo`, render pages with `pdftoppm`, and inspect the result after any content/layout changes. Update the review date and evidence ledger when source/configuration changes. Word applications can paginate differently; the supplied PDF records the inspected layout.
