# Architecture Pillars: Production MCP in Go

This guide details the five architectural pillars implemented in `mcp-server-go-template` on `go-sdk v1.9.1`, [`github.com/ghchinoy/mcpkit`](https://github.com/ghchinoy/mcpkit), and MCP `2026-07-28`.

## 1. Dual-Transport Ingress Multiplexing (`/mcp`, `/sse`, `/`)

`transport.NewMultiplexer` (from `github.com/ghchinoy/mcpkit/transport`) serves both modern Streamable HTTP (`MCP 2026-07-28` and `2025-xx`) clients and legacy Server-Sent Events (SSE) clients from one ingress layer:

- **Streamable HTTP (`/mcp`, `/`, and `/sse`):** Handles requests carrying `MCP-Protocol-Version` (SEP-2243), `Mcp-Session-Id`, `DELETE`, or bare `POST` without a `?sessionId=` query parameter.
- **Legacy SSE (`/sse`):** Handles `GET` stream establishments, `POST ?sessionId=...` callbacks, and `GET` requests explicitly setting `X-Mcp-Force-Sse: true`. Restricting `X-Mcp-Force-Sse` to `GET` ensures Streamable-HTTP clients that send the header on every request never get misrouted on bare `POST` handshakes.
- **Proxy Buffering & Cross-Origin Defense:** `transport.NewMultiplexer` emits `X-Accel-Buffering: no` on `GET` streams so edge proxies (Google Front End, nginx) flush SSE frames immediately, while Go's standard `http.NewCrossOriginProtection()` blocks cross-site browser requests without affecting CLI, SDK, or IDE clients.

## 2. Stateless Serverless Resilience & Stream Safety

`transport.NewMultiplexer` and `transport.NewHTTPServer` eliminate session fragility and premature stream drops on Cloud Run, AWS ECS, and Fly.io:

- `Stateless: true`: Removes in-memory session state so container cold starts and horizontal autoscaling never emit `404 session not found`.
- `PropagateRequestCancellation: true`: Cancels in-flight Go tool contexts immediately when an HTTP client disconnects under MCP `2026-07-28`.
- `StreamKeepAlive: 25 * time.Second`: Writes SSE comment lines on long-lived POST streams to prevent Google Front End (GFE) or proxy idle timeouts without issuing server-to-client `ping` RPCs (which stateless transports reject).
- `WriteTimeout: 0` (`transport.NewHTTPServer`): Prevents Go's HTTP server from forcibly severing long-lived `subscriptions/listen` and legacy `GET /sse` streams after 60 seconds. `ReadHeaderTimeout` (10s), `IdleTimeout` (120s), `PropagateRequestCancellation`, and `StreamKeepAlive` govern stream lifetimes instead.
- `OnRequestSummary` + `telemetry.MCPTelemetryMiddleware`: `OnRequestSummary` logs pre-dispatch metadata at `Debug` after `MaxRequestBodyBytes` enforcement, while `server.AddReceivingMiddleware(telemetry.MCPTelemetryMiddleware(logger))` emits one canonical Cloud Logging JSON event (`event="mcp_request_completed"`) across both transports with `X-Cloud-Trace-Context` correlation and an opt-in `telemetry.ServerHooks` seam for OpenTelemetry.

## 3. Zero-Trust OAuth 2.1, Rate Limiting & SSRF Defense

The server combines `github.com/modelcontextprotocol/go-sdk/auth`, `github.com/modelcontextprotocol/go-sdk/oauthex`, `mcpkit/netsec`, and `mcpkit/authutil`:

1. **RFC 9728 Protected Resource Metadata:** Served via `sdkauth.ProtectedResourceMetadataHandler` at `/.well-known/oauth-protected-resource` (plus `/mcp` and `/sse` path-scoped aliases) and referenced by `WWW-Authenticate` challenges.
2. **RFC 8414 & RFC 9207:** Advertises authorization endpoints and includes `iss` on authorization redirects.
3. **RFC 7591 DCR & Live CIMD:** Supports Dynamic Client Registration alongside HTTPS Client ID Metadata Documents resolved through `authutil.FetchCIMD` and `netsec.SafeHTTPClient()`, which blocks loopback, RFC 1918 private, link-local, multicast, and unspecified IP addresses in `DialContext`, enforces HTTPS-only redirects, and caps response sizes at 64 KiB.
4. **RFC 7636 & RFC 8707:** Enforces mandatory PKCE `S256` and validates `aud` resource claims via `authutil.MatchesAnyResource` (`oauthex.MatchesResource`). Bearer tokens are accepted strictly in the `Authorization` header (query-string tokens are rejected per OAuth 2.1).
5. **Bounded Rate Limiting & Body Guards:** `netsec.DefaultRateLimiters()` pairs right-to-left `TRUSTED_PROXY_HOPS` IP extraction (`netsec.ClientIP`) with bounded per-IP token buckets (`maxEntries=4096`) and `netsec.MaxBodyBytes` across `/api/oauth/register`, `/authorize`, `/api/oauth/token`, and burst-safe MCP ingress.

## 4. Granular Per-Tool Scope Gating (`authutil.RequireScope`)

`sdkauth.RequireBearerToken` populates `*sdkauth.TokenInfo` in Go's request context. Wrapping privileged tools in the generic `authutil.RequireScope[In, Out any]` decorator verifies required scopes (`admin:access`, `tools:write`) before executing tool business logic, paired with complete `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`).

## 5. Sub-Millisecond Execution & SEP-2549 Caching

1. **Handshake Phase:** 5-minute ephemeral authorization codes exchange for signed HS256 JWT v5 access tokens.
2. **Execution Phase:** Active tool calls verify JWT signatures in memory in under a millisecond with zero database roundtrips.
3. **Client-Side Caching (`SetCacheable`):** Emits `ttlMs` and `cacheScope` (`public` or `private`) on `server/discover`, list responses, and `resources/read`, paired with `SchemaCache` to avoid repeated JSON Schema reflection.
