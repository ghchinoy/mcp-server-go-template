---
name: mcp-go-scaffolder
description: Autonomously scaffolds, customizes, tests, and deploys production-grade Model Context Protocol (MCP) servers in Go using the official go-sdk, dual-transport multiplexing (Stateless Streamable HTTP + SSE), and zero-trust OAuth 2.1 authentication.
license: Apache-2.0
metadata:
  version: "2.0.0"
  trigger: When creating, scaffolding, customizing, or auditing a Go MCP server.
---

# MCP Go Scaffolder

Scaffolds and customizes production Go Model Context Protocol (MCP) servers on `github.com/modelcontextprotocol/go-sdk` v1.9.1 and the MCP `2026-07-28` specification.

## The Five Production Pillars

Every Go MCP server constructed by this skill enforces five architectural pillars:

1. **Dual-Transport Ingress (`github.com/ghchinoy/mcpkit/transport`):** Exposes `/mcp` as the canonical Streamable HTTP endpoint alongside `/sse` and `/` aliases, routing SEP-2243 `MCP-Protocol-Version` headers to Streamable HTTP while restricting `X-Mcp-Force-Sse` to `GET` requests so Streamable-HTTP POST handshakes are never misrouted.
2. **Stateless Serverless Resilience:** Enables `Stateless: true`, `PropagateRequestCancellation: true`, `StreamKeepAlive`, and redacted `OnRequestSummary` callbacks in `StreamableHTTPOptions` so Cloud Run, AWS ECS, or Fly.io deployments survive cold starts and container recycling without `404 session not found` errors.
3. **Zero-Trust Identity & SSRF Defense (`auth.go` + `mcpkit/netsec` + `mcpkit/authutil`):** Uses `go-sdk/auth` (`RequireBearerToken`, `ProtectedResourceMetadataHandler`) and `go-sdk/oauthex` (`MatchesResource`) for RFC 9728, RFC 8414, RFC 7591 DCR, RFC 8707 audience binding, RFC 9207 `iss` parameters, mandatory PKCE S256, and SSRF-safe CIMD resolution via `netsec.SafeHTTPClient()`.
4. **Granular Access-Scoped Tools (`mcpkit/authutil`):** Tools declare explicit scopes (`tools:read`, `admin:access`) and complete `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`). Generic type-safe decorators (`authutil.RequireScope`) inspect `auth.TokenInfoFromContext` before executing tool handlers.
5. **Sub-Millisecond Execution & SEP-2549 Caching:** Active tool queries verify stateless HS256 JWT v5 tokens in memory without database roundtrips, while `SetCacheable` emits `ttlMs` and `cacheScope` freshness hints across discovery, list, and resource responses.

---

## Interactive Scaffolding Workflow

Follow these steps when creating or customizing a Go MCP server:

### 1. Gather Tool & Domain Requirements
Identify:
- **Tool Names & Functions:** Actions the assistant invokes.
- **Argument Schemas:** Required and optional inputs.
- **Explicit Risk Boundaries (`ToolAnnotations`):** Set `ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, and `OpenWorldHint` explicitly on every tool. Omitted `DestructiveHint` and `OpenWorldHint` fields default to `true` under the MCP specification.
- **Resources & Completions:** Dynamic RFC 6570 URI templates (`AddResourceTemplate`) and prefix autocompletion targets (`CompletionHandler`).
- **Authentication Strategy:** Local bypass (`DISABLE_AUTH=true`), Bearer JWT, or full OAuth 2.1 with `PUBLIC_BASE_URL`.
- **Streaming Timeout & Heartbeat Rules:** Keep `http.Server.WriteTimeout: 0` on dual-transport MCP servers so long-lived `subscriptions/listen` and legacy `GET /sse` streams are not severed at 60 seconds, and omit `ServerOptions.KeepAlive` when `StreamableHTTPOptions.Stateless` is `true` (stateless transports reject server-to-client `ping` RPCs; rely on `StreamableHTTPOptions.StreamKeepAlive` and `PropagateRequestCancellation` instead).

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

### 4. Register Tools, Templates & Completions in `mcp.go`
Use `mcp.AddTool` with explicit annotations and icons, configure `SetCacheable`, and pass `Capabilities: &mcp.ServerCapabilities{}` to omit the SEP-2577 deprecated MCP `logging` capability in favor of structured `log/slog`:

```go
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
}, queryDataHandler)
```

### 5. Generate Integration Tests
Create integration tests in `main_test.go` using `httptest.NewServer`, `mcp.StreamableClientTransport` (with `DisableStandaloneSSE: true`), and `mcp.NewClient` to verify:
- Tool listing, complete annotations, and icons (`cs.ListTools`)
- Resource templates (`cs.ListResourceTemplates`, `cs.ReadResource`) and argument completions (`cs.Complete`)
- Argument validation, RFC 9728 / RFC 8707 auth gates, SSRF blocking, and `RequireScope` boundaries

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
- `references/architecture-pillars.md`: Technical guide to the five production pillars.
- `references/persistence-adapter-guide.md`: Connecting Firestore or Redis for multi-instance OAuth code, DCR client, and revocation storage.
- `references/scope-gating-playbook.md`: Implementing granular per-tool scope gating with `go-sdk/auth.TokenInfo` and `RequireScope`.
