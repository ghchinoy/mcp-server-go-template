# Granular Scope Gating Playbook

This playbook explains how to enforce per-tool authorization boundaries in Go MCP servers using `go-sdk/auth.TokenInfo` and the generic `authutil.RequireScope` decorator from [`github.com/ghchinoy/mcpkit/authutil`](https://github.com/ghchinoy/mcpkit).

## 1. Defining Scopes by Tool Risk

Assign explicit OAuth scopes to tools based on mutation risk and upstream cost:

| Scope | Allowed Actions | Example Tool |
| :--- | :--- | :--- |
| `tools:read` | Read-only lookups, diagnostics, metadata reads | `dictionary_lookup`, `system_info` |
| `tools:execute` | Standard operational invocations | `echo` |
| `tools:write` | Data mutations and state updates | `update_record` |
| `admin:access` | Destructive or privileged administrative actions | `admin_purge_cache` |

## 2. Ingress Verification (`sdkauth.RequireBearerToken`)

`AuthServer.RequireBearer` delegates HTTP bearer validation to `sdkauth.RequireBearerToken(a.VerifyToken, ...)`. When a valid HS256 JWT v5 passes signature, expiration, and RFC 8707 audience checks (`authutil.MatchesAnyResource`), the SDK attaches `*sdkauth.TokenInfo` (holding `UserID`, `Scopes`, and `Expiration`) to the request context.

## 3. Generic Per-Tool Decorator (`authutil.RequireScope`)

Import `github.com/ghchinoy/mcpkit/authutil` and wrap restricted tool handlers at registration time instead of repeating permission checks inside business logic:

```go
import (
    "github.com/ghchinoy/mcpkit/authutil"
    "github.com/modelcontextprotocol/go-sdk/mcp"
)

mcp.AddTool(server, &mcp.Tool{
    Name:        "admin_purge_cache",
    Title:       "Purge System Cache",
    Description: "Flushes runtime cache partitions (requires 'admin:access' scope).",
    Annotations: &mcp.ToolAnnotations{
        Title:           "Purge System Cache",
        ReadOnlyHint:    false,
        DestructiveHint: boolPtr(true),
        IdempotentHint:  true,
        OpenWorldHint:   boolPtr(false),
    },
}, authutil.RequireScope("admin:access", adminPurgeCacheHandler))
```

When a caller lacks `admin:access` in `sdkauth.TokenInfoFromContext(ctx)`, `authutil.RequireScope` halts execution before invoking `adminPurgeCacheHandler` and returns a structured `mcp.CallToolResult{IsError: true}` explaining the missing scope.

### Migrating Servers with Custom Context Claims

Servers that run a custom OAuth middleware (for example, sharing one verifier across MCP and A2A routes with cached Firestore revocation) can use `authutil.RequireScopeWithFallback` without coupling `mcpkit` to a specific JWT library:

```go
authutil.RequireScopeWithFallback("admin:access", func(ctx context.Context, scope string) bool {
    claims, ok := ClaimsFromContext(ctx)
    return ok && authorizeScopes(claims, scope)
}, adminPurgeCacheHandler)
```
