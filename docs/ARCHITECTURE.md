# Architecture Deep Dive: mcp-server-go-template

This document outlines the technical architecture of `mcp-server-go-template` on Go 1.27.5, `github.com/modelcontextprotocol/go-sdk` v1.9.1, and the MCP `2026-07-28` specification.

---

## 1. Request Lifecycle Overview

![Go MCP Server Ingress Architecture](images/architecture.webp)

```text
Incoming Client Request (Cursor / OpenCode / Claude / Spark / agy)
                          │
                          ▼
             ┌─────────────────────────────┐
             │ http.NewCrossOriginProtection│
             └──────────────┬──────────────┘
                            ▼
             ┌─────────────────────────────┐
             │  sdkauth.RequireBearerToken │
             │ (HS256 JWT v5 + RFC 8707 aud)│
             │   (auth.TokenInfo in ctx)   │
             └──────────────┬──────────────┘
                            ▼
             ┌─────────────────────────────┐
             │    McpMultiplexerHandler    │
             └──────────────┬──────────────┘
                            │
        ┌───────────────────┴───────────────────┐
        ▼                                       ▼
┌──────────────────────┐              ┌──────────────────────┐
│ Streamable HTTP (/mcp)│             │  Legacy SSE (/sse)   │
│ Stateless + 2026-07-28│             │  (GET /sse stream)   │
│ OnRequestSummary     │              │                      │
└──────────┬───────────┘              └──────────┬───────────┘
           │                                     │
           └──────────────────┬──────────────────┘
                              ▼
             ┌─────────────────────────────┐
             │      MCP Server Router      │
             │  (SetCacheable + Complete)  │
             │                             │
             │  ┌───────────────────────┐  │
             │  │   Baseline Tools      │  │
             │  │ (echo, dict_lookup)   │  │
             │  └───────────────────────┘  │
             │  ┌───────────────────────┐  │
             │  │ RequireScope Decorator│  │
             │  │ (admin_purge_cache)   │  │
             │  └───────────────────────┘  │
             └─────────────────────────────┘
```

---

## 2. Dual-Transport Multiplexing

`transport.Multiplexer` (from [`github.com/ghchinoy/mcpkit/transport`](https://github.com/ghchinoy/mcpkit)) combines `mcp.NewStreamableHTTPHandler` and `mcp.NewSSEHandler` across `/mcp`, `/sse`, and `/{$}`:

1. `GET` with `X-Mcp-Force-Sse: true` &rarr; Routes to `SSEHandler` (restricted to `GET` so Streamable-HTTP clients sending the header on bare `POST` handshakes are never misrouted).
2. `MCP-Protocol-Version` header (SEP-2243), `Mcp-Session-Id` header, or `DELETE` method &rarr; Routes to `StreamableHTTPHandler`.
3. `POST` request without a `?sessionId=` query parameter &rarr; Routes to `StreamableHTTPHandler`.
4. `GET` or `POST` with `?sessionId=` &rarr; Routes to `SSEHandler`.

---

## 3. Stateless Serverless Execution & Caching

Configuring `StreamableHTTPOptions` via [`github.com/ghchinoy/mcpkit/transport`](https://github.com/ghchinoy/mcpkit) eliminates session fragility on Cloud Run, AWS ECS, and Fly.io:

- `Stateless: true`: Treats every POST request as an independent, atomic execution unit with zero in-memory session state.
- `PropagateRequestCancellation: true`: Cancels in-flight Go tool contexts when a client disconnects under MCP `2026-07-28`.
- `StreamKeepAlive: 25 * time.Second`: Writes SSE comment keep-alives on long-lived POST streams to prevent reverse-proxy idle timeouts.
- `OnRequestSummary`: Emits redacted JSON-RPC method telemetry to `log/slog` after `MaxRequestBodyBytes` enforcement.
- `SetCacheable` & `SchemaCache`: Advertises SEP-2549 `ttlMs` and `cacheScope` freshness hints on `server/discover`, list responses, and `resources/read`, while caching JSON Schema 2020-12 reflection.

---

## 4. Zero-Trust OAuth 2.1 & SSRF Defense

The server acts as both an **OAuth 2.1 Resource Server** (using `go-sdk/auth` and `go-sdk/oauthex`) and an **Authorization Server**:

- **RFC 9728:** `sdkauth.ProtectedResourceMetadataHandler` serves Protected Resource Metadata at `/.well-known/oauth-protected-resource` (plus `/mcp` and `/sse` path-scoped aliases).
- **RFC 8414 & RFC 9207:** `/.well-known/oauth-authorization-server` advertises endpoints and `/authorize` includes `iss` on redirects.
- **RFC 7591 & Live CIMD:** `POST /api/oauth/register` handles public Dynamic Client Registration, while HTTPS `client_id` URLs resolve live through `SafeHTTPClient()` with strict `redirect_uri` verification.
- **RFC 7636 & RFC 8707:** Enforces mandatory PKCE `S256` on `/api/oauth/token` and validates `aud` resource claims via `oauthex.MatchesResource`.
- **SSRF Defense:** `netsec.SafeHTTPClient()` (from [`github.com/ghchinoy/mcpkit/netsec`](https://github.com/ghchinoy/mcpkit)) blocks loopback, RFC 1918 private, link-local, multicast, and unspecified IP addresses in `DialContext`, allows HTTPS-only redirects, and caps metadata payloads at 64 KiB.

---

## 5. Granular Tool Authorization & Least Privilege

Authentication (verifying identity) is decoupled from Authorization (verifying tool permissions):

1. **Ingress Verification:** `sdkauth.RequireBearerToken` invokes `AuthServer.VerifyToken`, validates HS256 JWT v5 signatures, expiration, and RFC 8707 audience claims, and stores `*sdkauth.TokenInfo` in `context.Context`.
2. **Generic Scope Decorators:** Privileged tool handlers wrap business logic with `RequireScope[In, Out](requiredScope, handler)`.
3. **Execution Boundary:** When an unprivileged caller invokes a restricted tool (for example, calling `admin_purge_cache` with only `tools:read`), `RequireScope` halts execution before touching handler logic and returns an actionable `CallToolResult{IsError: true}` response.
