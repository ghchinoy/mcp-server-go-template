# Architecture Pillars: Production MCP in Go

This guide details the architectural choices required when building production-grade Model Context Protocol (MCP) servers in Go.

## 1. Dual-Transport Ingress Multiplexing

The MCP ecosystem includes both legacy SSE clients and modern Streamable HTTP clients:
- **Claude Desktop:** Expects an initial `GET /sse` stream connection, followed by POSTs referencing the received `sessionId`.
- **OpenCode & Cursor:** Support Streamable HTTP where POST requests carry an `Mcp-Session-Id` header or are self-contained.
- **Gemini Spark:** Discovers endpoints via RFC 9728 and communicates over Streamable HTTP.

### Multiplexer Implementation
```go
func (h *McpMultiplexerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    if r.Header.Get("Mcp-Session-Id") != "" || r.Method == "DELETE" || (r.Method == "POST" && !hasSessionID(r)) {
        h.streamableHandler.ServeHTTP(w, r)
        return
    }
    h.sseHandler.ServeHTTP(w, r)
}
```

## 2. Stateless Serverless Mode

Configuring `Stateless: true` in `StreamableHTTPOptions` removes in-memory session requirements:
- Each incoming POST request instantiates a temporary, self-contained transport.
- Container scaling and restarts on Cloud Run or AWS ECS never return `404 session not found`.
- Read-only tools execute deterministically and atomically.

## 3. Zero-Trust Dynamic Identity & SSRF Defense

Clients provide their identity via:
1. **Client ID Metadata Documents (CIMD):** `client_id` is an HTTPS URL resolving to metadata.
2. **Dynamic Client Registration (DCR - RFC 7591):** Public client registration for assistants like Gemini Spark.

To prevent SSRF attacks when fetching client metadata documents, outbound HTTP requests must pass through a custom dialer blocking loopback and private IP addresses (`SafeHTTPClient()`).

## 4. Sub-Millisecond Tool Execution

Authentication is divided into two phases:
1. **Handshake Phase:** 5-minute ephemeral authorization codes exchanged for a signed Bearer JWT.
2. **Execution Phase:** Active tool requests validate HMAC-SHA256 signatures locally in memory in `<1ms`, bypassing database roundtrips.
