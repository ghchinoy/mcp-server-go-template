---
title: Production Go MCP Server Template
description: A production-ready, dual-transport, zero-trust Model Context Protocol server in Go.
template: splash
hero:
  tagline: Production-ready, dual-transport, zero-trust Model Context Protocol server starter template in Go.
  image:
    file: ../../../public/images/mcp_server_go_header.webp
  actions:
    - text: Get Started
      link: /guides/getting-started/
      icon: right-arrow
      variant: primary
    - text: View on GitHub
      link: https://github.com/ghchinoy/mcp-server-go-template
      icon: external
      variant: secondary
---

## 🌟 The Four Production Pillars

* **Dual-Transport Ingress:** A single HTTP multiplexer endpoint (`/sse` and `/`) serves both modern **Streamable HTTP** and legacy **Server-Sent Events (SSE)**.
* **Stateless Serverless Mode:** `Stateless: true` in `StreamableHTTPOptions` ensures requests survive Cloud Run cold starts and container recycling without `404 session not found` errors.
* **Zero-Trust OAuth 2.1:** Supports **RFC 7591 Dynamic Client Registration (DCR)**, Client ID Metadata Documents (CIMD), and PKCE S256 with an SSRF-safe connection dialer.
* **Sub-Millisecond Execution:** Ephemeral auth codes use TTL stores during handshakes, while active tool queries validate stateless signed HMAC-SHA256 JWTs locally in memory.

---

## 📐 Ingress & Security Architecture

![Go MCP Server Ingress Architecture](/images/architecture.webp)

---

## 🔌 Supported AI Assistants

* **Cursor (IDE):** Connect over SSE with Bearer header authentication.
* **Claude Desktop:** Remote MCP configuration with auto-reconnect.
* **OpenCode:** Native OAuth 2.1 + CIMD dynamic login flow.
* **Gemini Spark:** Auto-registers via RFC 9728 and RFC 7591 DCR seamlessly.
