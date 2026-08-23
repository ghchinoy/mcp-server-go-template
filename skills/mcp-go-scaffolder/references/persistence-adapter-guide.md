# Persistence Adapter Guide: Production Storage

In the template, ephemeral authorization codes and registered clients live in an in-memory `sync.RWMutex` map. This is perfect for local testing and single-instance deployments.

When scaling to multiple Cloud Run instances or Kubernetes replicas, authorization code exchange must be shared across containers.

## 1. Firestore Adapter (Serverless GCP)

Firestore provides native TTL expiration policies on documents:

```go
type FirestoreAuthStore struct {
    client *firestore.Client
}

func (s *FirestoreAuthStore) SaveAuthCode(ctx context.Context, code AuthCode) error {
    _, err := s.client.Collection("mcp_auth_codes").Doc(code.Code).Set(ctx, map[string]interface{}{
        "code":           code.Code,
        "client_id":      code.ClientID,
        "redirect_uri":   code.RedirectURI,
        "code_challenge": code.CodeChallenge,
        "user_id":        code.UserID,
        "expires_at":     code.ExpiresAt, // Managed by Firestore TTL policy
    })
    return err
}

func (s *FirestoreAuthStore) ConsumeAuthCode(ctx context.Context, code string) (*AuthCode, error) {
    docRef := s.client.Collection("mcp_auth_codes").Doc(code)
    snap, err := docRef.Get(ctx)
    if err != nil {
        return nil, err
    }
    // Delete immediately to enforce one-time use
    _, _ = docRef.Delete(ctx)
    
    var ac AuthCode
    _ = snap.DataTo(&ac)
    return &ac, nil
}
```

## 2. Redis Adapter (Low Latency)

```go
func (s *RedisAuthStore) SaveAuthCode(ctx context.Context, code AuthCode) error {
    data, _ := json.Marshal(code)
    return s.rdb.Set(ctx, "code:"+code.Code, data, 5*time.Minute).Err()
}

func (s *RedisAuthStore) ConsumeAuthCode(ctx context.Context, code string) (*AuthCode, error) {
    val, err := s.rdb.GetDel(ctx, "code:"+code).Result()
    if err != nil {
        return nil, err
    }
    var ac AuthCode
    _ = json.Unmarshal([]byte(val), &ac)
    return &ac, nil
}
```
