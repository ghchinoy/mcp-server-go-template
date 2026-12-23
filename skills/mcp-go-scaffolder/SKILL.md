---
name: mcp-go-scaffolder
description: Autonomously scaffolds, customizes, tests, and deploys production-grade Model Context Protocol (MCP) servers in Go using the official go-sdk, dual-transport multiplexing (Stateless Streamable HTTP + SSE), and zero-trust OAuth 2.1 authentication.
license: Apache-2.0
metadata:
  version: "2.0.0"
  trigger: When creating, scaffolding, customizing, or auditing a Go MCP server.
---

# MCP Go Scaffolder

Scaffolds and customizes high-performance, production-ready Go Model Context Protocol (MCP) servers conforming to Go SDK v1.9.1 and the MCP `2026-07-28` stateless specification.

## The Five Production Pillars

Every Go MCP server constructed by this skill enforces five architectural pillars:

1. **Dual-Transport Ingress (`multiplexer.go`):** Exposes `/mcp` as the canonical Streamable HTTP endpoint alongside `/sse` and `/` aliases, supporting MCP `2026-07-28` stateless clients and legacy SSE clients during the SEP-2596 deprecation window.
2. **Stateless Serverless Resilience:** Enables `Stateless: true`, `PropagateRequestCancellation: true`, `StreamKeepAlive`, and redacted `OnRequestSummary` callbacks in `StreamableHTTPOptions`. Cold starts and instance scaling on Cloud Run or AWS ECS never drop active sessions or return `404 session not found`.
3. **Zero-Trust Identity & SSRF Defense (`auth.go`):** Uses `go-sdk/auth` (`RequireBearerToken`, `ProtectedResourceMetadataHandler`) and `go-sdk/oauthex` (`MatchesResource`) for RFC 9728, RFC 8414, RFC 7591 DCR, RFC 8707 audience binding, RFC 9207 `iss` parameters, PKCE S256, and SSRF-safe CIMD metadata resolution via `SafeHTTPClient()`.
4. **Granular Access-Scoped Tools (`auth.go`):** Tools declare required scopes (`tools:read`, `admin:access`) and complete `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`). Generic type-safe decorators (`RequireScope`) check `auth.TokenInfoFromContext` before executing business logic.
5. **Sub-Millisecond In-Memory Execution & SEP-2549 Caching:** Active tool queries validate stateless HS256 JWT v5 tokens in memory without database roundtrips, while `SetCacheable` sets `ttlMs` and `cacheScope` hints across discovery, list, and resource responses.

---

## Interactive Scaffolding Workflow

Follow these steps when creating or customizing a Go MCP server:

### 1. Gather Tool & Domain Requirements
Identify:
- **Tool Names & Functions:** What actions should the LLM invoke?
- **Argument Schemas:** What inputs are required or optional?
- **Read/Write Behavior:** Set `ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, and `OpenWorldHint` explicitly.
- **Resources & Completions:** Identify dynamic URI templates (`AddResourceTemplate`) and autocompletion targets (`CompletionHandler`).
- **Authentication Strategy:** Local/No-Auth (`DISABLE_AUTH=true`), Bearer JWT, or Full OAuth 2.1 with `PUBLIC_BASE_URL`.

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
Use `mcp.AddTool` with explicit annotations and icons, and omit the SEP-2577 deprecated MCP `logging` capability in favor of structured `log/slog`:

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
- Tool listing, annotations, and icons (`cs.ListTools`)
- Resource templates (`cs.ListResourceTemplates`, `cs.ReadResource`) and argument completions (`cs.Complete`)
- Argument validation, RFC 9728 / RFC 8707 auth gates, and `RequireScope` boundaries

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
- `references/architecture-pillars.md`: Technical analysis of the production pillars.
- `references/persistence-adapter-guide.md`: Connecting Firestore, PostgreSQL, or Redis for multi-instance OAuth code storage.
- `references/scope-gating-playbook.md`: Implementing granular ACL scope gating per tool.
