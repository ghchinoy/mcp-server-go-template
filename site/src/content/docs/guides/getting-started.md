---
title: Quickstart Guide
description: Clone, build, run, and test your Go MCP server in minutes.
---

## Prerequisites

* **Go 1.27.5 or higher** installed.
* **Git** installed.

## 1. Clone the Template

```bash
git clone https://github.com/ghchinoy/mcp-server-go-template.git
cd mcp-server-go-template
```

## 2. Run the Server Locally

```bash
go run .
```

The server starts on port `8080`:
* **Canonical MCP Endpoint (Streamable HTTP):** `http://localhost:8080/mcp`
* **Legacy SSE Alias:** `http://localhost:8080/sse`
* **Protected Resource Metadata (RFC 9728):** `http://localhost:8080/.well-known/oauth-protected-resource`
* **OAuth AS Discovery (RFC 8414):** `http://localhost:8080/.well-known/oauth-authorization-server`
* **Health Liveness Check:** `http://localhost:8080/healthz`

## 3. Generate a Testing Bearer Token

Generate a 24-hour signed JWT v5 token for local tool execution:

```bash
make token UID=developer@example.com

# Include privileged admin scope:
go run . token admin@example.com --scope admin:access
```

## 4. Run the Integration Tests

```bash
make test
```

All client-server integration tests run using Go's standard `httptest.NewServer`, `mcp.StreamableClientTransport`, `mcp.SSEClientTransport`, and `mcp.NewClient`.

---

## 5. Build Interactively with the Agent Skill

To customize tools and integrations without writing boilerplate by hand, open your AI coding assistant (Cursor, OpenCode, Claude Code, Gemini CLI) in this repository and prompt:

> *"Let's start building a production-grade MCP server using the Go template."*

The assistant uses the bundled **`mcp-go-scaffolder`** skill to guide you through defining typed argument structs, implementing dual-emit handlers, configuring stateless transport multiplexing, and generating integration tests.
