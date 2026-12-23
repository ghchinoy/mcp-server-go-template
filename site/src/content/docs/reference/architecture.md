---
title: Architecture Reference
description: Technical design and request pipeline specifications.
---

## Visual Request Pipeline

<img class="dark-only" src="/mcp-server-go-template/images/architecture.webp" alt="Go MCP Server Ingress Architecture (Dark Theme)" />
<img class="light-only" src="/mcp-server-go-template/images/architecture-light.webp" alt="Go MCP Server Ingress Architecture (Light Theme)" />

---

## Ingress ASCII Flow

```text
Client (Cursor / OpenCode / Claude / Spark / agy)
       │
       ▼
┌─────────────────────────────────────────────────────────────┐
│             http.NewCrossOriginProtection()                 │
└──────────────────────────────┬──────────────────────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│         go-sdk/auth.RequireBearerToken Middleware           │
│   (Stateless HS256 JWT v5, RFC 9728, RFC 8707 aud check)    │
└──────────────────────────────┬──────────────────────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│                 McpMultiplexerHandler                       │
│  ┌─────────────────────────────┐  ┌──────────────────────┐  │
│  │  Streamable HTTP (/mcp)     │  │   Legacy SSE (/sse)  │  │
│  │  Stateless + 2026-07-28     │  │   (SEP-2596 compat)  │  │
│  └──────────────┬──────────────┘  └──────────┬───────────┘  │
└─────────────────┼────────────────────────────┼──────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│   MCP Server (Tools, Prompts, Resource Templates, Complete) │
│   + RequireScope Gate + SEP-2549 SetCacheable + log/slog    │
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
