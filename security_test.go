package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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
