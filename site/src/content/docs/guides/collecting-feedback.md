---
title: Collecting Opt-In Feedback (mcpkit/feedback)
description: Attaching the opt-in send_feedback MCP tool with pluggable sinks, caller identity hooks, and abuse guardrails via github.com/ghchinoy/mcpkit/feedback.
sidebar:
  order: 10
---

## 1. Strictly Opt-In by Design

`github.com/ghchinoy/mcpkit/feedback` adds a write-capable `send_feedback` tool (`ReadOnlyHint: false`) to your MCP server. `mcpkit` never registers this tool automatically. Server authors opt in by calling `feedback.Attach(server, opts)` with an explicit `feedback.Sink`.

When no sink is configured, skip `feedback.Attach` so your server keeps a minimal default tool surface.

---

## 2. Attaching a Built-In Sink

`mcpkit/feedback` ships three zero-dependency sinks:

* **`SlogSink`:** Emits structured `event="mcp_feedback_received"` log records via `telemetry.LoggerFromContext`, preserving Cloud Trace correlation (`logging.googleapis.com/trace`, `spanId`, and `trace_sampled`) on Cloud Run.
* **`JSONLSink`:** Appends newline-delimited JSON entries to a local file (`0600`) under a mutex, refuses symlinks, and enforces configurable file (`10 MiB`) and line (`16 KiB`) size caps.
* **`WebhookSink`:** Sends HTTPS JSON `POST` requests through `netsec.SafeHTTPClient()` to block private and loopback SSRF targets, and automatically sets `ToolAnnotations.OpenWorldHint` to `true`.

```go
import (
    "log/slog"

    "github.com/ghchinoy/mcpkit/feedback"
    "github.com/modelcontextprotocol/go-sdk/mcp"
)

func wireFeedback(server *mcp.Server, logger *slog.Logger) error {
    sink := feedback.NewSlogSink(logger)
    return feedback.Attach(server, &feedback.Options{
        Sink:          sink,
        ServerName:    "my-mcp-server",
        ServerVersion: "1.0.0",
        RequiredScope: "tools:read",
        Logger:        logger,
    })
}
```

For local append-only persistence, pass `feedback.NewJSONLSink("/var/lib/mcp/feedback.jsonl")`. For webhook forwarding, pass `feedback.NewWebhookSink("https://hooks.example.com/feedback", feedback.WithWebhookHeader("Authorization", "Bearer "+token))`.

---

## 3. Writing a Custom Sink (Cloud Run & Firestore)

Implement the single-method `feedback.Sink` interface to store feedback in Firestore, PostgreSQL, or an issue tracker without pulling cloud SDKs into `mcpkit`:

```go
type FirestoreSink struct {
    client     *firestore.Client
    collection string
}

func (s *FirestoreSink) Write(ctx context.Context, entry feedback.Entry) error {
    _, err := s.client.Collection(s.collection).Doc(entry.ID).Set(ctx, entry)
    return err
}
```

Wire the custom sink with `TokenInfoExtractor` (for PAT or custom-context auth) or `SubjectExtractor`, and share a `feedback.RateLimiter` if your stateless server constructs a fresh `*mcp.Server` per HTTP request:

```go
sharedLimiter := feedback.NewRateLimiter(feedback.RateLimitConfig{
    PerHour: 5,
    Burst:   5,
})

err := feedback.Attach(server, &feedback.Options{
    Sink:           &FirestoreSink{client: fsClient, collection: "mcp_feedback"},
    ServerName:     "my-mcp-server",
    ServerVersion:  "1.0.0",
    RequiredScopes: []string{"feedback:write", "mcp:write"},
    RateLimiter:    sharedLimiter,
    TokenInfoExtractor: func(ctx context.Context) *sdkauth.TokenInfo {
        return CustomTokenInfoFromContext(ctx)
    },
    Authorizer: func(ctx context.Context) error {
        if IsSuspended(ctx) {
            return errors.New("caller account is suspended")
        }
        return nil
    },
})
```

When `TokenInfoExtractor` is nil, `feedback.Attach` reads `go-sdk/auth.TokenInfoFromContext(ctx)`. When `SubjectExtractor` is nil, `feedback.Attach` derives `Subject` and `ClientID` from `TokenInfoExtractor` (reading `UserID` and `Extra["client_id"]`).

---

## 4. Captured Metadata & Built-In Guardrails

`send_feedback` discloses its captured fields in its default tool description so MCP hosts and users see what the server records:

| Field | Source |
| :--- | :--- |
| `message`, `category`, `tool_name`, `rating`, `context` | Validated caller tool arguments (`category` defaults to `other`; `rating` is `1` to `5`) |
| `client_name`, `client_version` | MCP 2026-07-28 `_meta["io.modelcontextprotocol/clientInfo"]`, session `InitializeParams`, or `telemetry` fallback |
| `protocol_version` | `telemetry.ProtocolVersionFromContext` or session `InitializeParams` |
| `server_name`, `server_version`, `timestamp`, `id` | Configured server identity, UTC timestamp, and random `fb_<hex>` identifier |
| `subject`, `client_id` | `SubjectExtractor` or `go-sdk/auth.TokenInfoFromContext` |

Every registered `send_feedback` handler enforces four production guardrails before invoking your `Sink`:

1. **Per-caller rate limiting:** A bounded O(1) LRU token bucket (`4096` tracked callers plus a shared overflow bucket) defaults to `5` submissions per hour with a burst of `5`, keyed by verified `subject` or OAuth `client_id` (unauthenticated callers share an `"anonymous"` bucket). Reuse one shared `*mcp.Server` across stateless requests, or pass a long-lived `*feedback.RateLimiter` from `feedback.NewRateLimiter` via `Options.RateLimiter` when constructing a server per request.
2. **Input size bounds:** Default caps reject messages over `4096` bytes, `tool_name` values over `128` bytes, and `context` maps exceeding `16` entries or `2048` combined bytes.
3. **Authorization hooks:** `RequiredScope` and OR-semantics `RequiredScopes` delegate to `authutil.RequireScope` / `authutil.RequireAnyScope` (or `TokenInfoExtractor` when configured), and `Authorizer` runs before rate limiting or sink writes.
4. **Error redaction:** Sink failures log full diagnostics server-side (`event="mcp_feedback_write_failed"`) and return a generic `CallToolResult{IsError: true}` message so internal paths or backend URLs never leak to the model.
