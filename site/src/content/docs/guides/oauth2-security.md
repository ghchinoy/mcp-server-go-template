---
title: Zero-Trust OAuth 2.1 & SSRF Defense
description: Official go-sdk/auth middleware, RFC 9728/8707/9207 compliance, PKCE S256 verification, and SSRF-safe CIMD resolution.
---

## 1. Dynamic Client Onboarding & SDK Auth

In decentralized AI ecosystems, static API keys create rotation and scoping bottlenecks. This template builds on `github.com/modelcontextprotocol/go-sdk/auth` and `github.com/modelcontextprotocol/go-sdk/oauthex` to implement:

* **RFC 9728:** Protected Resource Metadata served via `auth.ProtectedResourceMetadataHandler` at `/.well-known/oauth-protected-resource` (plus `/mcp` and `/sse` path-scoped aliases), referenced by `WWW-Authenticate` challenges.
* **RFC 8414 & RFC 9207:** OAuth 2.0 Authorization Server Metadata and authorization-response `iss` issuer validation.
* **RFC 7591 & CIMD:** Dynamic Client Registration (DCR) plus live HTTPS Client ID Metadata Document resolution with strict `redirect_uri` enforcement.
* **RFC 7636 & RFC 8707:** Mandatory PKCE `S256` verification and Resource Indicator (`aud`) validation via `oauthex.MatchesResource`.
* **OAuth 2.1 Bearer Transport:** Tokens are accepted exclusively in the `Authorization: Bearer` header (query-string `?token=` parameters are rejected) and wrapped with Go's `http.NewCrossOriginProtection()`.

## 2. SSRF-Safe CIMD Resolution

When resolving remote Client ID Metadata Documents (CIMD) during `/authorize`, an attacker could supply an internal URL (for example, `https://169.254.169.254/latest/meta-data` or an internal RFC 1918 address) to probe private networks.

The template blocks private, loopback, link-local, multicast, and unspecified IP addresses in `SafeHTTPClient()` and caps both response sizes (`64 KiB`) and HTTPS-only redirects:

```go
func SafeHTTPClient() *http.Client {
    return &http.Client{
        Timeout: 5 * time.Second,
        Transport: &http.Transport{
            DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
                host, port, err := net.SplitHostPort(addr)
                if err != nil {
                    return nil, err
                }
                ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
                if err != nil {
                    return nil, err
                }
                for _, ip := range ips {
                    if isBlockedIP(ip) {
                        return nil, fmt.Errorf("connection to private/loopback IP blocked by SSRF defense: %s", ip)
                    }
                }
                dialer := net.Dialer{Timeout: 3 * time.Second}
                return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
            },
        },
    }
}
```

## 3. Stateless JWT v5 Ingress Gating

`auth.RequireBearerToken` invokes `AuthServer.VerifyToken`, which pins HMAC-SHA256 via `jwt.WithValidMethods`, enforces token expiration with 30-second clock skew tolerance, verifies RFC 8707 resource audiences, and populates `auth.TokenInfo` in the request context in sub-millisecond memory time.
