# Granular Scope Gating Playbook

This playbook explains how to enforce per-tool authorization boundaries in Go MCP servers using `go-sdk/auth.TokenInfo` and the generic `RequireScope` decorator in `auth.go`.

## 1. Defining Scopes by Tool Risk

Assign explicit OAuth scopes to tools based on mutation risk and upstream cost:

| Scope | Allowed Actions | Example Tool |
| :--- | :--- | :--- |
| `tools:read` | Read-only lookups, diagnostics, metadata reads | `dictionary_lookup`, `system_info` |
| `tools:execute` | Standard operational invocations | `echo` |
| `tools:write` | Data mutations and state updates | `update_record` |
| `admin:access` | Destructive or privileged administrative actions | `admin_purge_cache` |

## 2. Ingress Verification (`sdkauth.RequireBearerToken`)

`AuthServer.RequireBearer` delegates HTTP bearer validation to `sdkauth.RequireBearerToken(a.VerifyToken, ...)`. When a valid HS256 JWT v5 passes signature, expiration, and RFC 8707 audience checks, the SDK attaches `*sdkauth.TokenInfo` (holding `UserID`, `Scopes`, and `Expiration`) to the request context.

## 3. Generic Per-Tool Decorator (`RequireScope`)

Wrap restricted tool handlers at registration time instead of repeating permission checks inside business logic:

```go
func RequireScope[In, Out any](
    requiredScope string,
    handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error),
) func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error) {
    return func(ctx context.Context, req *mcp.CallToolRequest, args In) (*mcp.CallToolResult, Out, error) {
        authorized := tokenInfoHasScope(sdkauth.TokenInfoFromContext(ctx), requiredScope)
        if !authorized {
            if claims, ok := ClaimsFromContext(ctx); ok {
                authorized = HasScope(claims, requiredScope)
            }
        }
        if !authorized {
            var zeroOut Out
            return &mcp.CallToolResult{
                Content: []mcp.Content{
                    &mcp.TextContent{
                        Text: fmt.Sprintf(
                            "Permission Denied: Caller lacks required OAuth scope %q. "+
                                "Upgrade permissions at the authorization portal or request this scope from your administrator.",
                            requiredScope,
                        ),
                    },
                },
                IsError: true,
            }, zeroOut, nil
        }
        return handler(ctx, req, args)
    }
}
```

## 4. Pairing `RequireScope` with Explicit `ToolAnnotations`

Register privileged tools with both `RequireScope` and explicit `ToolAnnotations` so client UIs display accurate confirmation prompts:

```go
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
}, RequireScope("admin:access", adminPurgeCacheHandler))
```
