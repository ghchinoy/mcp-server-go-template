---
title: Stateless Transports & Multiplexing
description: Dual-transport MCP 2026-07-28 Streamable HTTP and legacy SSE ingress using github.com/ghchinoy/mcpkit/transport.
sidebar:
  order: 2
---

## Dual-Transport Ingress via `mcpkit/transport`

Production MCP servers support two client transport generations behind one HTTP surface:

1. **Streamable HTTP (`MCP 2026-07-28` & `2025-xx`):** Stateless HTTP POST requests carrying `MCP-Protocol-Version` and SEP-2243 routing headers (`Mcp-Method`, `Mcp-Name`).
2. **Legacy Server-Sent Events (SSE):** Traditional transport (in its 12-month SEP-2596 deprecation window) where a client opens a persistent `GET` stream and sends messages via `POST ?sessionId=`.

This template imports [`github.com/ghchinoy/mcpkit/transport`](https://github.com/ghchinoy/mcpkit) in `main.go` rather than re-implementing routing boilerplate:

```go
mcpMultiplexer := transport.NewMultiplexer(
    func(_ *http.Request) *mcp.Server { return mcpServer },
    &transport.MultiplexerOptions{
        Logger:           logger,
        TrustedProxyHops: trustedProxyHops,
    },
)
```

`transport.Multiplexer` mounts cleanly on `/mcp` (canonical), `/sse` (legacy alias), and `/{$}` (exact root probe) with deterministic routing:

1. `GET` with `X-Mcp-Force-Sse: true` routes to `SSEHandler`. Restricting the override strictly to `GET` ensures Streamable HTTP clients that attach this header globally never fail on bare `POST` handshakes.
2. Requests carrying `MCP-Protocol-Version`, `Mcp-Session-Id`, HTTP `DELETE`, or `POST` without a `?sessionId=` query parameter route to `StreamableHTTPHandler` without parsing URL queries on the hot path.
3. All other `GET` requests and `POST ?sessionId=` requests fall back to `SSEHandler`.
4. `GET` responses set `X-Accel-Buffering: no` so edge proxies (Google Front End, nginx) flush SSE frames immediately.

## Serverless Defaults & Stream Safety

`transport.NewMultiplexer` and `transport.NewHTTPServer` configure every production stream invariant out of the box:

* **`Stateless: true`:** Removes in-memory session dependencies so Cloud Run cold starts and horizontal autoscaling never emit `404 session not found` errors.
* **`PropagateRequestCancellation: true`:** Cancels in-flight Go tool contexts immediately when a client disconnects under MCP `2026-07-28`.
* **`StreamKeepAlive: 25 * time.Second`:** Emits SSE comment heartbeats on long-lived POST streams to prevent load balancer idle timeouts without issuing server-initiated JSON-RPC `ping` RPCs.
* **Omit `ServerOptions.KeepAlive` on stateless servers:** Stateless transports reject server-to-client `ping` requests; rely on `StreamKeepAlive` instead.
* **`WriteTimeout: 0` (`transport.NewHTTPServer`):** Leaves write deadlines unset so long-lived `subscriptions/listen` and legacy `GET /sse` streams stay open past 60 seconds, while `ReadHeaderTimeout` (`10s`), `ReadTimeout` (`30s`), `IdleTimeout` (`120s`), and `PropagateRequestCancellation` bound server resources.
* **`telemetry.StatelessServerLogger`:** Defaults `StreamableHTTPOptions.Logger` (and `mcp.ServerOptions.Logger` in `mcp.go`) to `LevelWarn`, suppressing ephemeral per-request `server session connected/disconnected` INFO chatter while preserving canonical `mcp_request_completed` logs at `INFO`.
