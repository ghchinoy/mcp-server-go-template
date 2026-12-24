---
title: Stateless Transports & Multiplexing
description: How McpMultiplexerHandler bridges MCP 2026-07-28 Streamable HTTP and legacy Server-Sent Events.
---

## The Dual-Transport Problem

The MCP client ecosystem spans two transport generations:

1. **Streamable HTTP (`MCP 2026-07-28` & `2025-xx`):** Atomic, stateless HTTP POST requests carrying `MCP-Protocol-Version` and SEP-2243 routing headers (`Mcp-Method`, `Mcp-Name`).
2. **Legacy Server-Sent Events (SSE):** Traditional transport (now in its 12-month SEP-2596 deprecation window) where a client opens a persistent GET stream and posts to a `?sessionId=` callback URL.

## The Solution: `McpMultiplexerHandler`

`McpMultiplexerHandler` inspects incoming HTTP headers and routes requests to the appropriate `go-sdk v1.9.1` transport handler on `/mcp`, `/sse`, and `/`:

```go
func (h *McpMultiplexerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    if r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("X-Mcp-Force-Sse"), "true") {
        h.sseHandler.ServeHTTP(w, r)
        return
    }

    if r.Header.Get("MCP-Protocol-Version") != "" ||
        r.Header.Get("Mcp-Session-Id") != "" ||
        r.Method == http.MethodDelete ||
        (r.Method == http.MethodPost && !hasSessionID) {
        h.streamableHandler.ServeHTTP(w, r)
        return
    }

    h.sseHandler.ServeHTTP(w, r)
}
```

## Production `StreamableHTTPOptions`

Configuring `StreamableHTTPOptions` in `multiplexer.go` hardens serverless deployments on Cloud Run, AWS ECS, and Fly.io:

* **`Stateless: true`:** Removes in-memory session dependencies so container cold starts and horizontal scaling never emit `404 session not found` errors.
* **`PropagateRequestCancellation: true`:** Cancels in-flight Go tool contexts when an HTTP client disconnects under MCP `2026-07-28`.
* **`StreamKeepAlive: 25 * time.Second`:** Emits periodic SSE comments on long-lived POST streams to prevent load balancer idle timeouts.
* **`OnRequestSummary`:** Observes redacted JSON-RPC method metadata via `log/slog` after `MaxRequestBodyBytes` enforcement, avoiding unbounded body buffering in custom HTTP middleware.
