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
Client (Cursor / OpenCode / Claude / Spark)
       │
       ▼
┌─────────────────────────────────────────────────────────────┐
│                 McpMultiplexerHandler                       │
│  ┌─────────────────────────────┐  ┌──────────────────────┐  │
│  │    Streamable HTTP          │  │     Legacy SSE       │  │
│  │   (Stateless POSTs)         │  │   (GET Streams)      │  │
│  └──────────────┬──────────────┘  └──────────┬───────────┘  │
└─────────────────┼────────────────────────────┼──────────────┘
                  ▼                            ▼
┌─────────────────────────────────────────────────────────────┐
│              Stateless OAuth Ingress Middleware             │
│        (Local HMAC-SHA256 JWT Signature & Scopes Gate)      │
└──────────────────────────────┬──────────────────────────────┘
                               ▼
┌─────────────────────────────────────────────────────────────┐
│                Registered MCP Tool Handlers                 │
│         (echo, dictionary_lookup, system_info)              │
└─────────────────────────────────────────────────────────────┘
```

---

## Transport Comparison

| Feature | Streamable HTTP (`Stateless: true`) | Legacy SSE (`SSEHandler`) |
| :--- | :--- | :--- |
| **Request Model** | Independent HTTP POSTs | Persistent GET stream + HTTP POSTs |
| **Session State** | None (Self-contained) | In-memory session mapping |
| **Cold-Start Resilience** | 100% resilient | Requires session affinity |
| **Target Clients** | OpenCode, Cursor, Spark, agy | Claude Desktop, legacy SSE clients |
