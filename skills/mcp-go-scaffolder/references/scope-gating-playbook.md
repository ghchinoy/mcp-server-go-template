# Granular Scope Gating Playbook

This playbook shows how to gate MCP tools by OAuth scope. It uses `go-sdk/auth.TokenInfo` and the generic decorators in [`github.com/ghchinoy/mcpkit/authutil`](https://github.com/ghchinoy/mcpkit).

## 1. Defining Scopes by Tool Risk

Assign explicit OAuth scopes to tools based on mutation risk and upstream cost:

| Scope | Allowed Actions | Example Tool |
| :--- | :--- | :--- |
| `tools:read` | Read-only lookups, diagnostics, metadata reads | `dictionary_lookup`, `system_info` |
| `tools:execute` | Standard operational invocations | `echo` |
| `tools:write` | Data mutations and state updates | `update_record` |
| `admin:access` | Destructive or privileged administrative actions | `admin_purge_cache` |

## 2. Ingress Verification (`authutil.RequireBearerTokenDynamic`)

`AuthServer.RequireBearer` calls `authutil.RequireBearerTokenDynamic(a.VerifyToken, ...)`, which wraps `sdkauth.RequireBearerToken`. When a JWT passes signature, expiry, and `authutil.MatchesAnyResource` checks, the SDK stores `*sdkauth.TokenInfo` in the request context. That struct holds `UserID`, `Scopes`, and `Expiration`.

## 3. Generic Per-Tool Decorators (`authutil.RequireScope` & `RequireAnyScope`)

Import `github.com/ghchinoy/mcpkit/authutil` and wrap restricted tool handlers at registration time. That keeps scope checks out of business logic:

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

If `sdkauth.TokenInfoFromContext(ctx)` lacks `admin:access`, `authutil.RequireScope` stops before running `adminPurgeCacheHandler`. It returns a `mcp.CallToolResult{IsError: true}` explaining the missing scope. For OR semantics (such as `feedback:write` or `mcp:write`), wrap the handler with `authutil.RequireAnyScope([]string{"feedback:write", "mcp:write"}, handler)`.

### Migrating Servers with Custom Context Claims

Servers with a custom OAuth middleware can use `authutil.RequireScopeWithFallback` (or `RequireAnyScopeWithFallback`). That keeps `mcpkit` free of JWT library lock-in:

```go
authutil.RequireScopeWithFallback("admin:access", func(ctx context.Context, scope string) bool {
    claims, ok := ClaimsFromContext(ctx)
    return ok && authorizeScopes(claims, scope)
}, adminPurgeCacheHandler)
```
