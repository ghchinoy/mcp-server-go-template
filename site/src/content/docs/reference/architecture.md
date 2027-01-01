---
title: Architecture Reference
description: Three-layer Go MCP server architecture across go-sdk, mcpkit, and package main.
sidebar:
  order: 1
---

## Three-Layer Architecture

This template splits wire protocol handling, shared plumbing, and domain code into three layers. Each layer has a clear owner:

| Layer | Repository / Package | Responsibilities |
| :--- | :--- | :--- |
| **Spec Core** | [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) | MCP `2026-07-28` wire protocol, transports, JSON Schema checks, `auth` / `oauthex` types, and middleware hooks |
| **Shared Plumbing** | [`github.com/ghchinoy/mcpkit`](https://github.com/ghchinoy/mcpkit) | `transport` (HTTP + stdio), `netsec` (SSRF, CORS, rate limits), `telemetry` (Cloud Logging, traces, redaction), `authutil` (OAuth 2.1, CIMD cache, scopes), `skills` (SEP-2640), and opt-in `feedback` |
| **Application** | `package main` (`main.go`, `mcp.go`, `auth.go`) | Domain tools, prompts, resources, embedded `runtime_skills/`, OAuth storage and consent UI, CLI, Dockerfile, and CI |

---

## Visual Request Pipeline

<img class="dark-only" src="/mcp-server-go-template/images/architecture.webp" alt="Go MCP Server ingress pipeline: AI clients connect through CrossOriginProtection, netsec IPv6 /64 rate limiting and MaxBodyBytes, authutil OAuth 2.1 Bearer JWT verification, transport.Multiplexer routing Streamable HTTP (/mcp) and legacy SSE (/sse), telemetry.MCPTelemetryMiddleware, and the MCP router enforcing per-tool RequireScope and SEP-2640 skills." />
<img class="light-only" src="/mcp-server-go-template/images/architecture-light.webp" alt="Go MCP Server ingress pipeline: AI clients connect through CrossOriginProtection, netsec IPv6 /64 rate limiting and MaxBodyBytes, authutil OAuth 2.1 Bearer JWT verification, transport.Multiplexer routing Streamable HTTP (/mcp) and legacy SSE (/sse), telemetry.MCPTelemetryMiddleware, and the MCP router enforcing per-tool RequireScope and SEP-2640 skills." />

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
│  authutil.RequireBearerTokenDynamic (wrapping go-sdk/auth)  │
│  (HS256 JWT v5, issuer, RFC 8707 aud, 503 Retry-After)      │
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
