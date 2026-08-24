# Architecture Deep Dive: mcp-server-go-template

This document outlines the technical design of `mcp-server-go-template`, covering the dual-transport multiplexer, stateless request handling, and zero-trust authentication pipeline.

---

## 1. Request Lifecycle Overview

![Go MCP Server Ingress Architecture](images/architecture.webp)

```text
Incoming Client Request (Cursor / OpenCode / Claude / Spark)
                          │
                          ▼
             ┌─────────────────────────┐
             │   McpMultiplexerHandler │
             └────────────┬────────────┘
                          │
        ┌─────────────────┴─────────────────┐
        ▼                                   ▼
┌──────────────────────┐          ┌──────────────────────┐
│ Streamable HTTP POST │          │  Legacy SSE Stream   │
│  (Stateless Transport)│          │   (GET /sse stream)  │
└──────────┬───────────┘          └──────────┬───────────┘
           │                                 │
           └────────────────┬────────────────┘
                            ▼
             ┌─────────────────────────────┐
             │    RequireBearer Middleware │
             │  (HMAC-SHA256 JWT Validate) │
             └──────────────┬──────────────┘
                            ▼
             ┌─────────────────────────────┐
             │      MCP Server Router      │
             │  (echo, dictionary_lookup)  │
             └─────────────────────────────┘
```

---

## 2. Dual-Transport Multiplexing

The Go SDK (`github.com/modelcontextprotocol/go-sdk`) provides distinct handlers for SSE and Streamable HTTP:
- `mcp.NewSSEHandler`
- `mcp.NewStreamableHTTPHandler`

Because clients vary in their supported transport implementations, `McpMultiplexerHandler` inspects request characteristics:
1. `X-Mcp-Force-Sse: true` &rarr; Routes to `SSEHandler`.
2. `Mcp-Session-Id` header present or `DELETE` method &rarr; Routes to `StreamableHTTPHandler`.
3. `POST` request without `sessionId` in query params &rarr; Routes to `StreamableHTTPHandler`.
4. `GET` or `POST` with `?sessionId=XYZ` &rarr; Routes to `SSEHandler`.

---

## 3. Stateless Serverless Execution

In standard stateful Streamable HTTP, the server keeps in-memory state mapping session IDs to connections. When deployed to serverless environments (Cloud Run, AWS ECS, Fly.io), cold starts and instance replacement destroy in-memory session maps, returning `404 session not found`.

Setting `Stateless: true` in `StreamableHTTPOptions` treats every request as an independent, atomic execution unit. This ensures:
- Zero dependency on persistent container affinity for tool calls.
- Scale-from-zero compatibility.
- Minimal RAM overhead (~40MB).

---

## 4. Zero-Trust OAuth 2.1 & Dynamic Client Registration

The server acts as both an **OAuth 2.1 Resource Server** and an **Authorization Server**:
- **RFC 9728:** `/.well-known/oauth-protected-resource` advertises resource endpoints and auth servers.
- **RFC 8414:** `/.well-known/oauth-authorization-server` advertises token and registration endpoints.
- **RFC 7591:** `POST /api/oauth/register` enables public dynamic client registration for clients like Gemini Spark.
- **RFC 7636:** PKCE S256 code verifier verification on `/api/oauth/token`.
- **SSRF Defense:** `SafeHTTPClient()` ensures outbound requests when resolving client metadata URLs never connect to internal or private IP subnets.
