package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientIPWithHops(t *testing.T) {
	cases := []struct {
		name       string
		hops       int
		xff        string
		remoteAddr string
		want       string
	}{
		{
			name:       "hops=0 ignores spoofed X-Forwarded-For",
			hops:       0,
			xff:        "1.2.3.4, 5.6.7.8",
			remoteAddr: "198.51.100.7:12345",
			want:       "198.51.100.7",
		},
		{
			name:       "hops=1 picks rightmost XFF entry",
			hops:       1,
			xff:        "1.2.3.4, 198.51.100.99",
			remoteAddr: "10.0.0.1:443",
			want:       "198.51.100.99",
		},
		{
			name:       "hops=2 picks second from right",
			hops:       2,
			xff:        "9.9.9.9, 198.51.100.55, 10.0.0.2",
			remoteAddr: "10.0.0.1:443",
			want:       "198.51.100.55",
		},
		{
			name:       "invalid XFF entry falls back to RemoteAddr",
			hops:       1,
			xff:        "not-an-ip",
			remoteAddr: "203.0.113.4:8080",
			want:       "203.0.113.4",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := clientIPWithHops(req, tc.hops); got != tc.want {
				t.Errorf("clientIPWithHops(hops=%d, xff=%q, remote=%q) = %q, want %q", tc.hops, tc.xff, tc.remoteAddr, got, tc.want)
			}
		})
	}
}

func TestIPRateLimiter_BurstRefillAndEviction(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	limiter := newIPRateLimiter(1.0, 2, 2)
	limiter.now = func() time.Time { return now }

	if !limiter.allow("198.51.100.1") || !limiter.allow("198.51.100.1") {
		t.Fatal("allow(198.51.100.1) rejected within initial burst of 2")
	}
	if limiter.allow("198.51.100.1") {
		t.Errorf("allow(198.51.100.1) succeeded after exhausting burst of 2, want false")
	}

	// Refill 1 token after 1 second.
	now = now.Add(time.Second)
	if !limiter.allow("198.51.100.1") {
		t.Errorf("allow(198.51.100.1) rejected after 1s refill, want true")
	}

	// Capacity eviction: maxEntries=2 must stay bounded under distinct IPs.
	limiter.allow("198.51.100.2")
	limiter.allow("198.51.100.3")
	if got := len(limiter.buckets); got > 2 {
		t.Errorf("ipRateLimiter bucket count = %d, want <= 2", got)
	}
}

func TestIPRateLimiter_HTTP429AndStructuredEvent(t *testing.T) {
	var out syncBuffer
	prev := slog.Default()
	slog.SetDefault(newCloudLoggingLogger(&out, slog.LevelInfo))
	t.Cleanup(func() { slog.SetDefault(prev) })

	limiter := newIPRateLimiter(0.001, 1, 16)
	handler := limiter.wrap("dcr", 60, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))

	req1 := httptest.NewRequest(http.MethodPost, "/api/oauth/register", strings.NewReader(`{}`))
	req1.RemoteAddr = "198.51.100.42:1000"
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("first request status = %d, want 201", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/oauth/register", strings.NewReader(`{}`))
	req2.RemoteAddr = "198.51.100.42:1001"
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request status = %d, want 429", rec2.Code)
	}
	if got := rec2.Header().Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want %q", got, "60")
	}

	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &rec); err != nil {
		t.Fatalf("json.Unmarshal(%q) failed: %v", out.String(), err)
	}
	if rec["severity"] != "WARNING" || rec["event"] != "rate_limited" || rec["bucket"] != "dcr" {
		t.Errorf("rate_limited log = %v, want severity=WARNING event=rate_limited bucket=dcr", rec)
	}
}

func TestAuthServer_BoundedClientAndCodeMaps(t *testing.T) {
	authServer := NewAuthServer("test-server", testLogger())

	authServer.mu.Lock()
	for i := range maxRegisteredClients {
		id := "c-" + string(rune('a'+(i%26))) + "-" + time.Duration(i).String()
		authServer.clients[id] = RegisteredClient{ClientID: id, IssuedAt: int64(i)}
	}
	authServer.evictClientsIfFullLocked()
	gotClients := len(authServer.clients)
	authServer.mu.Unlock()

	if gotClients >= maxRegisteredClients {
		t.Errorf("evictClientsIfFullLocked left %d clients, want < %d", gotClients, maxRegisteredClients)
	}

	authServer.mu.Lock()
	expired := time.Now().Add(-time.Minute)
	for i := range maxPendingAuthCodes {
		code := "code-" + time.Duration(i).String()
		authServer.authCodes[code] = AuthCode{Code: code, ExpiresAt: expired}
	}
	authServer.evictAuthCodesIfFullLocked(time.Now())
	gotCodes := len(authServer.authCodes)
	authServer.mu.Unlock()

	if gotCodes != 0 {
		t.Errorf("evictAuthCodesIfFullLocked left %d expired codes, want 0", gotCodes)
	}
}
