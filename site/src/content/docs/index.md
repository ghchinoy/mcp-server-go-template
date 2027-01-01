---
title: Production Go MCP Server Template
description: A production-ready, dual-transport, zero-trust Model Context Protocol server in Go built on go-sdk and mcpkit.
template: splash
hero:
  tagline: Production-ready, dual-transport, zero-trust Model Context Protocol server starter template in Go (MCP 2026-07-28, go-sdk v1.9.1, and github.com/ghchinoy/mcpkit).
  image:
    file: ../../../public/images/mcp_server_go_header.webp
  actions:
    - text: Get Started
      link: /mcp-server-go-template/guides/getting-started/
      icon: right-arrow
      variant: primary
    - text: View on GitHub
      link: https://github.com/ghchinoy/mcp-server-go-template
      icon: external
      variant: secondary
    - text: Explore mcpkit
      link: https://github.com/ghchinoy/mcpkit
      icon: external
      variant: minimal
---

## 🌟 The Five Production Pillars

* **Dual-Transport Ingress (`mcpkit/transport`):** Exposes `/mcp` for **Streamable HTTP** (`MCP 2026-07-28`) alongside `/sse` and `/` aliases for legacy **Server-Sent Events (SSE)** clients, behind `http.NewCrossOriginProtection()` and `transport.NewHTTPServer` (`WriteTimeout: 0`).
* **Stateless Serverless Resilience:** `Stateless: true`, `PropagateRequestCancellation: true`, `StreamKeepAlive`, and `telemetry.StatelessServerLogger` ensure requests survive Cloud Run cold starts without `404 session not found` errors or 60-second stream drops.
* **Zero-Trust OAuth 2.1, Rate Limiting & SSRF Defense (`auth.go` + `mcpkit/netsec` + `mcpkit/authutil`):** Combines `go-sdk/auth` and `go-sdk/oauthex` (RFC 9728, RFC 8414, RFC 7591 DCR, RFC 8707, RFC 9207, PKCE `S256`) with IANA-complete SSRF blocking (`netsec.SafeHTTPClient`), IPv6 `/64` O(1) LRU rate limiters (`netsec.DefaultRateLimiters`), `TRUSTED_PROXY_HOPS` extraction, and fail-closed `K_SERVICE` guardrails.
* **Granular Access-Scoped Tools (`mcpkit/authutil`):** Tools declare explicit scopes (`tools:read`, `admin:access`) and complete `ToolAnnotations`. Generic `authutil.RequireScope` decorators inspect `auth.TokenInfoFromContext` per tool before execution.
* **Observability, SEP-2549 Caching & SEP-2640 Skills (`mcpkit/telemetry` + `mcpkit/skills`):** Emits Cloud Logging JSON `mcp_request_completed` events (`client_name`, `duration_us`, Cloud Trace correlation), advertises `ttlMs` / `cacheScope` hints via `SetCacheable`, and serves embedded `runtime_skills/` over `io.modelcontextprotocol/skills` with SHA-256 digests.

---

## 📐 Ingress & Security Architecture

<img class="dark-only" src="/mcp-server-go-template/images/architecture.webp" alt="Go MCP Server ingress pipeline: AI clients connect through CrossOriginProtection, netsec IPv6 /64 rate limiting and MaxBodyBytes, authutil OAuth 2.1 Bearer JWT verification, transport.Multiplexer routing Streamable HTTP (/mcp) and legacy SSE (/sse), telemetry.MCPTelemetryMiddleware, and the MCP router enforcing per-tool RequireScope and SEP-2640 skills." />
<img class="light-only" src="/mcp-server-go-template/images/architecture-light.webp" alt="Go MCP Server ingress pipeline: AI clients connect through CrossOriginProtection, netsec IPv6 /64 rate limiting and MaxBodyBytes, authutil OAuth 2.1 Bearer JWT verification, transport.Multiplexer routing Streamable HTTP (/mcp) and legacy SSE (/sse), telemetry.MCPTelemetryMiddleware, and the MCP router enforcing per-tool RequireScope and SEP-2640 skills." />

---

## 🔌 Supported AI Assistants

* **Cursor (IDE):** Connect over Streamable HTTP (`/mcp`) or SSE (`/sse`) with Bearer header authentication.
* **Claude Desktop:** Remote MCP configuration with auto-reconnect.
* **OpenCode:** Native OAuth 2.1, CIMD dynamic login, and `subscriptions/listen` streams.
* **Gemini Spark:** Auto-registers via RFC 9728 Protected Resource Metadata and RFC 7591 DCR.
* **Antigravity Desktop (AGY 2.0):** Native desktop MCP client with stream multiplexing.
* **Antigravity CLI (`agy`):** CLI tool execution over stateless Streamable HTTP.

---

## 📚 Deep Dives & Companion Resources

* [github.com/ghchinoy/mcpkit](https://github.com/ghchinoy/mcpkit): Shared zero-framework Go library (`transport`, `netsec`, `telemetry`, `authutil`, `skills`) imported by this template.
* [Converting from MCP Prompts to MCP Skills with mcpkit](https://ghc.wtf/writing/converting-mcp-prompts-to-mcp-skills-with-mcpkit/): End-to-end SEP-2640 migration guide and before/after payload benchmarks from `eldamo-server`.
* [Modernizing the Go MCP Server Template](https://ghc.wtf/writing/modernizing-the-go-mcp-server-template-for-2026-07-28/): Engineering deep dive covering `MCP 2026-07-28`, `mcpkit` extraction, and a live Cloud Run case study.
* [How to Build a Production-Ready, Secure MCP Server in Go](https://ghc.wtf/writing/how-to-create-a-production-ready-secure-mcp-server-in-go/): Architectural foundations for serverless OAuth 2.1 Go MCP servers.
