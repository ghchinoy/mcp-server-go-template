# Architecture Pillars: Production MCP in Go

This guide details the five architectural pillars implemented in `mcp-server-go-template` on `go-sdk v1.9.1` and MCP `2026-07-28`.

## 1. Dual-Transport Ingress Multiplexing (`/mcp`, `/sse`, `/`)

`McpMultiplexerHandler` serves both modern Streamable HTTP (`MCP 2026-07-28` and `2025-xx`) clients and legacy Server-Sent Events (SSE) clients from one ingress layer:

- **Streamable HTTP (`/mcp`, `/`, and `/sse`):** Handles requests carrying `MCP-Protocol-Version` (SEP-2243), `Mcp-Session-Id`, `DELETE`, or bare `POST` without a `?sessionId=` query parameter.
- **Legacy SSE (`/sse`):** Handles `GET` stream establishments, `POST ?sessionId=...` callbacks, and `GET` requests explicitly setting `X-Mcp-Force-Sse: true`. Restricting `X-Mcp-Force-Sse` to `GET` ensures Streamable-HTTP clients that send the header on every request never get misrouted on bare `POST` handshakes.
- **Cross-Origin Defense:** Wrapping ingress with Go's standard `http.NewCrossOriginProtection()` blocks cross-site browser requests while leaving CLI, SDK, and IDE MCP clients unaffected.

## 2. Stateless Serverless Resilience

Configuring `StreamableHTTPOptions` in `multiplexer.go` eliminates session fragility on Cloud Run, AWS ECS, and Fly.io:

- `Stateless: true`: Removes in-memory session state so container cold starts and horizontal autoscaling never emit `404 session not found`.
- `PropagateRequestCancellation: true`: Cancels in-flight Go tool contexts immediately when an HTTP client disconnects under MCP `2026-07-28`.
- `StreamKeepAlive: 25 * time.Second`: Writes SSE comment lines on long-lived POST streams to prevent Google Front End (GFE) or proxy idle timeouts.
- `OnRequestSummary`: Emits redacted JSON-RPC method telemetry to `log/slog` after `MaxRequestBodyBytes` enforcement, avoiding unbounded body buffering in outer HTTP middleware.

> **WriteTimeout Note:** Use `WriteTimeout: 60s` for pure stateless POST servers. If your service holds long-lived legacy SSE streams, `subscriptions/listen` streams, or streaming A2A tasks open past 60 seconds, leave `WriteTimeout: 0` and rely on `ReadHeaderTimeout`, `IdleTimeout`, `PropagateRequestCancellation`, and `StreamKeepAlive`.

## 3. Zero-Trust OAuth 2.1 & SSRF Defense

The server builds on `github.com/modelcontextprotocol/go-sdk/auth` and `github.com/modelcontextprotocol/go-sdk/oauthex`:

1. **RFC 9728 Protected Resource Metadata:** Served via `sdkauth.ProtectedResourceMetadataHandler` at `/.well-known/oauth-protected-resource` (plus `/mcp` and `/sse` path-scoped aliases) and referenced by `WWW-Authenticate` challenges.
2. **RFC 8414 & RFC 9207:** Advertises authorization endpoints and includes `iss` on authorization redirects.
3. **RFC 7591 DCR & Live CIMD:** Supports Dynamic Client Registration alongside HTTPS Client ID Metadata Documents resolved through `SafeHTTPClient()`, which blocks loopback, RFC 1918 private, link-local, multicast, and unspecified IP addresses in `DialContext`, enforces HTTPS-only redirects, and caps response sizes at 64 KiB.
4. **RFC 7636 & RFC 8707:** Enforces mandatory PKCE `S256` and validates `aud` resource claims via `oauthex.MatchesResource`. Bearer tokens are accepted strictly in the `Authorization` header (query-string tokens are rejected per OAuth 2.1).

## 4. Granular Per-Tool Scope Gating (`RequireScope`)

`sdkauth.RequireBearerToken` populates `*sdkauth.TokenInfo` in Go's request context. Wrapping privileged tools in the generic `RequireScope[In, Out any]` decorator verifies required scopes (`admin:access`, `tools:write`) before executing tool business logic, paired with complete `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`).

## 5. Sub-Millisecond Execution & SEP-2549 Caching

1. **Handshake Phase:** 5-minute ephemeral authorization codes exchange for signed HS256 JWT v5 access tokens.
2. **Execution Phase:** Active tool calls verify JWT signatures in memory in under a millisecond with zero database roundtrips.
3. **Client-Side Caching (`SetCacheable`):** Emits `ttlMs` and `cacheScope` (`public` or `private`) on `server/discover`, list responses, and `resources/read`, paired with `SchemaCache` to avoid repeated JSON Schema reflection.
