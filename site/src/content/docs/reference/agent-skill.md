---
title: Bundled Agent Skills
description: Distinguishing the build-time mcp-go-scaffolder skill from runtime SEP-2640 skills embedded in the server binary.
sidebar:
  order: 2
---

## Build-Time vs. Runtime Skills

This repository separates developer scaffolding skills from runtime skills served over MCP:

| Directory | Audience | How It Is Loaded |
| :--- | :--- | :--- |
| `skills/mcp-go-scaffolder/` | Developers and AI coding assistants modifying this repository | Loaded locally by Cursor, OpenCode, Claude Code, or Antigravity |
| `runtime_skills/` | End-user MCP clients connected to your deployed server | Compiled into the Go binary via `//go:embed runtime_skills` and served over SEP-2640 (`mcpkit/skills`) |

---

## Using `mcp-go-scaffolder` in AI Assistants

Open your coding assistant in this repository and prompt:

> *"Follow skills/mcp-go-scaffolder/SKILL.md and scaffold a new MCP tool for querying SQLite with dual-emit outputs, explicit ToolAnnotations, SEP-2549 caching, and StreamableClientTransport tests."*

### Autonomous Scaffolding Workflow

1. **Gathers Domain Requirements:** Tool names, argument schemas, explicit risk boundaries (`ToolAnnotations`), resource templates, and auth strategy.
2. **Imports Shared Plumbing from `mcpkit`:** Uses `mcpkit/transport`, `mcpkit/netsec`, `mcpkit/telemetry`, `mcpkit/authutil`, and `mcpkit/skills` instead of hand-writing boilerplate.
3. **Scaffolds Typed Handlers:** Generates `jsonschema` tagged structs, dual-emit Markdown + JSON outputs, and `authutil.RequireScope` decorators.
4. **Runs Verification Gates:** Writes `-race` integration tests and verifies `go vet`, `go test -race`, and `govulncheck`.

For advanced multi-plugin authoring and marketplace management, refer to the [agent-plugin-authoring toolchain](https://github.com/ghchinoy/agent-skills/tree/main/plugins/agent-plugin-authoring).
