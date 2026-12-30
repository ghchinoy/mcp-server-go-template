---
title: Zero-Trust OAuth 2.1 & SSRF Defense
description: Official go-sdk/auth middleware, RFC 9728/8707/9207 compliance, PKCE S256 verification, production fail-closed guardrails, and mcpkit/netsec SSRF defense.
sidebar:
  order: 3
---

## 1. Standards-Compliant OAuth 2.1

This template pairs `github.com/modelcontextprotocol/go-sdk/auth` and `github.com/modelcontextprotocol/go-sdk/oauthex` with stateless helpers from [`github.com/ghchinoy/mcpkit/authutil`](https://github.com/ghchinoy/mcpkit) and [`github.com/ghchinoy/mcpkit/netsec`](https://github.com/ghchinoy/mcpkit):

* **RFC 9728 Protected Resource Metadata:** `authutil.ProtectedResourceMetadataHandler` serves metadata at `/.well-known/oauth-protected-resource` (plus `/mcp` and `/sse` aliases) and advertises it in `WWW-Authenticate` challenges.
* **RFC 8414 & RFC 9207:** `authutil.AuthServerMetadataHandler` serves discovery JSON at `/.well-known/oauth-authorization-server` and omits empty `jwks_uri` fields for HMAC servers. `authutil.BuildAuthorizationRedirect` binds redirects with `iss`.
* **RFC 7591 DCR & Cached CIMD:** `authutil.ValidatePublicClientRegistration` checks public client payloads before storing them in bounded memory (`maxRegisteredClients = 4096`). `authutil.CIMDCache` resolves HTTPS Client ID Metadata Documents.
* **RFC 7636 PKCE `S256` & RFC 8707 Resource Indicators:** `HandleAuthorize` and `HandleTokenExchange` call `authutil.ParseAuthorizeRequest`, `authutil.IsValidPKCEVerifier`, and constant-time `authutil.VerifyPKCEVerifier`. `authutil.MatchesAnyResource` checks server-owned `resource` audiences.
* **OAuth 2.1 Bearer Transport & CSRF Defense:** The server accepts tokens only in the `Authorization: Bearer` header and rejects query-string tokens. Go's `http.NewCrossOriginProtection()` guards mutating endpoints.

## 2. SSRF-Safe CIMD Resolution & Caching (`mcpkit/netsec` & `mcpkit/authutil`)

Resolving caller-supplied HTTPS `client_id` URLs during `/authorize` requires outbound network filtering before opening any socket. `authutil.CIMDCache` wraps `authutil.FetchCIMD` with a bounded O(1) LRU cache, clamped `Cache-Control: max-age` and `ETag` (`304`) checks, and per-URL request coalescing. Every outbound fetch uses a pooled `netsec.SafeHTTPClient()` (`ForceAttemptHTTP2: true`, `IdleConnTimeout: 90s`, `64 KiB` body cap) that:

* Blocks loopback, RFC 1918 private, link-local, multicast, unspecified, `0.0.0.0/8`, RFC 6598 CGNAT (`100.64.0.0/10`), NAT64 (`64:ff9b::/96`, `64:ff9b:1::/48`), IPv4-mapped IPv6, and IANA special-purpose ranges via `net/netip.Addr.Unmap()`.
* Rejects HTTP redirects on CIMD resolution as well as URLs containing userinfo, fragments, or dot-segments.
* Validates every declared `redirect_uri` with `authutil.IsValidRedirectURIFormat`. Callbacks match via `authutil.ValidateRedirectURI`, which allows port agnosticism only on `http://` loopback hosts with exact paths and queries.

## 3. Stateless JWT v5 Verification & Production Guardrails

`AuthServer.RequireBearer` delegates to `authutil.RequireBearerTokenDynamic`. That wrapper calls `sdkauth.RequireBearerToken`, injects per-request `ResourceMetadataURLFunc` values on auth failures without per-host caches, and validates tokens in `AuthServer.VerifyToken`:

* Pins HMAC-SHA256 via `jwt.WithValidMethods` with 30-second clock-skew tolerance.
* Enforces `type == "access"`, trusted issuer matching, non-empty `exp`, and mandatory non-empty RFC 8707 `aud` claims.
* Populates `*sdkauth.TokenInfo` in the request context in sub-millisecond memory time.

### Fail-Closed Production Checks (`K_SERVICE != ""`)

When deployed on Google Cloud Run (`K_SERVICE` set automatically):

1. Startup fails closed if `JWT_SIGNING_KEY` is unset or shorter than 32 bytes (`validateProductionSigningKey`).
2. Demo `/authorize` auto-approval returns `501 Not Implemented` until you wire an interactive identity provider and consent UI (or set `ALLOW_DEMO_AUTHORIZE=true` in staging).
3. Multi-instance deployments must swap the in-memory `authCodes` and `clients` maps for Firestore, PostgreSQL, or Redis with TTL policies (see `skills/mcp-go-scaffolder/references/persistence-adapter-guide.md`).

### Stateful Authorization Server Hardening Checklist

`mcpkit/authutil` supplies stateless protocol helpers. Your server's `package main` still owns persistence, consent UI, and token lifecycle policies:

* **Transactional code and refresh-token consumption:** Redeem authorization codes and rotating refresh-token JTIs inside one database transaction. Concurrent replay attempts then fail atomically.
* **Bounded DCR retention:** Expire registered public clients with a database TTL (for example, 90 days) and cap registrations per IP via `netsec.IPRateLimiter`.
* **Transient backing-store outages (`503 Retry-After`, never `401`):** Return an error wrapping `authutil.ErrTemporarilyUnavailable` (or `*authutil.UnavailableError`) when a `TokenVerifier` cannot reach a database, revocation table, or JWKS endpoint. `authutil.RequireBearerTokenDynamic` responds with `HTTP 503 Service Unavailable`, sets `Retry-After`, and omits `WWW-Authenticate` so clients keep valid tokens and retry.
* **IdP consent callback verification:** Require `email_verified=true` (or an equivalent provider-attested claim) from your upstream IdP before activating pre-registered accounts or granting privileged scopes.
