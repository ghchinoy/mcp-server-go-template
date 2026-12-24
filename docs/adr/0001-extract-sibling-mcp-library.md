# ADR 0001: Extract Reusable MCP Plumbing into a Sibling Go Library Module

- **Status:** Accepted
- **Date:** 2026-12-23
- **Beads Issue:** `mcp-server-go-template-juk`

## Context

`mcp-server-go-template` serves as a cloneable starter for stateless, OAuth 2.1 protected Go MCP servers targeting Cloud Run and Kubernetes. Across the `v2.0.0` and `v2.1.0` modernization passes, non-domain infrastructure grew to roughly 840 lines of production code out of 2,083 non-test lines:

- `multiplexer.go` (95 LOC): Dual-transport Streamable HTTP and legacy SSE multiplexer (`Stateless: true`, SEP-2243 `MCP-Protocol-Version` routing, `GET`-only `X-Mcp-Force-Sse`, `StreamKeepAlive`, `X-Accel-Buffering: no`).
- `security.go` (227 LOC): Right-to-left `TRUSTED_PROXY_HOPS` client IP extraction, bounded per-IP token-bucket rate limiters (`maxEntries=4096`), and `http.MaxBytesReader` body-size guards.
- `observability.go` (266 LOC): Cloud Logging JSON `slog` formatting, `X-Cloud-Trace-Context` trace correlation, canonical `MCPTelemetryMiddleware` (`event="mcp_request_completed"`), and an optional OpenTelemetry `ServerHooks` seam.
- `auth.go` (~250 of 815 LOC): Stateless helpers (`SafeHTTPClient`, CIMD metadata resolution, RFC 8252 loopback redirect validation, `RequireScope[In, Out]`, and `RequestBaseURL`).

Downstream servers derived from this template copy and maintain this plumbing by hand. `eldamo-server` embeds over 550 lines of equivalent transport, SSRF, CIMD, redirect-validation, and rate-limiting logic across `main.go` (1,213 LOC) and `oauth.go` (1,241 LOC). Every production fix discovered in one repository (such as removing stateless `KeepAlive` pings, setting `http.Server.WriteTimeout: 0`, restricting `X-Mcp-Force-Sse` to `GET`, or adding bounded rate limiters) requires manual porting to every downstream server.

## Decision

Adopt **Option B**: extract the reusable, stateless MCP server plumbing into a dedicated sibling Go library module (`github.com/ghchinoy/mcpkit`). Both `mcp-server-go-template` and downstream servers such as `eldamo-server` import this module through standard `go.mod` versioning.

### Dependency Constraint

The sibling library module depends **strictly on the Go standard library and `github.com/modelcontextprotocol/go-sdk`**.

- Prohibit `github.com/spf13/cobra`, `github.com/golang-jwt/jwt/v5`, `github.com/google/uuid`, Google Cloud SDKs, and OpenTelemetry exporter packages in the library's `go.mod`.
- Implement `RequireScope[In, Out]` against `sdkauth.TokenInfoFromContext(ctx)` from `github.com/modelcontextprotocol/go-sdk/auth` so downstream servers remain free to use any JWT library or identity provider.

### Package Boundaries

The sibling module exposes small, focused packages with explicit responsibilities:

| Package | Exported Responsibilities |
| :--- | :--- |
| `transport` | `Multiplexer` (`Stateless: true` Streamable HTTP + legacy SSE, SEP-2243 `MCP-Protocol-Version` routing, `GET`-only `X-Mcp-Force-Sse`, `StreamKeepAlive`, `X-Accel-Buffering: no`, debug `OnRequestSummary`), plus `NewHTTPServer` (`WriteTimeout: 0`, bounded `ReadHeaderTimeout` and `IdleTimeout`). |
| `netsec` | `SafeHTTPClient()` SSRF-safe dialer, `ClientIP(r, trustedHops)` right-to-left `X-Forwarded-For` parser, bounded `IPRateLimiter` (`maxEntries`, stale and oldest eviction, `Retry-After`, rejection hook), and `MaxBodyBytes` middleware. |
| `telemetry` | Cloud Logging JSON `slog.Handler` (`K_SERVICE` / `LOG_FORMAT=json`), `RequestLogger(r)` (`X-Cloud-Trace-Context` to `logging.googleapis.com/trace`), `MCPTelemetryMiddleware` (`server.AddReceivingMiddleware` emitting `event="mcp_request_completed"`), and `ServerHooks` for opt-in OpenTelemetry wiring. |
| `authutil` | Generic `RequireScope[In, Out any]`, `FetchCIMD` (backed by `SafeHTTPClient`), RFC 8252 `ValidateRedirectURI` and `IsValidRedirectURIFormat`, and `RequestBaseURL`. |
| `skills` *(planned, `mcp-server-go-template-gb2`)* | Zero-dependency SEP-2640 (`io.modelcontextprotocol/skills`) `embed.FS` adapter serving `skills/list`, `skills/get`, and cacheable `skill://{name}/{+path}` resources. |

### What Stays in `package main` (Do Not Over-Abstract)

Each server repository retains full ownership of stateful and domain-specific code in `package main`:

- OAuth 2.1 Authorization Server storage, consent flows, user authorization lookups, and token minting or revocation (in-memory maps in the template; Firestore and Firebase Auth in `eldamo-server`).
- Domain MCP tools, prompts, resources, completions, and A2A agent executors.
- CLI flags and Cobra entrypoint (`main.go`), `Dockerfile`, CI workflows, Starlight docs, `scripts/observability.sh`, and `skills/mcp-go-scaffolder/`.

## Options Considered

### Option A: Export `pkg/` Subpackages from `mcp-server-go-template`

Rejected for three technical reasons:

1. **Go Module Major Version Conflict:** `mcp-server-go-template` carries git tags `v2.0.0` and `v2.1.0` while root `go.mod` declares `module github.com/ghchinoy/mcp-server-go-template` without a `/v2` suffix. Go rejects `go get` against `v2.x` tags unless the root module path adds `/v2` (creating friction for template cloners) or `pkg/` becomes a nested multi-module `pkg/go.mod` with prefixed `pkg/v0.x.y` tags.
2. **Dependency Bleed:** Importing `pkg/` from a shared root `go.mod` drags `cobra`, `jwt/v5`, and `uuid` into every consumer's Minimal Version Selection graph and vulnerability scan surface.
3. **Template Clone Hygiene:** Users who click "Use this template" and rename `module` in `go.mod` inherit a local copy of `pkg/` that conflicts with importing the upstream module.

### Option C: Remain Strictly Copy-Paste Template-Only

Rejected because downstream drift already imposes recurring manual porting costs across `mcp-server-go-template`, `eldamo-server`, and future MCP servers. Protocol extensions such as SEP-2640 (`mcp-server-go-template-gb2`) would add another 250+ lines of duplicated code per repository.

## Versioning and Release Policy

- **Pre-1.0 Stabilization (`v0.1.0`+):** Release initial packages under `v0.x.y` while validating exported API ergonomics across both `mcp-server-go-template` and `eldamo-server`. Minor bumps (`v0.2.0`) signal breaking pre-1.0 signature changes; patch bumps (`v0.1.1`) contain backwards-compatible fixes.
- **v1.0.0 Promotion:** Tag `v1.0.0` after at least two production servers deploy on the extracted module with stable APIs. Follow strict Go Semantic Versioning and compatibility guarantees from `v1.0.0` forward.
- **Verification Gates:** Maintain parity with `mcp-server-go-template` CI standards (`gofmt`, `go vet`, `go test -race ./...`, `govulncheck ./...`, and Go toolchain floor alignment).

## Consequences

### Positive

- Downstream servers (`mcp-server-go-template`, `eldamo-server`, and future MCP or MCP+A2A templates) adopt transport hardening, rate-limiter fixes, and SEP-2640 skills support through `go get -u`.
- `mcp-server-go-template` shrinks to a thinner, clearer reference application (~1,200 non-test LOC) focused on domain tools, OAuth reference flows, deployment artifacts, and scaffolding instructions.
- Library consumers pay a minimal dependency cost: Go stdlib and `go-sdk` only.

### Trade-offs

- Plumbing changes require a two-step release sequence: tag the sibling library module, then bump `go.mod` in `mcp-server-go-template` and downstream servers.
- Readers studying `mcp-server-go-template` follow import links to the sibling repository to inspect `Multiplexer`, `SafeHTTPClient`, or `IPRateLimiter` internals. Documentation in `README.md` and `docs/ARCHITECTURE.md` must link directly to the sibling module packages.

## Phased Implementation Plan

1. **Bootstrap `github.com/ghchinoy/mcpkit` (`v0.1.0`):** Create the sibling repository, extract `transport`, `netsec`, `telemetry`, and `authutil` with full `-race` test suites and CI (`go vet`, `go test -race`, `govulncheck`), and tag `v0.1.0`.
2. **Adopt in `mcp-server-go-template`:** Replace local copies of `multiplexer.go`, `security.go`, `observability.go`, and stateless helpers in `auth.go` with imports from the sibling module; update `README.md`, `docs/ARCHITECTURE.md`, and `skills/mcp-go-scaffolder/SKILL.md`.
3. **Adopt in `eldamo-server`:** Replace duplicated transport, SSRF, CIMD, redirect validation, and rate-limiter code in `main.go` and `oauth.go` with library imports, bringing `eldamo-server` onto `v2.1.0` Cloud Logging telemetry and bounded rate limiting.
4. **Ship SEP-2640 (`mcp-server-go-template-gb2`):** Implement the `skills` package in the sibling library module (`v0.2.0`), then wire it into both `mcp-server-go-template` and `eldamo-server`.
