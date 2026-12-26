---
title: Granular Per-Tool Scopes & Access Control
description: Enforcing the Principle of Least Privilege in Go MCP servers using go-sdk/auth TokenInfo and mcpkit/authutil.RequireScope.
sidebar:
  order: 4
---

## 1. Why Endpoint-Only Gating Is Not Enough

A single multiplexed `/mcp` endpoint serves tools with widely different risk and cost profiles:

| Tool | Action | Risk Level | Required Scope |
| :--- | :--- | :--- | :--- |
| `dictionary_lookup` | Read-only search | Low / Read-only | `tools:read` |
| `update_record` | Mutates data | Moderate risk | `tools:write` |
| `admin_purge_cache` | Flushes system state | High risk / Privileged | `admin:access` |
| `generate_audio` | Invokes GPU proxy | High cost per call | `audio:generate` |

Gating `/mcp` at the HTTP route level cannot prevent a token carrying `tools:read` from invoking `admin_purge_cache`.

---

## 2. Declarative Per-Tool Gating with `authutil.RequireScope`

`sdkauth.RequireBearerToken` validates the Bearer JWT at ingress and stores `*sdkauth.TokenInfo` (`UserID`, `Scopes`, `Expiration`) in the request context. Wrap privileged tool handlers directly at registration time using `authutil.RequireScope` from [`github.com/ghchinoy/mcpkit/authutil`](https://github.com/ghchinoy/mcpkit):

```go
import (
    "github.com/ghchinoy/mcpkit/authutil"
    "github.com/modelcontextprotocol/go-sdk/mcp"
)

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
}, authutil.RequireScope("admin:access", adminPurgeCacheHandler))
```

When an unprivileged caller invokes `admin_purge_cache`, `authutil.RequireScope` halts execution before entering `adminPurgeCacheHandler` and returns an actionable `mcp.CallToolResult{IsError: true}` naming the missing scope so MCP clients can guide the user through step-up consent.

---

## 3. Custom Middleware Compatibility (`RequireScopeWithFallback`)

Dual-protocol servers that share a custom OAuth verifier across MCP and A2A routes (for example, checking cached Firestore revocation claims) can use `authutil.RequireScopeWithFallback` without coupling `mcpkit` to a specific JWT library:

```go
authutil.RequireScopeWithFallback("admin:access", func(ctx context.Context, scope string) bool {
    claims, ok := ClaimsFromContext(ctx)
    return ok && authorizeScopes(claims, scope)
}, adminPurgeCacheHandler)
```
