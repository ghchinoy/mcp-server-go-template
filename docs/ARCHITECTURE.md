# Architecture Deep Dive: mcp-server-go-template

This document outlines the technical architecture of `mcp-server-go-template` on Go 1.27.5, `github.com/modelcontextprotocol/go-sdk` v1.9.1, [`github.com/ghchinoy/mcpkit`](https://github.com/ghchinoy/mcpkit) v0.5.0, and the MCP `2026-07-28` specification.

---

## 1. Three-Layer Separation

| Layer | Repository / Package | Responsibilities |
| :--- | :--- | :--- |
| **Spec Core** | [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) | Wire protocol, transports, JSON Schema validation, `go-sdk/auth` and `go-sdk/oauthex` primitives, middleware seams |
| **Operational Plumbing** | [`github.com/ghchinoy/mcpkit`](https://github.com/ghchinoy/mcpkit) | `transport`, `netsec`, `telemetry`, `authutil`, `skills` (SEP-2640 `fs.FS` adapter), and opt-in `feedback` (`send_feedback` tool + pluggable sinks) |
| **Application** | `package main` (`main.go`, `mcp.go`, `auth.go`) | Domain tools, prompts, resources, embedded `runtime_skills/`, OAuth AS storage and consent UI, CLI, Dockerfile, CI, `scripts/observability.sh` |

---

## 2. Request Lifecycle Overview

![Go MCP Server Ingress Architecture](images/architecture.webp)

```text
Incoming Client Request (Cursor / OpenCode / Claude / Spark / agy)
                          │
                          ▼
             ┌───────────────────────────────┐
             │ http.NewCrossOriginProtection  │
             │ + optional OTel ServerHooks    │
             └──────────────┬────────────────┘
                            ▼
             ┌───────────────────────────────┐
             │ mcpkit/netsec: IPRateLimiter   │
             │ (IPv6 /64 O(1) LRU) + MaxBody  │
             └──────────────┬────────────────┘
                            ▼
             ┌───────────────────────────────┐
             │ authutil.RequireBearerToken   │
             │ Dynamic (go-sdk/auth + 503)   │
             │ (HS256 JWT v5, issuer, aud)   │
             └──────────────┬────────────────┘
                            ▼
             ┌───────────────────────────────┐
             │  mcpkit/transport.Multiplexer  │
             └──────────────┬────────────────┘
                            │
        ┌───────────────────┴───────────────────┐
        ▼                                       ▼
┌──────────────────────┐              ┌──────────────────────┐
│ Streamable HTTP (/mcp)│             │  Legacy SSE (/sse)   │
│ Stateless + 2026-07-28│             │  (GET /sse stream)   │
│ StreamKeepAlive (25s) │             │  X-Accel-Buffering   │
└──────────┬───────────┘              └──────────┬───────────┘
           │                                     │
           └──────────────────┬──────────────────┘
                              ▼
             ┌───────────────────────────────┐
             │ mcpkit/telemetry Middleware    │
             │ (Cloud Logging, trace, us)     │
             └──────────────┬────────────────┘
                            ▼
             ┌───────────────────────────────┐
             │      MCP Server Router         │
             │  (SetCacheable + Complete)     │
             │                                │
             │  ┌──────────────────────────┐  │
             │  │ Baseline Tools & Prompts │  │
             │  ├──────────────────────────┤  │
             │  │ authutil.RequireScope    │  │
             │  ├──────────────────────────┤  │
             │  │ SEP-2640 mcpkit/skills   │  │
             │  └──────────────────────────┘  │
             └────────────────────────────────┘
```

---

## 3. Dual-Transport Multiplexing & Stream Safety

`transport.Multiplexer` (from [`github.com/ghchinoy/mcpkit/transport`](https://github.com/ghchinoy/mcpkit)) combines `mcp.NewStreamableHTTPHandler` and `mcp.NewSSEHandler` across `/mcp`, `/sse`, and `/{$}`:

1. `GET` with `X-Mcp-Force-Sse: true` routes to `SSEHandler` (restricted to `GET` so Streamable HTTP clients sending the header on bare `POST` handshakes are never misrouted).
2. `MCP-Protocol-Version` header (SEP-2243), `Mcp-Session-Id` header, `DELETE` method, or `POST` without a query string routes to `StreamableHTTPHandler` without parsing URL queries.
3. `POST` with a `?sessionId=` query parameter and `GET` requests route to `SSEHandler`, setting `X-Accel-Buffering: no` on `GET` responses.
4. `transport.NewHTTPServer` leaves `WriteTimeout: 0` so long-lived `subscriptions/listen` and legacy `GET /sse` streams stay open past 60 seconds, while `Stateless: true`, `PropagateRequestCancellation: true`, and `StreamKeepAlive: 25s` govern stream lifetimes without server-initiated `ping` RPCs.

---

## 4. Zero-Trust OAuth 2.1, Rate Limiting & SSRF Defense

The server combines `go-sdk/auth`, `go-sdk/oauthex`, `mcpkit/netsec`, and `mcpkit/authutil`:

- **RFC 9728, RFC 8414 & RFC 9207:** `authutil.ProtectedResourceMetadataHandler` serves Protected Resource Metadata at `/.well-known/oauth-protected-resource`, `/mcp`, and `/sse`. `authutil.AuthServerMetadataHandler` serves RFC 8414 metadata at `/.well-known/oauth-authorization-server` and omits empty `jwks_uri` fields. `authutil.BuildAuthorizationRedirect` binds `iss`.
- **RFC 7591 DCR & Cached CIMD:** `POST /api/oauth/register` checks public clients via `authutil.ValidatePublicClientRegistration` and stores them in bounded memory (`maxRegisteredClients = 4096`). HTTPS `client_id` URLs resolve through `authutil.CIMDCache` over `netsec.SafeHTTPClient()`, honoring `Cache-Control`, `ETag`, and per-URL singleflight.
- **PKCE S256 & Dynamic Bearer Middleware:** `HandleAuthorize` and `HandleTokenExchange` call `authutil.ParseAuthorizeRequest`, `authutil.IsValidPKCEVerifier`, and constant-time `authutil.VerifyPKCEVerifier`. `AuthServer.RequireBearer` calls `authutil.RequireBearerTokenDynamic` for per-request `resource_metadata` headers and `HTTP 503` + `Retry-After` responses on `authutil.ErrTemporarilyUnavailable`.
- **SSRF Defense:** `netsec.SafeHTTPClient()` checks target IPs in `net.Dialer.Control` so Happy Eyeballs dual-stack fallback still works. It blocks loopback, private, link-local, CGNAT, NAT64, IPv4-mapped IPv6, multicast, and unspecified ranges via `net/netip.Addr.Unmap()`. It refuses CIMD redirects and caps responses at 64 KiB.
- **Rate Limiting & Proxy Extraction:** `netsec.DefaultRateLimiters()` enforces bounded IPv6 `/64` O(1) LRU token buckets and `netsec.MaxBodyBytes` using right-to-left `TRUSTED_PROXY_HOPS` `X-Forwarded-For` extraction.
- **Production Fail-Closed Checks:** When `K_SERVICE` is set on Cloud Run, startup requires a 32+ byte `JWT_SIGNING_KEY` and `/authorize` returns `501 Not Implemented` until an identity provider is wired.

---

## 5. Granular Tool Authorization, Telemetry & SEP-2640 Skills

- **Per-Tool Least Privilege:** `authutil.RequireScope[In, Out]` inspects `*sdkauth.TokenInfo` before entering privileged tool handlers (`admin_purge_cache`), returning an actionable `CallToolResult{IsError: true}` when scopes are missing.
- **Cloud Logging Telemetry:** `telemetry.MCPTelemetryMiddleware` emits one canonical `mcp_request_completed` JSON record per call (`method`, `tool`/`prompt`/`resource`, `sub`, `client_name`, `client_version`, `transport`, `protocol_version`, `duration_ms`, `duration_us`, `is_error`, `ok`), while `telemetry.StatelessServerLogger` silences ephemeral stateless session lifecycle chatter.
- **SEP-2640 Skills (`io.modelcontextprotocol/skills`):** `mcpkit/skills` embeds `runtime_skills/`, rejects symlinks, enforces `512`-file and `16 MiB` limits before reading files into memory, precomputes UTF-8 text and `sha256:` digests, and serves `skills/list`, `skills/get`, `resources/directory/read`, and `skill://` `resources/read` handlers.
