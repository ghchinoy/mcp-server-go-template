---
title: Migrating from mark3labs/mcp-go
description: Practical architecture and sequencing guide for migrating single-binary and multi-server Go MCP fleets from mark3labs/mcp-go to modelcontextprotocol/go-sdk and github.com/ghchinoy/mcpkit.
sidebar:
  order: 11
---

## 1. Architecture Overview

`modelcontextprotocol/go-sdk` implements the official Go Model Context Protocol specification primitives (transports, JSON-RPC lifecycle, typed tool schemas, `auth`, and `oauthex`). `github.com/ghchinoy/mcpkit` layers stateless operational plumbing on top of `go-sdk` with zero framework or cloud SDK dependencies: dual-transport HTTP multiplexing, `RunStdio`, stderr-guaranteed Cloud Logging `slog` formatters, secret redaction, panic recovery, bounded rate limiting, exact-match CORS origin policies, and fail-closed static Bearer auth.

Moving a codebase off `mark3labs/mcp-go` gives servers first-party protocol conformance (MCP `2026-07-28`, SEP-2243 `MCP-Protocol-Version` routing, dual-emit `StructuredContent`), compile-time typed tool handlers via Go generics, and one shared operational layer across local CLI `stdio` tools and Cloud Run HTTP deployments.

---

## 2. Primitive Mapping (`mcp-go` to `go-sdk` + `mcpkit`)

| `mark3labs/mcp-go` Pattern | `go-sdk` + `mcpkit` Equivalent | Key Operational Gain |
| :--- | :--- | :--- |
| `server.NewMCPServer(name, ver, ...)` | `mcp.NewServer(&mcp.Implementation{Name, Version}, opts)` | Explicit capabilities and `telemetry.StatelessServerLogger` |
| `server.WithRecovery()` | `telemetry.RecoveryMiddleware(logger)` | Logs method, target, and stack at `ERROR`; returns sanitized `ErrHandlerPanic` |
| `server.ServeStdio(s)` | `transport.RunStdio(ctx, srv, opts)` | Injects `telemetry.TransportStdio` and stderr logger into `ctx`; clean EOF exit |
| `server.NewStreamableHTTPServer` + `NewSSEServer` | `transport.NewMultiplexer(getServer, opts)` | Serves stateless Streamable HTTP and legacy SSE on one handler with SEP-2243 routing |
| `mcp.NewTool` + `request.RequireString(...)` | `mcp.AddTool[In, Out](srv, tool, handler)` | Reflection-derived JSON Schema plus typed inputs and dual-emit `StructuredContent` |
| Custom `OriginPolicy` middleware | `netsec.NewOriginPolicy(opts)` | Rejects `"*"` and malformed origins, supports loopback dev mode, handles MCP CORS preflights |
| Hand-rolled static Bearer + bind check | `authutil.StaticBearerMiddleware(addr, token, opts)` | Fails closed on non-loopback binds without a token; constant-time SHA-256 compare |
| Package-global `activeTransport` mutex | `telemetry.TransportFromContext(ctx)` | Per-request transport awareness with zero global mutable state |
| Custom `http.Server` timeout boilerplate | `transport.NewHTTPServer(addr, handler)` | Sets `ReadHeaderTimeout: 10s`, `MaxHeaderBytes: 1 MiB`, `ReadTimeout: 0`, `WriteTimeout: 0` |
| Ad-hoc per-tool `slog.Info` calls | `telemetry.AddAttrs(ctx, ...)` | Flushes domain metrics onto the single canonical `mcp_request_completed` log entry |

---

## 3. Stdio Safety and Per-Request Transport Context

Any diagnostic bytes written to `os.Stdout` during a `stdio` MCP session corrupt JSON-RPC framing. Servers that run both locally over `stdio` and remotely on Cloud Run should configure `telemetry.NewStderrLogger()` for `stdio` mode so JSON formatting (`K_SERVICE` or `LOG_FORMAT=json`) still routes strictly to `os.Stderr`:

```go
logger := telemetry.NewStderrLogger()
if secret := os.Getenv("GEMINI_API_KEY"); secret != "" {
    logger = slog.New(telemetry.NewRedactingHandler(
        logger.Handler(),
        telemetry.WithRedactedLiterals(secret),
    ))
}

srv := mcp.NewServer(&mcp.Implementation{Name: "my-mcp", Version: version}, &mcp.ServerOptions{
    Logger: telemetry.StatelessServerLogger(logger),
})
srv.AddReceivingMiddleware(
    telemetry.MCPTelemetryMiddleware(logger),
    telemetry.RecoveryMiddleware(logger),
)

if err := transport.RunStdio(ctx, srv, &transport.StdioOptions{Logger: logger}); err != nil {
    return err
}
```

Servers that enforce stricter file-access boundaries on network transports (for example, rejecting unconfined local input paths over HTTP/SSE to prevent CWE-22 file disclosure) can eliminate package-global transport state by reading `telemetry.TransportFromContext(ctx)` inside tool handlers:

```go
func isNetworkCall(ctx context.Context) bool {
    tr := telemetry.TransportFromContext(ctx)
    return tr == telemetry.TransportStreamableHTTP || tr == telemetry.TransportLegacySSE
}
```

Checking `ctx` per call keeps parallel unit tests race-free and allows hybrid servers to expose both `stdio` and HTTP without shared global locks.

---

## 4. Converting Tool Handlers to Typed Generics

`mark3labs/mcp-go` parses tool parameters dynamically from `map[string]any` helpers (`request.RequireString`, `request.GetInt`). `go-sdk` replaces manual parsing with typed Go structs using `json` and `jsonschema` tags:

```go
type GenerateArgs struct {
    Prompt         string `json:"prompt" jsonschema:"Text prompt describing the target media"`
    NegativePrompt string `json:"negative_prompt,omitempty" jsonschema:"Optional traits to exclude"`
    SampleCount    int    `json:"sample_count,omitempty" jsonschema:"Number of outputs to generate (1-4)"`
}

type GenerateResult struct {
    URI      string `json:"uri"`
    MIMEType string `json:"mime_type"`
    Bytes    int    `json:"bytes"`
}

mcp.AddTool(srv, &mcp.Tool{
    Name:        "generate_audio",
    Description: "Generates audio from a text prompt.",
    Annotations: &mcp.ToolAnnotations{
        ReadOnlyHint:    false,
        DestructiveHint: boolPtr(false),
        IdempotentHint:  false,
        OpenWorldHint:   boolPtr(true),
    },
}, func(ctx context.Context, _ *mcp.CallToolRequest, args GenerateArgs) (*mcp.CallToolResult, GenerateResult, error) {
    if strings.TrimSpace(args.Prompt) == "" {
        return &mcp.CallToolResult{
            Content: []mcp.Content{&mcp.TextContent{Text: "Error: prompt is required."}},
            IsError: true,
        }, GenerateResult{}, nil
    }

    out, err := generate(ctx, args)
    if err != nil {
        return &mcp.CallToolResult{
            Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Generation failed: %v", err)}},
            IsError: true,
        }, GenerateResult{}, nil
    }

    telemetry.AddAttrs(ctx,
        slog.String("model", out.Model),
        slog.Int("audio_bytes", out.Bytes),
    )

    return &mcp.CallToolResult{
        Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Saved audio to %s (%d bytes).", out.URI, out.Bytes)}},
    }, GenerateResult{URI: out.URI, MIMEType: out.MIMEType, Bytes: out.Bytes}, nil
})
```

Return `&mcp.CallToolResult{IsError: true}` with a nil Go `error` for validation failures and upstream API errors so the LLM host receives actionable recovery text. Reserve non-nil Go `error` returns for JSON-RPC protocol failures.

---

## 5. Middleware Ordering, Secret Redaction, and Wide Events

`go-sdk` applies `server.AddReceivingMiddleware(m1, m2)` from outermost to innermost (`m1(m2(handler))`). Register `telemetry.MCPTelemetryMiddleware` before `telemetry.RecoveryMiddleware`:

```go
srv.AddReceivingMiddleware(
    telemetry.MCPTelemetryMiddleware(logger),
    telemetry.RecoveryMiddleware(logger),
)
```

In this order, `RecoveryMiddleware` catches handler panics, logs the panic value and stack trace at `ERROR` (`event="mcp_handler_panic"`), and returns `telemetry.ErrHandlerPanic` (`"internal server error"`). The outer `MCPTelemetryMiddleware` then records the canonical `mcp_request_completed` event with `is_error=true`, `ok=false`, and `duration_us`.

To protect API keys and bearer credentials across Cloud Logging or text loggers, wrap the underlying handler with `telemetry.NewRedactingHandler`. Because the wrapper sits above `slog.Handler`, `NewCloudLoggingLogger` keeps its `level` to `severity` and `msg` to `message` mapping intact while redacting sensitive keys, `Bearer` headers, common API key prefixes, and caller-supplied secret literals across log messages, string attributes, `error` values, `WithAttrs`, and nested groups.

---

## 6. HTTP Transport, Origin/CORS, and Custom Auth Adapters

### Self-Hosted Static Bearer Auth
Single-tenant CLI and container servers that expose `--transport http` without a full OAuth 2.1 Authorization Server can wire `authutil.StaticBearerMiddleware` directly:

```go
authMW, err := authutil.StaticBearerMiddleware(bindAddr, os.Getenv("MCP_AUTH_TOKEN"), &authutil.StaticBearerOptions{
    UserID:   "operator",
    ClientID: "cli-client",
})
if err != nil {
    return fmt.Errorf("refusing insecure bind: %w", err)
}
```

When `token` is empty and `bindAddr` is non-loopback (`:8080`, `0.0.0.0:8080`, `[::]:8080`), `StaticBearerMiddleware` fails closed at startup with `authutil.ErrInsecureNonLoopbackBind`. Valid tokens populate `go-sdk/auth.TokenInfo` so `authutil.RequireScope` and `MCPTelemetryMiddleware` (`sub` and `client_id`) operate identically to OAuth 2.1 deployments.

### Adapting Cloud OIDC (`google.golang.org/api/idtoken`) Without Forking Middleware
Multi-server GCP fleets that authenticate callers with Google OIDC ID tokens keep `google.golang.org/api/idtoken` in their own `mcp-common` package (preserving `mcpkit`'s zero-cloud-SDK dependency ceiling) and expose a short `go-sdk/auth.TokenVerifier` adapter:

```go
verifier := func(ctx context.Context, rawToken string, _ *http.Request) (*sdkauth.TokenInfo, error) {
    payload, err := idtoken.Validate(ctx, rawToken, expectedAudience)
    if err != nil || payload == nil {
        return nil, fmt.Errorf("%w: oidc validation failed", sdkauth.ErrInvalidToken)
    }
    email, _ := payload.Claims["email"].(string)
    verified, _ := payload.Claims["email_verified"].(bool)
    if len(allowedEmails) > 0 && (!verified || !allowedEmails[strings.ToLower(email)]) {
        return nil, sdkauth.ErrForbidden
    }
    return &sdkauth.TokenInfo{
        UserID:     email,
        Scopes:     []string{"*"},
        Expiration: time.Unix(payload.Expires, 0),
    }, nil
}

authMW := sdkauth.RequireBearerToken(verifier, nil)
```

### Browser Origin Allowlist vs. `http.NewCrossOriginProtection`
Use `netsec.NewOriginPolicy` when browser MCP clients (such as MCP Inspector or web studios) call your server cross-origin:

```go
originPolicy, err := netsec.NewOriginPolicy(netsec.OriginPolicyOptions{
    AllowedOrigins:   configuredOrigins,
    AllowLoopback:    localDevMode,
    AllowCredentials: true,
})
```

Go's `http.NewCrossOriginProtection()` blocks cross-origin browser `POST` requests with `403` unless each origin is registered with `AddTrustedOrigin`. On browser-accessible MCP endpoints, apply `originPolicy.Middleware` in place of `http.NewCrossOriginProtection()`, or keep both allowlists synchronized. Pair `transport.NewHTTPServer` (`ReadTimeout: 0`, `WriteTimeout: 0`, `ReadHeaderTimeout: 10s`, `MaxHeaderBytes: 1 MiB`) with `netsec.MaxBodyBytes` so large media payloads upload cleanly while bounded per endpoint.

---

## 7. Phased Migration Strategy for Multi-Server Fleets

For multi-binary repositories (such as a `go.work` workspace with a shared `mcp-common` package and multiple media or tool servers), migrate incrementally without freezing feature work:

1. **Add `go-sdk` + `mcpkit` side by side in `mcp-common`:** Build a `ServeMCPv2` helper backed by `transport.RunStdio`, `transport.NewMultiplexer`, `transport.NewHTTPServer`, `netsec.NewOriginPolicy`, and your `sdkauth.TokenVerifier` adapter while existing `mcp-go` binaries remain untouched.
2. **Switch input-boundary guards to context:** Accept `ctx` in local-file validation helpers and inspect `telemetry.TransportFromContext(ctx)` (falling back to legacy state only until all binaries move).
3. **Migrate one low-surface-area server first:** Port one server (for example, a single-tool generator or utility server), replace dynamic argument helpers with typed `Args` and `Result` structs, and run your end-to-end handshake tests plus `go test -race ./...` across both `stdio` and Streamable HTTP.
4. **Migrate remaining binaries in batches:** Keep each binary's tool names, JSON input field names, and resource URIs byte-compatible so existing MCP clients and eval suites require zero prompt or config changes.
5. **Retire `mark3labs/mcp-go`:** Once the final binary moves, delete the legacy `ServeMCP` helpers and run `go mod tidy` across the workspace.
