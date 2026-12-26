package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/ghchinoy/mcpkit/telemetry"
)

func TestHTTPMux_DCRRateLimitEmitsTraceCorrelatedWarning(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "demo-proj")

	var out syncBuffer
	logger := telemetry.NewCloudLoggingLogger(&out, slog.LevelInfo)
	mcpServer := NewMCPServer(logger)
	authServer := NewAuthServer("test-server", logger)
	authServer.SetTrustedProxyHops(1)

	limiters := &netsec.RateLimiters{
		DCR:   netsec.NewIPRateLimiter(0.001, 1, 16),
		OAuth: netsec.NewIPRateLimiter(1.0, 15, 16),
		MCP:   netsec.NewIPRateLimiter(20.0, 100, 16),
	}
	mux := buildHTTPMuxWithOptions(mcpServer, authServer, true, logger, limiters, nil, 1)

	body := `{"redirect_uris":["http://127.0.0.1:8080/callback"],"client_name":"Test"}`
	req1 := httptest.NewRequest(http.MethodPost, "/api/oauth/register", strings.NewReader(body))
	req1.Header.Set("X-Forwarded-For", "1.1.1.1, 198.51.100.42")
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("buildHTTPMuxWithOptions first DCR status = %d, want 201", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/oauth/register", strings.NewReader(body))
	req2.Header.Set("X-Forwarded-For", "9.9.9.9, 198.51.100.42")
	req2.Header.Set("X-Cloud-Trace-Context", "105445AA7843BC8BF206B12000100000/123;o=1")
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("buildHTTPMuxWithOptions second DCR status = %d, want 429", rec2.Code)
	}
	if got := rec2.Header().Get("Retry-After"); got != "60" {
		t.Errorf("buildHTTPMuxWithOptions DCR Retry-After = %q, want %q", got, "60")
	}

	foundRateLimited := false
	for line := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if rec["event"] == "rate_limited" {
			foundRateLimited = true
			if rec["severity"] != "WARNING" || rec["bucket"] != "dcr" || rec["remoteIP"] != "198.51.100.42" {
				t.Errorf("buildHTTPMuxWithOptions rate_limited log = %v, want WARNING/dcr/198.51.100.42", rec)
			}
			wantTrace := "projects/demo-proj/traces/105445aa7843bc8bf206b12000100000"
			if rec["logging.googleapis.com/trace"] != wantTrace {
				t.Errorf("buildHTTPMuxWithOptions rate_limited trace = %v, want %q", rec["logging.googleapis.com/trace"], wantTrace)
			}
		}
	}
	if !foundRateLimited {
		t.Errorf("buildHTTPMuxWithOptions missing rate_limited event in logs:\n%s", out.String())
	}
}

func TestAuthServer_BoundedClientAndCodeMaps(t *testing.T) {
	authServer := NewAuthServer("test-server", testLogger())

	// Populate maxRegisteredClients + 1 clients and verify the oldest is evicted in O(1).
	for i := range maxRegisteredClients + 1 {
		clientID := fmt.Sprintf("client-%d", i)
		authServer.storeClient(RegisteredClient{ClientID: clientID, IssuedAt: int64(i)})
	}
	authServer.clientsMu.RLock()
	gotClients := len(authServer.clients)
	_, oldestClientPresent := authServer.clients["client-0"]
	_, newestClientPresent := authServer.clients[fmt.Sprintf("client-%d", maxRegisteredClients)]
	authServer.clientsMu.RUnlock()

	if gotClients != maxRegisteredClients {
		t.Errorf("storeClient(cap=%d) map len = %d, want %d", maxRegisteredClients, gotClients, maxRegisteredClients)
	}
	if oldestClientPresent {
		t.Errorf("storeClient(cap=%d) retained oldest client %q, want evicted", maxRegisteredClients, "client-0")
	}
	if !newestClientPresent {
		t.Errorf("storeClient(cap=%d) dropped newest client, want retained", maxRegisteredClients)
	}

	// Populate maxPendingAuthCodes expired codes; adding one fresh code must flush all expired codes.
	now := time.Now()
	expired := now.Add(-time.Minute)
	for i := range maxPendingAuthCodes {
		code := fmt.Sprintf("expired-%d", i)
		authServer.storeAuthCode(AuthCode{Code: code, ExpiresAt: expired}, now)
	}
	authServer.storeAuthCode(AuthCode{Code: "fresh-0", ExpiresAt: now.Add(defaultAuthCodeTTL)}, now)

	authServer.authCodesMu.Lock()
	gotCodesAfterExpiredFlush := len(authServer.authCodes)
	authServer.authCodesMu.Unlock()
	if gotCodesAfterExpiredFlush != 1 {
		t.Errorf("storeAuthCode(expired=%d) map len = %d, want 1", maxPendingAuthCodes, gotCodesAfterExpiredFlush)
	}

	// Fill remaining slots with unexpired codes and add one more; oldest unexpired must be evicted.
	for i := 1; i <= maxPendingAuthCodes; i++ {
		code := fmt.Sprintf("fresh-%d", i)
		authServer.storeAuthCode(AuthCode{Code: code, ExpiresAt: now.Add(defaultAuthCodeTTL + time.Duration(i)*time.Millisecond)}, now)
	}
	authServer.authCodesMu.Lock()
	gotCodesAtCap := len(authServer.authCodes)
	_, oldestFreshPresent := authServer.authCodes["fresh-0"]
	_, newestFreshPresent := authServer.authCodes[fmt.Sprintf("fresh-%d", maxPendingAuthCodes)]
	authServer.authCodesMu.Unlock()

	if gotCodesAtCap != maxPendingAuthCodes {
		t.Errorf("storeAuthCode(cap=%d) map len = %d, want %d", maxPendingAuthCodes, gotCodesAtCap, maxPendingAuthCodes)
	}
	if oldestFreshPresent {
		t.Errorf("storeAuthCode(cap=%d) retained oldest unexpired code %q, want evicted", maxPendingAuthCodes, "fresh-0")
	}
	if !newestFreshPresent {
		t.Errorf("storeAuthCode(cap=%d) dropped newest unexpired code, want retained", maxPendingAuthCodes)
	}
}

func TestAuthServer_ConcurrentVerifyAndOAuthStores(t *testing.T) {
	authServer := NewAuthServer("test-server", testLogger())
	authServer.SetTrustedProxyHops(-3)
	if got := authServer.proxyHops(); got != 0 {
		t.Fatalf("SetTrustedProxyHops(-3) stored %d, want 0", got)
	}
	authServer.SetTrustedProxyHops(1)

	token, err := authServer.GenerateAccessToken("dev@example.com", []string{"tools:read"}, time.Hour)
	if err != nil {
		t.Fatalf("GenerateAccessToken(%q) error = %v", "dev@example.com", err)
	}

	// Pre-fill stores to capacity so concurrent writes trigger O(1) eviction.
	now := time.Now()
	for i := range maxRegisteredClients {
		authServer.storeClient(RegisteredClient{ClientID: fmt.Sprintf("seed-c-%d", i), IssuedAt: int64(i)})
	}
	for i := range maxPendingAuthCodes {
		authServer.storeAuthCode(AuthCode{Code: fmt.Sprintf("seed-a-%d", i), ExpiresAt: now.Add(defaultAuthCodeTTL)}, now)
	}

	ctx := t.Context()
	var wg sync.WaitGroup
	wg.Add(4)

	go func() {
		defer wg.Done()
		for i := range 200 {
			req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/mcp", nil)
			req.Header.Set("X-Forwarded-For", "198.51.100.10")
			if _, verifyErr := authServer.VerifyToken(ctx, token, req); verifyErr != nil {
				t.Errorf("VerifyToken(iter=%d) error = %v", i, verifyErr)
				return
			}
		}
	}()

	go func() {
		defer wg.Done()
		for i := range 200 {
			authServer.SetTrustedProxyHops(i % 3)
		}
	}()

	go func() {
		defer wg.Done()
		for i := range 200 {
			authServer.storeClient(RegisteredClient{
				ClientID: fmt.Sprintf("conc-c-%d", i),
				IssuedAt: int64(maxRegisteredClients + i),
			})
		}
	}()

	go func() {
		defer wg.Done()
		for i := range 200 {
			code := fmt.Sprintf("conc-a-%d", i)
			authServer.storeAuthCode(AuthCode{Code: code, ExpiresAt: time.Now().Add(defaultAuthCodeTTL)}, time.Now())
			if i%2 == 0 {
				authServer.consumeAuthCode(code)
			}
		}
	}()

	wg.Wait()
}

func BenchmarkAuthServer_EvictAtCapacity(b *testing.B) {
	authServer := NewAuthServer("bench-server", testLogger())
	now := time.Now()
	for i := range maxRegisteredClients {
		authServer.storeClient(RegisteredClient{ClientID: fmt.Sprintf("c-%d", i), IssuedAt: int64(i)})
	}
	for i := range maxPendingAuthCodes {
		authServer.storeAuthCode(AuthCode{Code: fmt.Sprintf("a-%d", i), ExpiresAt: now.Add(defaultAuthCodeTTL)}, now)
	}

	b.Run("storeClient", func(b *testing.B) {
		b.ReportAllocs()
		for i := range b.N {
			authServer.storeClient(RegisteredClient{
				ClientID: fmt.Sprintf("bench-c-%d", i),
				IssuedAt: int64(maxRegisteredClients + i),
			})
		}
	})

	b.Run("storeAuthCode", func(b *testing.B) {
		b.ReportAllocs()
		for i := range b.N {
			authServer.storeAuthCode(AuthCode{
				Code:      fmt.Sprintf("bench-a-%d", i),
				ExpiresAt: now.Add(defaultAuthCodeTTL + time.Duration(i)*time.Nanosecond),
			}, now)
		}
	})
}

func BenchmarkAuthServer_VerifyTokenDuringOAuthEviction(b *testing.B) {
	authServer := NewAuthServer("bench-server", testLogger())
	authServer.SetTrustedProxyHops(1)
	token, err := authServer.GenerateAccessToken("dev@example.com", []string{"tools:read"}, time.Hour)
	if err != nil {
		b.Fatalf("GenerateAccessToken() error = %v", err)
	}
	now := time.Now()
	for i := range maxPendingAuthCodes {
		authServer.storeAuthCode(AuthCode{Code: fmt.Sprintf("seed-%d", i), ExpiresAt: now.Add(defaultAuthCodeTTL)}, now)
	}

	stop := make(chan struct{})
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				authServer.storeAuthCode(AuthCode{
					Code:      fmt.Sprintf("writer-%d", i),
					ExpiresAt: now.Add(defaultAuthCodeTTL + time.Duration(i)*time.Nanosecond),
				}, now)
			}
		}
	}()
	defer func() {
		close(stop)
		writerWG.Wait()
	}()

	ctx := b.Context()
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/mcp", nil)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, verifyErr := authServer.VerifyToken(ctx, token, req); verifyErr != nil {
				b.Errorf("VerifyToken() error = %v", verifyErr)
			}
		}
	})
}
