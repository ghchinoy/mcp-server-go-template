---
title: Architecture Reference
description: Three-layer Go MCP server architecture across go-sdk, mcpkit, and package main.
sidebar:
  order: 1
---

## Three-Layer Architecture

This template separates protocol wire handling, reusable operational plumbing, and application-specific code into three distinct layers:

| Layer | Repository / Package | Responsibilities |
| :--- | :--- | :--- |
| **Spec Core** | [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) | MCP `2026-07-28` wire protocol, transports, JSON Schema validation, `go-sdk/auth` and `go-sdk/oauthex` primitives, middleware seams |
| **Operational Plumbing** | [`github.com/ghchinoy/mcpkit`](https://github.com/ghchinoy/mcpkit) | `transport` (`NewMultiplexer`, `NewHTTPServer`), `netsec` (`SafeHTTPClient`, `ClientIP`, IPv6 `/64` O(1) LRU `IPRateLimiter`, `MaxBodyBytes`), `telemetry` (Cloud Logging JSON, trace correlation, `MCPTelemetryMiddleware`, `StatelessServerLogger`, `ServerHooks`), `authutil` (`RequireScope`, `FetchCIMD`, RFC 8252/8707 helpers), `skills` (SEP-2640 `fs.FS` adapter) |
| **Application** | `package main` (`main.go`, `mcp.go`, `auth.go`) | Domain tools, prompts, resources, embedded `runtime_skills/`, OAuth AS storage and consent flows, CLI, Dockerfile, CI, `scripts/observability.sh` |

---

## Visual Request Pipeline

<img class="dark-only" src="/mcp-server-go-template/images/architecture.webp" alt="Go MCP Server Ingress Architecture (Dark Theme)" />
<img class="light-only" src="/mcp-server-go-template/images/architecture-light.webp" alt="Go MCP Server Ingress Architecture (Light Theme)" />

---

## Ingress Flow

```text
Client (Cursor / OpenCode / Claude / Spark / agy)
       │
       ▼
┌─────────────────────────────────────────────────────────────┐
│  http.NewCrossOriginProtection() + optional OTel Hook       │
└──────────────────────────────┬──────────────────────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│  mcpkit/netsec: IPv6 /64 IPRateLimiter + MaxBodyBytes       │
└──────────────────────────────┬──────────────────────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│  go-sdk/auth.RequireBearerToken                             │
│  (HS256 JWT v5, type=access, issuer, RFC 8707 aud)          │
└──────────────────────────────┬──────────────────────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│  mcpkit/transport.Multiplexer                               │
│  ┌─────────────────────────────┐  ┌──────────────────────┐  │
│  │  Streamable HTTP (/mcp)     │  │   Legacy SSE (/sse)  │  │
│  │  Stateless + 2026-07-28     │  │   (SEP-2596 compat)  │  │
│  └──────────────┬──────────────┘  └──────────┬───────────┘  │
└─────────────────┼────────────────────────────┼──────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│  mcpkit/telemetry.MCPTelemetryMiddleware                    │
│  (Cloud Logging JSON, trace, client_name, duration_us)      │
└──────────────────────────────┬──────────────────────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│  MCP Server Router (mcp.go)                                 │
│  Tools (+ authutil.RequireScope) | Prompts | Completions    │
│  Resources (+ runtime/metrics)   | SEP-2640 mcpkit/skills   │
└─────────────────────────────────────────────────────────────┘
```

---

## Transport Comparison

| Feature | Streamable HTTP (`Stateless: true`) | Legacy SSE (`SSEHandler`) |
| :--- | :--- | :--- |
| **Canonical Endpoint** | `/mcp` (plus `/sse` and `/` aliases) | `/sse` |
| **Request Model** | Independent HTTP POSTs (`server/discover` + SEP-2243 headers) | Persistent GET stream + POST `?sessionId=` |
| **Session State** | None (self-contained) | In-memory session mapping |
| **Cold-Start Resilience** | 100% resilient | Requires session affinity |
| **Target Clients** | OpenCode, Cursor, Gemini Spark, AGY 2.0, `agy` | Legacy SSE MCP clients |
