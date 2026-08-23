# Granular Scope Gating Playbook

This playbook explains how to enforce granular per-tool permissions in Go MCP servers.

## 1. Defining Scopes

Assign specific scopes to tools based on sensitivity:

| Scope | Allowed Actions |
| :--- | :--- |
| `tools:read` | Read-only search, metadata lookups, health diagnostics |
| `tools:write` | Mutating actions, creating records, updating states |
| `admin:access` | Administrative operations and system introspection |

## 2. Implementing HTTP Gate Middleware

```go
func gate(requiredScope string, next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        tokenStr := extractToken(r)
        claims, err := parseClaims(tokenStr)
        if err != nil {
            http.Error(w, "Unauthorized: invalid token", http.StatusUnauthorized)
            return
        }

        scopes, ok := claims["scopes"].([]interface{})
        if !ok || !containsScope(scopes, requiredScope) {
            w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_scope", scope="%s"`, requiredScope))
            http.Error(w, "Forbidden: insufficient permissions", http.StatusForbidden)
            return
        }

        next.ServeHTTP(w, r)
    })
}
```

## 3. Dynamic In-Handler Scope Checks

For fine-grained control inside individual tool handlers:

```go
func mutateDataHandler(ctx context.Context, req *mcp.CallToolRequest, args MutateArgs) (*mcp.CallToolResult, any, error) {
    userScopes := getUserScopesFromContext(ctx)
    if !userScopes["tools:write"] {
        return &mcp.CallToolResult{
            Content: []mcp.Content{
                &mcp.TextContent{Text: "Error: user lacks required scope 'tools:write'."},
            },
            IsError: true,
        }, nil, nil
    }
    // Proceed with mutation...
}
```
