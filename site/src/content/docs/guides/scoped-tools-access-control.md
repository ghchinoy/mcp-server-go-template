---
title: Granular Per-Tool Scopes & Access Control
description: Implementing the Principle of Least Privilege in Go MCP servers using go-sdk/auth TokenInfo and generic RequireScope decorators.
---

## 1. The Coarse Gating Anti-Pattern

Basic MCP tutorials implement only **coarse-grained endpoint gating**:

```go
// The entire /mcp endpoint requires "tools:read"
mux.Handle("/mcp", gate("tools:read", mcpHandler))
```

This works only when every tool shares identical risk and cost profiles. In production, a single MCP server aggregates tools with distinct privilege boundaries:

| Tool | Action | Risk Level | Required Scope |
| :--- | :--- | :--- | :--- |
| `dictionary_lookup` | Read-only search | Low / Zero-risk | `tools:read` |
| `update_record` | Mutates data | Moderate risk | `tools:write` |
| `admin_purge_cache` | Flushes system state | High risk / Privileged | `admin:access` |
| `generate_audio` | Invokes GPU proxy | High cost per call | `audio:generate` |

Because all tools are dispatched over the **same multiplexed endpoint**, gating `/mcp` at the HTTP route level cannot prevent a client holding `tools:read` from invoking `admin_purge_cache`.

---

## 2. Context-Propagated `auth.TokenInfo`

The official `go-sdk/auth.RequireBearerToken` middleware calls `AuthServer.VerifyToken` and populates `*auth.TokenInfo` (containing `UserID`, `Scopes`, and `Expiration`) on Go's request context.

Downstream tool handlers read scopes from `auth.TokenInfoFromContext(ctx)` (with a fallback to `ClaimsFromContext(ctx)` for custom test harnesses):

```go
info := sdkauth.TokenInfoFromContext(ctx)
if !tokenInfoHasScope(info, "admin:access") {
    // Deny tool execution
}
```

---

## 3. Generic Type-Safe Tool Decorators

Using Go generics, wrap any tool handler with `RequireScope[In, Out any]` without repeating authorization checks inside business logic:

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

---

## 4. Declarative Tool Registration in `mcp.go`

Combine `RequireScope` with explicit `ToolAnnotations` (`ReadOnlyHint`, `DestructiveHint`, `IdempotentHint`, `OpenWorldHint`):

```go
// Baseline read-only tool
mcp.AddTool(server, &mcp.Tool{
    Name:        "dictionary_lookup",
    Title:       "Dictionary Lookup",
    Description: "Searches vocabulary terms.",
    Annotations: &mcp.ToolAnnotations{
        Title:           "Dictionary Lookup",
        ReadOnlyHint:    true,
        DestructiveHint: boolPtr(false),
        IdempotentHint:  true,
        OpenWorldHint:   boolPtr(false),
    },
}, dictionaryLookupHandler)

// Privileged destructive tool (gated by 'admin:access')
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

---

## 5. Step-Up Guidance & Error Payloads

When an unprivileged client invokes a restricted tool, the server returns an `IsError: true` tool result naming the missing scope. AI clients read this error to inform the user or trigger an incremental consent flow instead of retrying blindly.
