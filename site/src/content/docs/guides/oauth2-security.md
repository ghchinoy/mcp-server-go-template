---
title: Zero-Trust OAuth 2.1 & SSRF Defense
description: Official go-sdk/auth middleware, RFC 9728/8707/9207 compliance, PKCE S256 verification, production fail-closed guardrails, and mcpkit/netsec SSRF defense.
sidebar:
  order: 3
---

## 1. Standards-Compliant OAuth 2.1

This template pairs `github.com/modelcontextprotocol/go-sdk/auth` and `github.com/modelcontextprotocol/go-sdk/oauthex` with stateless helpers from [`github.com/ghchinoy/mcpkit/authutil`](https://github.com/ghchinoy/mcpkit) and [`github.com/ghchinoy/mcpkit/netsec`](https://github.com/ghchinoy/mcpkit):

* **RFC 9728 Protected Resource Metadata:** Served via `auth.ProtectedResourceMetadataHandler` at `/.well-known/oauth-protected-resource` (plus `/mcp` and `/sse` path-scoped aliases) and advertised in `WWW-Authenticate` challenges.
* **RFC 8414 & RFC 9207:** Serves Authorization Server Metadata at `/.well-known/oauth-authorization-server` and binds authorization redirects with `iss`.
* **RFC 7591 DCR & Live CIMD:** Processes bounded in-memory Dynamic Client Registration (`maxRegisteredClients = 4096`) alongside live HTTPS Client ID Metadata Document resolution via `authutil.FetchCIMD`.
* **RFC 7636 PKCE `S256` & RFC 8707 Resource Indicators:** `HandleTokenExchange` requires `grant_type=authorization_code`, bound `client_id` and `redirect_uri`, PKCE verifier length (`43` to `128` characters), and server-owned `resource` audiences verified via `authutil.MatchesAnyResource`.
* **OAuth 2.1 Bearer Transport & CSRF Defense:** Tokens are accepted exclusively in the `Authorization: Bearer` header (query-string tokens are rejected), wrapped by Go's `http.NewCrossOriginProtection()`.

## 2. SSRF-Safe CIMD Resolution (`mcpkit/netsec` & `mcpkit/authutil`)

Resolving caller-supplied HTTPS `client_id` URLs during `/authorize` requires outbound network filtering before touching any socket. `authutil.FetchCIMD` uses a pooled `netsec.SafeHTTPClient()` instance (`ForceAttemptHTTP2: true`, `IdleConnTimeout: 90s`, `64 KiB` body cap) that:

* Blocks loopback, RFC 1918 private, link-local, multicast, unspecified, `0.0.0.0/8`, RFC 6598 CGNAT (`100.64.0.0/10`), NAT64 (`64:ff9b::/96`, `64:ff9b:1::/48`), IPv4-mapped IPv6, and IANA special-purpose ranges via `net/netip.Addr.Unmap()`.
* Rejects HTTP redirects on CIMD resolution as well as URLs containing userinfo, fragments, or dot-segments.
* Validates every declared `redirect_uri` with `authutil.IsValidRedirectURIFormat` and matches callbacks strictly with `authutil.ValidateRedirectURI` (`http://`-only RFC 8252 loopback port agnosticism with exact path and query matching).

## 3. Stateless JWT v5 Verification & Production Guardrails

`AuthServer.RequireBearer` caches `sdkauth.RequireBearerToken` handlers per canonical base URL (`authutil.RequestBaseURLWithProxyHops`) and validates tokens inside `AuthServer.VerifyToken`:

* Pins HMAC-SHA256 via `jwt.WithValidMethods` with 30-second clock-skew tolerance.
* Enforces `type == "access"`, trusted issuer matching, non-empty `exp`, and mandatory non-empty RFC 8707 `aud` claims.
* Populates `*sdkauth.TokenInfo` in the request context in sub-millisecond memory time.

### Fail-Closed Production Checks (`K_SERVICE != ""`)

When deployed on Google Cloud Run (`K_SERVICE` set automatically):

1. Startup fails closed if `JWT_SIGNING_KEY` is unset or shorter than 32 bytes (`validateProductionSigningKey`).
2. The template's demo `/authorize` auto-approval returns `501 Not Implemented` until you integrate an interactive identity provider and consent UI (or explicitly set `ALLOW_DEMO_AUTHORIZE=true` in a staging sandbox).
3. For multi-instance deployments, swap the in-memory `authCodes` and `clients` maps for Firestore, PostgreSQL, or Redis with native TTL policies (see `skills/mcp-go-scaffolder/references/persistence-adapter-guide.md`).
