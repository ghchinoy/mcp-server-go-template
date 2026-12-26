---
title: Adding Tools, Templates & Completions
description: Defining type-safe MCP tools with explicit ToolAnnotations, dual-emit output, resource templates, and completions.
sidebar:
  order: 5
---

## 1. Defining Argument Structs

Define tool arguments using Go structs with `jsonschema` tags:

```go
type QueryDatabaseArgs struct {
    Query    string `json:"query" jsonschema:"The SQL query or search keyword to execute"`
    Limit    int    `json:"limit,omitempty" jsonschema:"Optional maximum number of records to return (default: 20)"`
    Category string `json:"category,omitempty" jsonschema:"Optional domain category filter"`
}
```

The Go SDK infers JSON Schema 2020-12 definitions from these struct tags and caches them via `ServerOptions.SchemaCache`.

## 2. Implementing the Dual-Emit Handler

Tool handlers return human-readable Markdown in `Content` alongside a typed result struct for `StructuredContent`:

```go
func queryDatabaseHandler(ctx context.Context, req *mcp.CallToolRequest, args QueryDatabaseArgs) (*mcp.CallToolResult, *QueryDatabaseResult, error) {
    if strings.TrimSpace(args.Query) == "" {
        return &mcp.CallToolResult{
            Content: []mcp.Content{
                &mcp.TextContent{Text: "Error: query parameter is required."},
            },
            IsError: true,
        }, nil, nil
    }

    result := &QueryDatabaseResult{ ... }

    return &mcp.CallToolResult{
        Content: []mcp.Content{
            &mcp.TextContent{Text: formatMarkdown(result)},
        },
    }, result, nil
}
```

## 3. Registering the Tool with Complete `ToolAnnotations`

Use `mcp.AddTool` and set all four `ToolAnnotations` hints explicitly (`DestructiveHint` and `OpenWorldHint` default to `true` when omitted):

```go
mcp.AddTool(server, &mcp.Tool{
    Name:        "query_database",
    Title:       "Query Database",
    Description: "Executes structured queries against the operational datastore.",
    Annotations: &mcp.ToolAnnotations{
        Title:           "Query Database",
        ReadOnlyHint:    true,
        DestructiveHint: boolPtr(false),
        IdempotentHint:  true,
        OpenWorldHint:   boolPtr(false),
    },
}, queryDatabaseHandler)
```

## 4. Adding Resource Templates, Completions & `SetCacheable`

* Register RFC 6570 URI templates with `server.AddResourceTemplate` (such as `lexicon://word/{word}` in `mcp.go`).
* Wire prefix autocompletion in `ServerOptions.CompletionHandler`.
* Configure per-resource freshness hints (`ttlMs` and `cacheScope`) in `ServerOptions.SetCacheable`, preserving any positive `cacheable.TTLMs` already set by extensions such as `mcpkit/skills`.
* Use lock-free `runtime/metrics` (as in `template://stats`) rather than `runtime.ReadMemStats` when exposing runtime telemetry resources.
