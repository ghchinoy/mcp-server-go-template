# Changelog

All notable changes to `mcp-server-go-template` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
