# 🚀 MCP Server Go Template

A production-grade, dual-transport, zero-trust **Model Context Protocol (MCP)** server starter template in Go, powered by the official `github.com/modelcontextprotocol/go-sdk` v1.9.1 and targeting the **MCP `2026-07-28` specification**.

Designed for serverless platforms (Google Cloud Run, AWS ECS, Fly.io, Kubernetes), this template supports Cursor, Claude Desktop, OpenCode, Gemini Spark, Antigravity Desktop, and the `agy` CLI out of the box.

---

## 🌟 The Five Production Pillars

1. **Dual-Transport Ingress (`multiplexer.go`):** Exposes `/mcp` as the canonical Streamable HTTP endpoint alongside `/sse` and `/` aliases, bridging stateless MCP `2026-07-28` clients and legacy Server-Sent Events (SSE) clients during the SEP-2596 deprecation window.
2. **Stateless Serverless Resilience:** Configures `Stateless: true`, `PropagateRequestCancellation: true`, `StreamKeepAlive`, and redacted `OnRequestSummary` callbacks in `StreamableHTTPOptions` so requests survive Cloud Run cold starts and instance recycling without `404 session not found` errors.
3. **Zero-Trust OAuth 2.1 & SSRF Defense (`auth.go`):** Uses the official `go-sdk/auth` and `go-sdk/oauthex` packages for RFC 9728 Protected Resource Metadata, RFC 8414 Authorization Server Metadata, RFC 7591 Dynamic Client Registration (DCR), RFC 8707 Resource Indicators, RFC 9207 `iss` responses, PKCE S256, and SSRF-safe Client ID Metadata Document (CIMD) resolution via `SafeHTTPClient()`.
4. **Granular Access-Scoped Tools (`auth.go`):** Tools declare explicit required scopes (`tools:read`, `admin:access`) and complete `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`). Generic type-safe decorators (`RequireScope`) read `auth.TokenInfoFromContext` to enforce least privilege per tool.
5. **Sub-Millisecond In-Memory Execution & SEP-2549 Caching:** Active tool calls verify stateless HS256 JWT v5 tokens in memory without database roundtrips, while `SetCacheable` emits `ttlMs` and `cacheScope` hints for `server/discover`, list responses, and resource reads.

---

## 🚀 Quickstart

### Prerequisites
* **Go 1.27.5 or higher** installed.

### 1. Clone & Run Locally
```bash
git clone https://github.com/ghchinoy/mcp-server-go-template.git
cd mcp-server-go-template

# Run the server
go run .
```

The server starts on `http://localhost:8080`:
* **Canonical MCP Endpoint (Streamable HTTP):** `http://localhost:8080/mcp`
* **Legacy SSE Alias:** `http://localhost:8080/sse`
* **Protected Resource Metadata (RFC 9728):** `http://localhost:8080/.well-known/oauth-protected-resource`
* **OAuth AS Metadata (RFC 8414):** `http://localhost:8080/.well-known/oauth-authorization-server`
* **Health Check:** `http://localhost:8080/healthz`

### 2. Generate a Local Testing Token
```bash
make token UID=developer@example.com

# Or include privileged admin scope:
go run . token admin@example.com --scope admin:access
```

### 3. Run Test Suite
```bash
make test
```

---

## 🛠️ Included Tools, Prompts, Resources & Completions

### Exposed Tools (Dual-Emit Markdown + Typed JSON + Icons)
* **`echo`** (*Title:* "Echo Message"): Returns the input payload with character counts and UTC timestamps.
* **`dictionary_lookup`** (*Title:* "Dictionary Lookup"): Searches vocabulary terms across definitions, parts of speech, and categories.
* **`system_info`** (*Title:* "System Diagnostics"): Returns runtime OS, architecture, Go version, CPU count, and uptime.
* **`admin_purge_cache`** (*Title:* "Purge System Cache"): Privileged destructive tool gated by `RequireScope("admin:access", adminPurgeCacheHandler)`.

### Exposed Prompts & Argument Completions
* **`guided-lookup`**: Guided dictionary analysis workflow with live prefix autocompletion via `ServerOptions.CompletionHandler`.

### Exposed Resources & Resource Templates
* **`template://stats`**: Live memory allocation and uptime metrics in JSON (`ttlMs: 0`, `cacheScope: "private"`).
* **`lexicon://word/{word}`**: RFC 6570 URI resource template returning structured dictionary entries (`ttlMs: 300000`, `cacheScope: "public"`) with prefix autocompletion on `{word}`.

---

## 🔌 Connecting AI Assistants

### 1. Cursor (IDE)
* **Settings &rarr; Models &rarr; MCP &rarr; Add New MCP Server**
* **Transport:** `Streamable HTTP` (or legacy `SSE`)
* **URL:** `http://localhost:8080/mcp`
* **Headers:** `Authorization: Bearer <TOKEN>`

### 2. Claude Desktop
Add to `~/Library/Application Support/Claude/claude_desktop_config.json`:
```json
{
  "mcpServers": {
    "go-template-local": {
      "type": "remote",
      "url": "http://localhost:8080/mcp",
      "headers": {
        "Authorization": "Bearer <TOKEN>"
      }
    }
  }
}
```

### 3. OpenCode
Add to `opencode.json`:
```json
{
  "mcp": {
    "go-template-local": {
      "type": "remote",
      "url": "http://localhost:8080/mcp",
      "enabled": true,
      "oauth": {
        "clientId": "https://example.com/metadata.json",
        "authorizationUrl": "http://localhost:8080/authorize",
        "tokenUrl": "http://localhost:8080/api/oauth/token"
      }
    }
  }
}
```

### 4. Gemini Spark
* Enter `https://your-domain.com/mcp` in **Connected Apps**. Spark resolves RFC 9728 metadata from `/.well-known/oauth-protected-resource` and auto-registers via RFC 7591 DCR.

### 5. Antigravity Desktop (AGY 2.0)
* **Settings &rarr; MCP Servers &rarr; Add Server**
* **URL:** `https://your-domain.com/mcp`
* **Transport:** Streamable HTTP (or SSE via `/sse`)
* **Auth:** OAuth 2.1 or Bearer JWT token

### 6. Antigravity CLI (`agy`)
Run agentic tool calls directly from the command line:
```bash
agy run "Search the dictionary for 'wisdom'" --mcp-endpoint https://your-domain.com/mcp
```

---

## ☁️ Deploying to Google Cloud Run

```bash
export GCP_PROJECT="your-gcp-project-id"

# Deploy container with session affinity for legacy SSE fallbacks
make deploy-cloudrun
```

Set `JWT_SIGNING_KEY` (32+ random bytes) and `PUBLIC_BASE_URL` (your canonical Cloud Run HTTPS origin) in your Cloud Run service environment variables. The multi-stage [Dockerfile](Dockerfile) compiles with `golang:1.27-alpine` and executes as a non-root user on `alpine:3.21`.

---

## 🤖 Interactive Building with the Agent Skill

AI coding assistants (Cursor, OpenCode, Claude Code, Gemini CLI) can customize this server using the bundled **`mcp-go-scaffolder`** skill (`skills/mcp-go-scaffolder/SKILL.md`).

### How to Start
Open your AI assistant in this repository and prompt:

> *"Let's start building a production-grade MCP server using the Go template."*

Or with a specific objective:

> *"Scaffold a new MCP tool for querying PostgreSQL with OAuth 2.1 authentication."*

### What the Assistant Does
1. Gathers your custom tool names, parameters, and database or API integrations.
2. Generates typed Go argument structs with `jsonschema` annotations and complete `ToolAnnotations`.
3. Implements dual-emit handlers (Markdown text and typed JSON structures).
4. Wires stateless Streamable HTTP, SEP-2549 caching, resource templates, and completions.
5. Writes integration tests in `main_test.go` using `StreamableClientTransport` and verifies with `go test -race ./...`.

For multi-plugin packaging and marketplace indexing, refer to the [`agent-plugin-authoring` toolchain](https://github.com/ghchinoy/agent-skills/tree/main/plugins/agent-plugin-authoring).

---

## 🧠 Bundled Agent Skill

This repository includes an Agent Skill conforming to [agentskills.io](https://agentskills.io):
* **Location:** `skills/mcp-go-scaffolder/SKILL.md`
* **Purpose:** Instructs AI coding agents on customizing tool schemas, integrating database adapters (Firestore, PostgreSQL, Redis), and auditing OAuth 2.1 security.

---

## 📄 License

Apache-2.0 License. See [LICENSE](LICENSE) for details.
