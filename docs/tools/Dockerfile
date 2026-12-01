FROM ubuntu:24.04

# Documentation authoring only; this is not the application distribution image.
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    libreoffice-writer python3-docx python3-cairosvg poppler-utils fonts-dejavu-core \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /workspace
