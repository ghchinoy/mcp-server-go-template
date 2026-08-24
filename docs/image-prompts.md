# Image Generation Prompts

A log of prompts used to generate illustrations for `mcp-server-go-template` documentation and site. Reuse or adapt these to maintain visual consistency across the series.

## Style Notes

The header images use a consistent aesthetic: **minimal flat design, soft emerald greens and slate blues, white background, tech blog scale (16:9), no text labels in the image itself**. Alt text and captions carry the descriptive load; the image handles the visual mood.

Model: `gemini-3.1-flash-image` (NanoBanana) via MCP, converted PNG → WebP with `cwebp -q 90`.

---

## 1. Hero Header: Production Go MCP Server

**Output:** `docs/images/mcp_server_go_header.webp` / `site/public/images/mcp_server_go_header.webp`  
**Aspect ratio:** 16:9  
**Generated:** 2026-08-23

**Prompt:**
> A minimal, modern technical illustration for a developer post about building production-grade Model Context Protocol (MCP) servers in Go. Show a friendly, stylized Go gopher with a small toolbelt acting as a skilled network architect, connecting glowing emerald cables and modular tool blocks into a sleek, secure server container. In the background: subtle clean geometric outlines of AI assistant terminal windows and cloud infrastructure. Clean flat design, soft emerald greens, slate blues, white background, tech blog aesthetic. No text labels in the image.

**Notes:** The Go gopher with emerald stream connectors and modular tool blocks cleanly communicates the dual-transport and tool packaging architecture without clutter.

---

## 2. Ingress & Security Architecture Diagram

**Output:** `docs/images/architecture.webp` / `site/public/images/architecture.webp`  
**Source:** `docs/architecture.dot` (Graphviz)  
**Render Pipeline:** `dot -Tpng docs/architecture.dot | cwebp -q 90 - -o docs/images/architecture.webp`  
**Theme:** Dark glassmorphic background (`#0B1120`), emerald border highlights (`#10B981`), and gold authentication connectors (`#DCB386`).
