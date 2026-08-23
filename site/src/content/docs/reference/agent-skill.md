---
title: Bundled Agent Skill
description: How AI coding assistants utilize the mcp-go-scaffolder skill to build custom MCP servers.
---

## Overview

This repository packages a standardized Agent Skill conforming to [agentskills.io](https://agentskills.io) located at `skills/mcp-go-scaffolder/SKILL.md`.

## Using the Skill in AI Assistants

When loaded into an AI coding assistant (Cursor, OpenCode, Claude Code, Gemini CLI), the skill provides autonomous step-by-step guidance to:

1. **Elicit Tool Specifications:** Ask questions regarding custom domain tools and parameters.
2. **Scaffold Type-Safe Structs:** Generate `jsonschema` struct tags.
3. **Add Dual-Emit Handlers:** Implement both Markdown and typed JSON outputs.
4. **Wire Ingress Multiplexing:** Configure Streamable HTTP and SSE routing.
5. **Run Self-Verification:** Write integration tests in `main_test.go` and verify with `go test`.
