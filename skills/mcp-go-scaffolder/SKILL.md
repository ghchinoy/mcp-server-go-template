---
name: mcp-go-scaffolder
description: Autonomously scaffolds, customizes, tests, and deploys production-grade Model Context Protocol (MCP) servers in Go using the official go-sdk, github.com/ghchinoy/mcpkit, dual-transport multiplexing (Stateless Streamable HTTP + SSE), and zero-trust OAuth 2.1 authentication.
license: Apache-2.0
metadata:
  version: "2.3.0"
  trigger: When creating, scaffolding, customizing, or auditing a Go MCP server.
---

# MCP Go Scaffolder

Scaffolds and customizes production Go Model Context Protocol (MCP) servers on `github.com/modelcontextprotocol/go-sdk` v1.9.1, [`github.com/ghchinoy/mcpkit`](https://github.com/ghchinoy/mcpkit), and the MCP `2026-07-28` specification.

## Shared Plumbing via `github.com/ghchinoy/mcpkit`

Import stateless transport, network security, observability, and authorization helpers from `github.com/ghchinoy/mcpkit` (depends strictly on Go stdlib, `go-sdk`, and `go.yaml.in/yaml/v3`) rather than re-implementing them in `package main`:

- `github.com/ghchinoy/mcpkit/transport`: `NewMultiplexer` (`Stateless: true`, SEP-2243 `MCP-Protocol-Version` routing, `GET`-only `X-Mcp-Force-Sse`, `StreamKeepAlive`, `X-Accel-Buffering: no`), `RunStdio` for local CLI/stdio servers, and hardened `NewHTTPServer` (`WriteTimeout: 0`, `ReadTimeout: 0`, `ReadHeaderTimeout: 10s`, `MaxHeaderBytes: 1 MiB`).
- `github.com/ghchinoy/mcpkit/netsec`: `SafeHTTPClient()` SSRF dialer (`net.Dialer.Control` with Happy Eyeballs), `ParseTrustedProxyHops`, right-to-left `ClientIP(r, hops)`, bounded `IPRateLimiter` / `DefaultRateLimiters()`, `MaxBodyBytes`, `IsLoopbackBind`, and exact-match `NewOriginPolicy` CORS middleware.
- `github.com/ghchinoy/mcpkit/telemetry`: Cloud Logging JSON `slog` (`NewLogger`, stderr-safe `NewStderrLogger`), `RequestLogger` (`X-Cloud-Trace-Context` and W3C `traceparent` to `trace`, `spanId`, `trace_sampled`), canonical `MCPTelemetryMiddleware` (`event="mcp_request_completed"` with request-scoped `AddAttrs`), `RecoveryMiddleware`, composable `NewRedactingHandler`, and opt-in `ServerHooks` for OpenTelemetry.
- `github.com/ghchinoy/mcpkit/authutil`: Per-tool `RequireScope` and `RequireAnyScope` decorators, fail-closed `StaticBearerMiddleware`, and `RequireBearerTokenDynamic` (with `503 Retry-After` outage mapping). Also provides `FetchCIMD`, `CIMDCache`, PKCE `S256` and RFC 9207 redirect helpers, `ValidatePublicClientRegistration`, RFC 8414 / 9728 metadata handlers, `WriteOAuthError`, and `RequestBaseURLWithProxyHops`.
- `github.com/ghchinoy/mcpkit/skills`: SEP-2640 (`io.modelcontextprotocol/skills`) Agent Skills adapter over `embed.FS` or `os.DirFS` (`ApplyCapabilities`, `Register`, `skills/list`, `skills/get`, `resources/directory/read`, and `skill://` `resources/read`). Drop runtime domain skills into `runtime_skills/<name>/SKILL.md` (distinct from this build-time scaffolder skill).
- `github.com/ghchinoy/mcpkit/feedback`: Opt-in `send_feedback` MCP tool (`feedback.Attach`) with client and caller metadata, a shareable `RateLimiter` (keyed by verified `subject` or `client_id`), `RequiredScope` / `RequiredScopes` hooks, and pluggable sinks (`SlogSink`, `os.OpenRoot`-hardened `JSONLSink`, `WebhookSink`, or a custom `Sink`). Attach only when a server configures a sink.

Keep stateful persistence (in-memory maps, Firestore, PostgreSQL, Redis), OAuth consent flows, domain tools, prompts, resources, A2A executors, and CLI flags in `package main`.

## The Five Production Pillars

Every Go MCP server constructed by this skill enforces five architectural pillars:

1. **Dual-Transport Ingress (`mcpkit/transport`):** Exposes `/mcp` as the canonical Streamable HTTP endpoint alongside `/sse` and `/` aliases. Routes SEP-2243 `MCP-Protocol-Version` headers to Streamable HTTP and restricts `X-Mcp-Force-Sse` to `GET` requests.
2. **Stateless Serverless Resilience (`mcpkit/transport` + `mcpkit/telemetry`):** Sets `Stateless: true`, `PropagateRequestCancellation: true`, `StreamKeepAlive`, and `WriteTimeout: 0` via `transport.NewMultiplexer` and `transport.NewHTTPServer`. Cloud Run, ECS, and Fly.io deploys survive cold starts without `404 session not found` errors or 60-second stream drops.
3. **Zero-Trust Identity, Rate Limiting & SSRF Defense (`auth.go` + `mcpkit/netsec` + `mcpkit/authutil`):** Wires `authutil.RequireBearerTokenDynamic` (`503 Retry-After`), RFC 8414/9728 metadata handlers, `ValidatePublicClientRegistration`, `CIMDCache`, constant-time `VerifyPKCEVerifier`, and `BuildAuthorizationRedirect`. Pairs them with `netsec.SafeHTTPClient()`, `DefaultRateLimiters()`, `MaxBodyBytes`, and `TRUSTED_PROXY_HOPS`.
4. **Granular Access-Scoped Tools (`mcpkit/authutil`):** Tools declare explicit scopes (`tools:read`, `admin:access`) and complete `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`). Generic type-safe decorators (`authutil.RequireScope`, `authutil.RequireAnyScope`) inspect `auth.TokenInfoFromContext` before executing tool handlers.
5. **Sub-Millisecond Execution, Telemetry & SEP-2549 Caching (`mcp.go` + `mcpkit/telemetry`):** Active tool queries verify stateless HS256 JWT v5 tokens in memory without database roundtrips, emit canonical `event="mcp_request_completed"` JSON logs via `telemetry.MCPTelemetryMiddleware`, and emit `ttlMs` and `cacheScope` freshness hints via `SetCacheable`.

---

## Interactive Scaffolding Workflow

Follow these steps when creating or customizing a Go MCP server:

### 1. Gather Tool & Domain Requirements
Identify:
- **Tool Names & Functions:** Actions the assistant invokes.
- **Argument Schemas:** Required and optional inputs.
- **Explicit Risk Boundaries (`ToolAnnotations`):** Set `ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, and `OpenWorldHint` explicitly on every tool. Omitted `DestructiveHint` and `OpenWorldHint` fields default to `true` under the MCP specification.
- **Resources & Completions:** Dynamic RFC 6570 URI templates (`AddResourceTemplate`) and prefix autocompletion targets (`CompletionHandler`).
- **Authentication Strategy:** Local bypass (`DISABLE_AUTH=true`), Bearer JWT, or full OAuth 2.1 with `PUBLIC_BASE_URL` and `TRUSTED_PROXY_HOPS` (`1` on Cloud Run behind Google Front End).
- **Streaming Timeout & Heartbeat Rules:** Use `transport.NewHTTPServer` (`WriteTimeout: 0`) so long-lived `subscriptions/listen` and legacy `GET /sse` streams are never severed at 60 seconds, and omit `ServerOptions.KeepAlive` when `StreamableHTTPOptions.Stateless` is `true` (stateless transports reject server-to-client `ping` RPCs; rely on `StreamableHTTPOptions.StreamKeepAlive` and `PropagateRequestCancellation`).

### 2. Define Typed Structs with `jsonschema` Tags
Define argument structs using standard Go types and `jsonschema` struct tags. The SDK infers JSON Schema 2020-12 definitions from these tags and caches them via `ServerOptions.SchemaCache`:

```go
type QueryDataArgs struct {
    Query    string `json:"query" jsonschema:"The search keyword or SQL query to execute"`
    Limit    int    `json:"limit,omitempty" jsonschema:"Optional maximum number of records (default: 20)"`
    Category string `json:"category,omitempty" jsonschema:"Optional domain filter category"`
}
```

### 3. Implement Dual-Emit Tool Handlers
Tool handlers return both Markdown text for general LLMs and typed structs for programmatic agents:

```go
func queryDataHandler(ctx context.Context, req *mcp.CallToolRequest, args QueryDataArgs) (*mcp.CallToolResult, *QueryDataResult, error) {
    if strings.TrimSpace(args.Query) == "" {
        return &mcp.CallToolResult{
            Content: []mcp.Content{
                &mcp.TextContent{Text: "Error: query cannot be empty."},
            },
            IsError: true,
        }, nil, nil
    }

    result := &QueryDataResult{ ... }

    return &mcp.CallToolResult{
        Content: []mcp.Content{
            &mcp.TextContent{Text: formatMarkdown(result)},
        },
    }, result, nil
}
```

### 4. Register Tools, Telemetry, Templates & Completions in `mcp.go`
Wire `telemetry.MCPTelemetryMiddleware(logger)` via `server.AddReceivingMiddleware`, register tools with explicit `ToolAnnotations`, icons, and `authutil.RequireScope` where privileged, configure `SetCacheable`, and pass `Capabilities: &mcp.ServerCapabilities{}` to omit the SEP-2577 deprecated MCP `logging` capability:

```go
server.AddReceivingMiddleware(telemetry.MCPTelemetryMiddleware(logger))

mcp.AddTool(server, &mcp.Tool{
    Name:        "query_data",
    Title:       "Query Data",
    Description: "Search and retrieve records from the operational dataset.",
    Annotations: &mcp.ToolAnnotations{
        Title:           "Query Data",
        ReadOnlyHint:    true,
        DestructiveHint: boolPtr(false),
        IdempotentHint:  true,
        OpenWorldHint:   boolPtr(false),
    },
}, authutil.RequireScope("tools:read", queryDataHandler))
```

### 5. Generate Integration Tests
Create integration tests in `main_test.go`, `observability_test.go`, and `security_test.go` using `httptest.NewServer`, `mcp.StreamableClientTransport` (with `DisableStandaloneSSE: true`), and `mcp.NewClient` to verify:
- Tool listing, complete annotations, and icons (`cs.ListTools`)
- Resource templates (`cs.ListResourceTemplates`, `cs.ReadResource`) and argument completions (`cs.Complete`)
- Argument validation, RFC 9728 / RFC 8707 auth gates, `netsec.SafeHTTPClient` SSRF blocking, `authutil.RequireScope` boundaries, rate-limit `429` + `Retry-After` responses, and `mcp_request_completed` telemetry events

### 6. Verify & Audit
Run the verification suite:
```bash
go vet ./...
go test -race -v ./...
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```

### 7. Package as an Agent Plugin (v1.0.0)
Package the operational Go MCP server as an **[Agent Plugin](https://agent-plugins.org)**:
- Generate `plugin.json` at root targeting `$schema: "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"`.
- Generate `mcp.json` at root declaring `type: "streamable-http"` targeting `/mcp`.
- Bundle workflow skills in `skills/<skill-name>/SKILL.md` teaching AI agents how to orchestrate the MCP tools.
- For multi-plugin authoring and validation, refer to the [agent-plugin-authoring toolchain](https://github.com/ghchinoy/agent-skills/tree/main/plugins/agent-plugin-authoring).

---

## References & Playbooks
- `references/architecture-pillars.md`: Technical guide to the five production pillars backed by `github.com/ghchinoy/mcpkit`.
- `references/persistence-adapter-guide.md`: Connecting Firestore or Redis for multi-instance OAuth code, DCR client, and revocation storage.
- `references/scope-gating-playbook.md`: Implementing granular per-tool scope gating with `go-sdk/auth.TokenInfo` and `authutil.RequireScope`.
