---
title: Bundled Agent Skill
description: How AI coding assistants utilize the mcp-go-scaffolder skill to build custom MCP servers.
---

## Overview

This repository packages a standardized Agent Skill conforming to [agentskills.io](https://agentskills.io) located at `skills/mcp-go-scaffolder/SKILL.md`.

## Using the Skill in AI Assistants

When loaded into an AI coding assistant (Cursor, OpenCode, Claude Code, Gemini CLI), the skill provides autonomous step-by-step guidance.

### Quickstart Prompt
Open your coding assistant in this repository and prompt:

> *"Let's start building a production-grade MCP server using the Go template."*

Or with a specific domain goal:

> *"Scaffold a new MCP tool for querying SQLite with dual-emit outputs and integration tests."*

### Autonomous Workflow
1. **Elicits Tool Specifications:** Gathers custom domain tools, parameters, and database integrations.
2. **Scaffolds Type-Safe Structs:** Generates `jsonschema` struct tags.
3. **Adds Dual-Emit Handlers:** Implements both Markdown and typed JSON outputs.
4. **Wires Ingress Multiplexing:** Configures stateless Streamable HTTP and SSE routing.
5. **Runs Self-Verification:** Writes integration tests in `main_test.go` and executes `go test`.

For advanced multi-plugin authoring and marketplace management, refer to the [agent-plugin-authoring toolchain](https://github.com/ghchinoy/agent-skills/tree/main/plugins/agent-plugin-authoring).
