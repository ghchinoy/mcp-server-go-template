# 🚀 MCP Server Go Template

A deployable, dual-transport, zero-trust **Model Context Protocol (MCP)** server starter template in Go, built on **Go 1.27.5**, `github.com/modelcontextprotocol/go-sdk` v1.9.1, and the **MCP `2026-07-28` specification**.

Designed for serverless platforms (Google Cloud Run, AWS ECS, Fly.io, Kubernetes), this template supports Cursor, Claude Desktop, OpenCode, Gemini Spark, Antigravity Desktop, and the `agy` CLI out of the box.

---

## 🎯 Why Use This Template Beyond `go-sdk`?

The official `modelcontextprotocol/go-sdk` supplies the wire protocol, transport handlers, and resource-server bearer verification. Turning that library into a cloud-ready service still requires wiring authentication, ingress routing, per-tool access control, container hardening, and verification gates. This template ships that service shell ready to clone and deploy:

* **Runnable OAuth 2.1 Public Authorization Server + Cached SSRF-Safe CIMD (`auth.go` + [`mcpkit/authutil`](https://github.com/ghchinoy/mcpkit)):** Pairs `go-sdk/auth` and `go-sdk/oauthex` resource-server validation (`authutil.RequireBearerTokenDynamic` with `503 Retry-After` outage handling) with a complete authorization server (`/api/oauth/register` via `authutil.ValidatePublicClientRegistration`, `/authorize` with PKCE S256, RFC 8252 loopback matching, RFC 9207 `iss`, bounded `authutil.CIMDCache` resolution over `netsec.SafeHTTPClient()`, `/api/oauth/token` with RFC 8707 audience binding, and a local `token` CLI subcommand).
* **Per-Tool Least-Privilege Access Control (`authutil.RequireScope`):** `authutil.RequireBearerTokenDynamic` (wrapping `go-sdk/auth.RequireBearerToken`) gates at the HTTP route level. Generic `authutil.RequireScope[In, Out any]` and `authutil.RequireAnyScope[In, Out any]` decorators read `auth.TokenInfoFromContext` to enforce distinct scopes per tool over a single multiplexed endpoint.
* **Production Dual-Transport Ingress ([`mcpkit/transport`](https://github.com/ghchinoy/mcpkit)):** Exposes `/mcp` as the canonical Streamable HTTP endpoint alongside `/sse` and `/` aliases, routing SEP-2243 `MCP-Protocol-Version` headers to stateless Streamable HTTP while restricting `X-Mcp-Force-Sse` to `GET` requests so edge proxies like Google Front End (GFE) never break Streamable-HTTP POST handshakes.
* **Hardened Cloud Runtime, Rate Limiting & Observability ([`mcpkit/netsec`](https://github.com/ghchinoy/mcpkit) + [`mcpkit/telemetry`](https://github.com/ghchinoy/mcpkit)):** Includes a multi-stage non-root `Dockerfile`, `http.NewCrossOriginProtection()`, zero-dependency bounded per-IP rate limiting with `TRUSTED_PROXY_HOPS`, Cloud Logging JSON `slog` + `X-Cloud-Trace-Context` correlation, `server.AddReceivingMiddleware` telemetry (with an optional OpenTelemetry hook seam), graceful `SIGTERM` shutdown, a starter [`scripts/observability.sh`](scripts/observability.sh) dashboard script ([docs/observability.md](docs/observability.md)), and CI running `go vet`, `-race`, `govulncheck`, and `npm audit`.
* **Agent Plugin & Scaffolder Skill:** Packages `plugin.json`, `mcp.json`, and `skills/mcp-go-scaffolder/SKILL.md` so AI coding assistants can add typed tools, resource templates, completions, and tests autonomously.

---

## 🌟 The Five Production Pillars

1. **Dual-Transport Ingress (`mcpkit/transport`):** Serves Streamable HTTP (`MCP 2026-07-28`) and legacy Server-Sent Events (SSE) from `/mcp`, `/sse`, and `/` behind `http.NewCrossOriginProtection()`.
2. **Stateless Serverless Resilience:** Configures `Stateless: true`, `PropagateRequestCancellation: true`, `StreamKeepAlive`, and redacted `OnRequestSummary` callbacks in `StreamableHTTPOptions` so requests survive Cloud Run cold starts and container recycling without `404 session not found` errors.
3. **Zero-Trust OAuth 2.1 & SSRF Defense (`auth.go` + `mcpkit/netsec` + `mcpkit/authutil`):** Implements RFC 9728 Protected Resource Metadata, RFC 8414 Authorization Server Metadata, RFC 7591 DCR validation, RFC 8707 Resource Indicators, RFC 9207 `iss` responses, constant-time PKCE S256 verification, and bounded SSRF-safe CIMD caching (`authutil.CIMDCache`).
4. **Granular Access-Scoped Tools (`mcpkit/authutil`):** Pairs explicit `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`) with generic `authutil.RequireScope` decorators.
5. **Sub-Millisecond Execution & SEP-2549 Caching (`mcp.go`):** Verifies stateless HS256 JWT v5 tokens in memory without database roundtrips, caches JSON Schema 2020-12 reflection via `SchemaCache`, and emits `ttlMs` and `cacheScope` freshness hints via `SetCacheable`.

---

## 🚀 Quickstart

### Prerequisites
* **Go 1.27.5 or higher** installed.

### 1. Clone & Run Locally
```bash
git clone https://github.com/ghchinoy/mcp-server-go-template.git
cd mcp-server-go-template

# Set a shared local signing key (32+ bytes) so `make token` matches the running server
export JWT_SIGNING_KEY="local-dev-signing-key-at-least-32-bytes-long!"

# Run the server
go run .
```

The server listens on `http://localhost:8080`:
* **Canonical MCP Endpoint (Streamable HTTP):** `http://localhost:8080/mcp`
* **Legacy SSE Alias:** `http://localhost:8080/sse`
* **Protected Resource Metadata (RFC 9728):** `http://localhost:8080/.well-known/oauth-protected-resource`
* **OAuth AS Metadata (RFC 8414):** `http://localhost:8080/.well-known/oauth-authorization-server`
* **Health Check:** `http://localhost:8080/healthz`

### 2. Generate a Local Testing Token
With the same `JWT_SIGNING_KEY` exported:
```bash
make token UID=developer@example.com

# Include privileged admin scope:
go run . token admin@example.com --scope admin:access
```

### 3. Run the Test Suite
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
* **Optional `send_feedback` ([`mcpkit/feedback`](https://github.com/ghchinoy/mcpkit)):** Strictly opt-in feedback tool with pluggable sinks (`SlogSink`, bounded `JSONLSink`, SSRF-safe `WebhookSink`, or custom `Sink`) and per-caller rate limiting; omitted by default until a server calls `feedback.Attach`.

### Exposed Prompts & Argument Completions
* **`guided-lookup`**: Guided dictionary analysis workflow with live prefix autocompletion via `ServerOptions.CompletionHandler`.

### Exposed Resources, Resource Templates & SEP-2640 Skills
* **`template://stats`**: Live memory allocation and uptime metrics in JSON via `runtime/metrics` (`ttlMs: 0`, `cacheScope: "private"`).
* **`lexicon://word/{word}`**: RFC 6570 URI resource template returning structured dictionary entries (`ttlMs: 300000`, `cacheScope: "public"`) with prefix autocompletion on `{word}`.
* **`io.modelcontextprotocol/skills` (SEP-2640 via [`mcpkit/skills`](https://github.com/ghchinoy/mcpkit))**: Embeds `runtime_skills/dictionary-analyst/` (`SKILL.md` + `references/query-guide.md`) and serves `skills/list`, `skills/get`, `resources/directory/read`, and `skill://` `resources/read` with SHA-256 digests and byte sizes. Drop domain skills into `runtime_skills/<name>/SKILL.md` to publish them over MCP automatically.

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

Set `JWT_SIGNING_KEY` (32+ random bytes), `PUBLIC_BASE_URL` (your canonical Cloud Run HTTPS origin), and `TRUSTED_PROXY_HOPS=1` (behind Google Front End) in your Cloud Run service environment variables. The multi-stage [Dockerfile](Dockerfile) compiles with `golang:1.27-alpine` and executes as a non-root user on `alpine:3.21`. To provision Cloud Logging metrics and a Cloud Monitoring dashboard, run `./scripts/observability.sh --project "$GCP_PROJECT" --service mcp-server` (see [docs/observability.md](docs/observability.md)).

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
2. Generates typed Go argument structs with `jsonschema` annotations and explicit `ToolAnnotations`.
3. Implements dual-emit handlers (Markdown text and typed JSON structures).
4. Wires stateless Streamable HTTP, SEP-2549 caching, resource templates, and completions.
5. Writes integration tests in `main_test.go` using `StreamableClientTransport` and verifies with `go test -race ./...`.

For multi-plugin packaging and marketplace indexing, refer to the [`agent-plugin-authoring` toolchain](https://github.com/ghchinoy/agent-skills/tree/main/plugins/agent-plugin-authoring).

---

## 📄 Release History & License

* Release history lives in [CHANGELOG.md](CHANGELOG.md).
* Licensed under Apache-2.0. See [LICENSE](LICENSE) for details.
