# Changelog

All notable changes to `mcp-server-go-template` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [2.2.0] - 2026-12-23

### Changed
- Adopted [`github.com/ghchinoy/mcpkit`](https://github.com/ghchinoy/mcpkit) (`v0.1.1`) for dual-transport multiplexing (`mcpkit/transport`), SSRF and rate limiting (`mcpkit/netsec`), Cloud Logging telemetry (`mcpkit/telemetry`), and stateless OAuth helpers (`mcpkit/authutil`), removing ~928 net lines of duplicated plumbing from the template.
- Replaced `runtime.ReadMemStats` in `template://stats` with lock-free `runtime/metrics` (`metrics.Read`) to eliminate stop-the-world pauses on resource reads.
- Cached per-host `sdkauth.RequireBearerToken` handlers in `AuthServer.RequireBearer` to eliminate per-request middleware rebuild allocations when `PUBLIC_BASE_URL` is unset.
- Updated `README.md`, `AGENTS.md`, `docs/ARCHITECTURE.md`, `docs/observability.md`, and `skills/mcp-go-scaffolder/` (plus all three reference playbooks) to reference `github.com/ghchinoy/mcpkit`.

### Security
- Replaced the hardcoded default `JWT_SIGNING_KEY` fallback with a cryptographically random ephemeral per-process key in local development and fail-closed startup validation (`K_SERVICE != ""` requires a 32+ byte `JWT_SIGNING_KEY`).
- Added a production guardrail on `/authorize` that returns `501 Not Implemented` when `K_SERVICE != ""` unless an identity provider is integrated (or `ALLOW_DEMO_AUTHORIZE=true`).
- Hardened `AuthServer.VerifyToken` to enforce `type == "access"`, trusted issuer matching, and mandatory non-empty RFC 8707 `aud` claims.
- Hardened `AuthServer.HandleTokenExchange` to require `grant_type=authorization_code`, bound `client_id` and `redirect_uri`, RFC 7636 PKCE verifier length (`43-128`), and server-owned `resource` audiences.
- Inherited `mcpkit v0.1.1` hardening: IANA special-purpose IPv4/IPv6 SSRF prefix blocking (CGNAT, NAT64, `0.0.0.0/8`), IPv6 `/64` O(1) LRU rate limiter with flood overflow guard, CIMD redirect and URL component blocking, strict `http://`-only RFC 8252 loopback redirect matching, and `RequestBaseURLWithProxyHops`.
- Added `permissions: { contents: read }` to `.github/workflows/ci.yml`, pinned all GitHub Actions in both workflows to commit SHAs, and pinned `govulncheck@v1.11.0`.

## [2.1.0] - 2026-12-23

### Fixed
- Removed `ServerOptions.KeepAlive` and `KeepAliveFailureThreshold` from `NewMCPServer` so stateless `StreamableHTTPHandler` transports do not issue server-to-client `ping` RPCs that kill long-lived `subscriptions/listen` streams; transport-level `StreamKeepAlive` (25s) handles SSE heartbeats instead.
- Changed `http.Server.WriteTimeout` to `0` so dual-transport MCP servers do not forcibly sever `subscriptions/listen` and legacy `GET /sse` streams after 60 seconds.

### Added
- Cloud Logging compatible JSON `slog` formatting (`severity` / `message` to stdout when `K_SERVICE` is set or `LOG_FORMAT=json`) and `X-Cloud-Trace-Context` correlation (`logging.googleapis.com/trace`) in `observability.go`.
- Canonical `MCPTelemetryMiddleware` wired via `server.AddReceivingMiddleware` emitting `event="mcp_request_completed"` across both Streamable HTTP and legacy SSE, plus an optional `ServerHooks` seam for downstream OpenTelemetry instrumentation without adding OTel dependencies to `go.mod`.
- Zero-dependency `security.go` with `TRUSTED_PROXY_HOPS` right-to-left `X-Forwarded-For` client IP extraction, bounded per-IP token-bucket rate limiters (`maxEntries=4096`) across `/api/oauth/register`, `/authorize`, `/api/oauth/token`, and MCP ingress (burst-safe for parallel agent tool fan-outs), `http.MaxBytesReader` caps, and bounded in-memory `a.clients` / `a.authCodes` maps.
- Idempotent `scripts/observability.sh` (`--dry-run`, `--project`, `--service`, `--metric-prefix`) and `docs/observability.md` for provisioning low-cardinality Cloud Logging metrics and a 3-row Cloud Monitoring dashboard.

## [2.0.0] - 2026-12-23

### Added
- Canonical `/mcp` Streamable HTTP endpoint alongside `/sse` and `/{$}` aliases, plus SEP-2243 `MCP-Protocol-Version` header routing.
- `StreamableHTTPOptions` hardening: `OnRequestSummary` with `log/slog`, `PropagateRequestCancellation: true`, and `StreamKeepAlive: 25s`.
- First-party `go-sdk/auth` (`RequireBearerToken`, `ProtectedResourceMetadataHandler`) and `go-sdk/oauthex` (`MatchesResource` RFC 8707 audience binding, path-scoped `/.well-known/oauth-protected-resource/{mcp,sse}`).
- Live SSRF-safe Client ID Metadata Document (CIMD) resolution via `SafeHTTPClient()` during `/authorize`, strict `redirect_uri` verification, mandatory PKCE `S256`, and RFC 9207 `iss` redirect parameters.
- `http.NewCrossOriginProtection()` ingress middleware and `PUBLIC_BASE_URL` / `LOG_FORMAT` configuration options.
- MCP `2026-07-28` server primitives: SEP-2549 `SetCacheable`, `SchemaCache`, explicit `Capabilities` disabling deprecated SEP-2577 `logging`, `KeepAliveFailureThreshold: 3`, SVG `Icons`, complete `ToolAnnotations`, `lexicon://word/{word}` `ResourceTemplate`, and `CompletionHandler`.
- End-to-end `StreamableClientTransport`, SSRF loopback blocking, RFC 9728/8707/9207, `SetCacheable`, and GET-only `X-Mcp-Force-Sse` tests in `main_test.go`.
- `go vet`, `go test -race`, `govulncheck`, and `npm audit` verification gates in `.github/workflows/ci.yml`.
- Non-root `appuser` execution in `Dockerfile`.

### Changed
- Upgraded Go toolchain floor to `1.27.5` (resolving 6 reachable stdlib CVEs) and `github.com/modelcontextprotocol/go-sdk` to `v1.9.1`.
- Migrated JWT handling from `github.com/golang-jwt/jwt/v4` to `github.com/golang-jwt/jwt/v5` (`v5.4.0`).
- Restricted `X-Mcp-Force-Sse` header handling to `GET` requests only so Streamable-HTTP POST handshakes are never misrouted.
- Upgraded `site/` to `astro@7.5.3` and `@astrojs/starlight@0.43.4` with transitive overrides (`css-select@7.0.0`, `css-what@8.1.0`, `domutils@4.1.2`), resolving 7 `npm audit` advisories.
- Updated `mcp.json`, `plugin.json`, `README.md`, `skills/mcp-go-scaffolder/`, and Starlight docs to `2.0.0`.

### Removed
- Unbounded `logMCPMethod` POST body buffering middleware (replaced by `StreamableHTTPOptions.OnRequestSummary`).
- OAuth 2.1-disallowed `?token=` query-string bearer fallback.

## [1.0.0] - 2026-08-23

### Added
- Initial Go MCP server starter template with dual-transport multiplexing (`Stateless: true` Streamable HTTP and legacy SSE), OAuth 2.1 discovery and PKCE endpoints, `SafeHTTPClient()` SSRF dialer, generic `RequireScope` per-tool gating, dual-emit sample tools, Starlight docs site, Agent Plugin manifests, and `mcp-go-scaffolder` skill.
