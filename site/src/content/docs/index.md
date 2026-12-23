---
title: Production Go MCP Server Template
description: A production-ready, dual-transport, zero-trust Model Context Protocol server in Go.
template: splash
hero:
  tagline: Production-ready, dual-transport, zero-trust Model Context Protocol server starter template in Go (MCP 2026-07-28 & go-sdk v1.9.1).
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
---

## 🌟 The Five Production Pillars

* **Dual-Transport Ingress:** Exposes `/mcp` for modern **Streamable HTTP** (`MCP 2026-07-28`) alongside `/sse` and `/` aliases for legacy **Server-Sent Events (SSE)** clients.
* **Stateless Serverless Mode:** `Stateless: true`, `PropagateRequestCancellation: true`, `StreamKeepAlive`, and redacted `OnRequestSummary` callbacks ensure requests survive Cloud Run cold starts without `404 session not found` errors.
* **Zero-Trust OAuth 2.1:** Built on `go-sdk/auth` and `go-sdk/oauthex` with RFC 9728 Protected Resource Metadata, RFC 7591 DCR, RFC 8707 Resource Indicators, PKCE S256, and SSRF-safe Client ID Metadata Document (CIMD) resolution.
* **Granular Access-Scoped Tools:** Tools declare explicit scopes (`tools:read`, `admin:access`) and complete `ToolAnnotations`. Generic `RequireScope` decorators inspect `auth.TokenInfoFromContext` per tool before execution.
* **Sub-Millisecond Execution & SEP-2549 Caching:** Active tool calls verify stateless HS256 JWT v5 tokens in memory, while `SetCacheable` emits `ttlMs` and `cacheScope` hints across discovery, list, and resource reads.

---

## 📐 Ingress & Security Architecture

<img class="dark-only" src="/mcp-server-go-template/images/architecture.webp" alt="Go MCP Server Ingress Architecture (Dark Theme)" />
<img class="light-only" src="/mcp-server-go-template/images/architecture-light.webp" alt="Go MCP Server Ingress Architecture (Light Theme)" />

---

## 🔌 Supported AI Assistants

* **Cursor (IDE):** Connect over Streamable HTTP (`/mcp`) or SSE (`/sse`) with Bearer header authentication.
* **Claude Desktop:** Remote MCP configuration with auto-reconnect.
* **OpenCode:** Native OAuth 2.1 + CIMD dynamic login flow.
* **Gemini Spark:** Auto-registers via RFC 9728 Protected Resource Metadata and RFC 7591 DCR.
* **Antigravity Desktop (AGY 2.0):** Native desktop MCP client with stream multiplexing.
* **Antigravity CLI (`agy`):** CLI tool execution over stateless Streamable HTTP.
