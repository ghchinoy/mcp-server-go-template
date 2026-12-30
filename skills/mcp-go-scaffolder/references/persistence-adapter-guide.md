# Persistence Adapter Guide: Production Storage

In `mcp-server-go-template`, ephemeral authorization codes and dynamically registered clients live in an in-memory `sync.RWMutex` map inside `AuthServer`. That layout suits local development and single-instance deployments.

When scaling across multiple Cloud Run instances or Kubernetes replicas, share authorization codes, DCR client registrations, and optional user revocation state in a managed store with native TTL cleanup.

## 1. Firestore Adapter (Serverless GCP)

Cloud Firestore provides native document TTL policies on `expires_at` fields, removing background cleanup jobs:

```go
type FirestoreAuthStore struct {
    client *firestore.Client
}

// SaveAuthCode persists a 5-minute PKCE authorization code with RFC 8707 resource binding.
func (s *FirestoreAuthStore) SaveAuthCode(ctx context.Context, code AuthCode) error {
    _, err := s.client.Collection("mcp_auth_codes").Doc(code.Code).Set(ctx, map[string]any{
        "code":                  code.Code,
        "client_id":             code.ClientID,
        "redirect_uri":          code.RedirectURI,
        "code_challenge":        code.CodeChallenge,
        "code_challenge_method": code.CodeChallengeMethod,
        "resource":              code.Resource,
        "scope":                 code.Scope,
        "user_id":               code.UserID,
        "expires_at":            code.ExpiresAt, // Managed by Firestore TTL policy
    })
    return err
}

// ConsumeAuthCode atomically reads and deletes an authorization code inside a
// Firestore transaction so concurrent replay attempts fail cleanly.
func (s *FirestoreAuthStore) ConsumeAuthCode(ctx context.Context, code string) (*AuthCode, error) {
    docRef := s.client.Collection("mcp_auth_codes").Doc(code)
    var ac AuthCode
    err := s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
        snap, err := tx.Get(docRef)
        if err != nil {
            return err
        }
        if err := snap.DataTo(&ac); err != nil {
            return err
        }
        return tx.Delete(docRef)
    })
    if err != nil {
        return nil, err
    }
    return &ac, nil
}
```

### Persisting RFC 7591 DCR Clients and Bounding Abuse
For public Dynamic Client Registration (`/api/oauth/register`):
- Validate payloads with `authutil.ValidatePublicClientRegistration` and store client records in a `registered_clients` collection with a 90-day `expires_at` TTL field.
- Keep `netsec.DefaultRateLimiters().DCR` (10 registrations per hour per IP, burst 5, bounded to 4,096 entries) and `netsec.MaxBodyBytes(netsec.DefaultMaxOAuthRequestBodyBytes)` from `github.com/ghchinoy/mcpkit/netsec` wired in front of `/api/oauth/register` with `TRUSTED_PROXY_HOPS` set for your edge proxy (`1` on Cloud Run behind Google Front End).

### Bounded Token Revocation (`token_version`) & Transient Outages
To revoke stateless JWTs before expiry without adding a database read to every tool call:
- Store an integer `token_version` and boolean `active` flag on each user record in `authorized_users`, and embed `tv` in issued access and refresh tokens.
- Cache `(active, token_version)` in memory per user ID for 60 seconds during `VerifyToken`, and check `token_version` live inside a transaction during `refresh_token` exchanges.
- When Firestore or Redis is transiently unreachable during `VerifyToken`, return `&authutil.UnavailableError{RetryAfter: 5 * time.Second, Err: err}` (matching `authutil.ErrTemporarilyUnavailable`) instead of `sdkauth.ErrInvalidToken`. `authutil.RequireBearerTokenDynamic` responds with `HTTP 503 Service Unavailable` and `Retry-After` (omitting `WWW-Authenticate`) so OAuth clients retry rather than wiping valid tokens.

## 2. Redis Adapter (Low Latency)

```go
func (s *RedisAuthStore) SaveAuthCode(ctx context.Context, code AuthCode) error {
    data, err := json.Marshal(code)
    if err != nil {
        return err
    }
    return s.rdb.Set(ctx, "authcode:"+code.Code, data, defaultAuthCodeTTL).Err()
}

func (s *RedisAuthStore) ConsumeAuthCode(ctx context.Context, code string) (*AuthCode, error) {
    val, err := s.rdb.GetDel(ctx, "authcode:"+code).Result()
    if err != nil {
        return nil, err
    }
    var ac AuthCode
    if err := json.Unmarshal([]byte(val), &ac); err != nil {
        return nil, err
    }
    return &ac, nil
}
```
