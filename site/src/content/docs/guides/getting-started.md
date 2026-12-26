---
title: Quickstart Guide
description: Clone, configure, run, and test your Go MCP server locally in minutes.
sidebar:
  order: 1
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

Export a local `JWT_SIGNING_KEY` (32+ bytes) so the server and the local `token` CLI share the same signing secret:

```bash
export JWT_SIGNING_KEY="local-dev-signing-key-at-least-32-bytes-long!"
go run .
```

If `JWT_SIGNING_KEY` is unset during local development, the server generates an ephemeral random key per process (and refuses startup in managed Cloud Run environments where `K_SERVICE` is set). For quick unauthenticated local exploration, set `DISABLE_AUTH=true`.

The server listens on `http://localhost:8080`:
* **Canonical MCP Endpoint (Streamable HTTP):** `http://localhost:8080/mcp`
* **Legacy SSE Alias:** `http://localhost:8080/sse`
* **Protected Resource Metadata (RFC 9728):** `http://localhost:8080/.well-known/oauth-protected-resource`
* **OAuth AS Discovery (RFC 8414):** `http://localhost:8080/.well-known/oauth-authorization-server`
* **Health Liveness Check:** `http://localhost:8080/healthz`

## 3. Generate a Local Testing Token

With the same `JWT_SIGNING_KEY` exported, mint a 24-hour signed HS256 JWT v5 Bearer token:

```bash
make token UID=developer@example.com

# Include privileged admin scope:
go run . token admin@example.com --scope admin:access
```

## 4. Run the Verification Suite

```bash
go vet ./...
go test -race -v ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

The test suite exercises `mcp.StreamableClientTransport`, `mcp.SSEClientTransport`, OAuth 2.1 PKCE `S256`, RFC 9728/8707/9207 discovery and audience checks, SSRF blocking, rate limiting, Cloud Logging telemetry, and SEP-2640 `skills/list` / `resources/directory/read` endpoints end to end.

---

## 5. Customize with the Bundled Agent Skill

Open your AI coding assistant (Cursor, OpenCode, Claude Code, Antigravity) in this repository and prompt:

> *"Follow skills/mcp-go-scaffolder/SKILL.md and scaffold a new dual-emit MCP tool with explicit ToolAnnotations, SEP-2549 SetCacheable hints, and StreamableClientTransport tests."*

The **`mcp-go-scaffolder`** skill guides the assistant to import shared plumbing from `github.com/ghchinoy/mcpkit` while adding your domain tools, resource templates, runtime skills, and tests.
