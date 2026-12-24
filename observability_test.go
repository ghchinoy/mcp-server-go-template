package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestCloudLoggingLogger_Formatting(t *testing.T) {
	var out syncBuffer
	logger := newCloudLoggingLogger(&out, slog.LevelDebug)
	logger.Warn("test warning", "event", "rate_limited", "bucket", "dcr")

	var rec map[string]any
	if err := json.Unmarshal([]byte(out.String()), &rec); err != nil {
		t.Fatalf("json.Unmarshal(%q) failed: %v", out.String(), err)
	}
	if rec["severity"] != "WARNING" {
		t.Errorf("cloud logging severity = %v, want %q", rec["severity"], "WARNING")
	}
	if rec["message"] != "test warning" {
		t.Errorf("cloud logging message = %v, want %q", rec["message"], "test warning")
	}
	if rec["event"] != "rate_limited" {
		t.Errorf("cloud logging event = %v, want %q", rec["event"], "rate_limited")
	}
}

func TestRequestLogger_CloudTraceCorrelation(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "demo-proj")

	cases := []struct {
		name      string
		header    string
		wantTrace string
	}{
		{
			name:      "valid trace header normalized to lowercase",
			header:    "105445AA7843BC8BF206B12000100000/12345;o=1",
			wantTrace: "projects/demo-proj/traces/105445aa7843bc8bf206b12000100000",
		},
		{
			name:      "all-zero trace id ignored",
			header:    "00000000000000000000000000000000/1",
			wantTrace: "",
		},
		{
			name:      "malformed trace header ignored",
			header:    "not-a-valid-trace-id/1",
			wantTrace: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out syncBuffer
			base := newCloudLoggingLogger(&out, slog.LevelInfo)
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.RemoteAddr = "203.0.113.10:54321"
			req.Header.Set("X-Cloud-Trace-Context", tc.header)

			requestLoggerWithBase(base, req).Info("hello")

			var rec map[string]any
			if err := json.Unmarshal([]byte(out.String()), &rec); err != nil {
				t.Fatalf("json.Unmarshal(%q) failed: %v", out.String(), err)
			}
			got, _ := rec["logging.googleapis.com/trace"].(string)
			if got != tc.wantTrace {
				t.Errorf("requestLogger(%q) trace = %q, want %q", tc.header, got, tc.wantTrace)
			}
			if rec["remoteIP"] != "203.0.113.10" {
				t.Errorf("requestLogger(%q) remoteIP = %v, want %q", tc.header, rec["remoteIP"], "203.0.113.10")
			}
		})
	}
}

func TestMCPTelemetryMiddleware_EmitsCanonicalEvent(t *testing.T) {
	var out syncBuffer
	logger := newCloudLoggingLogger(&out, slog.LevelInfo)

	hookCalled := false
	hooks := &ServerHooks{
		MCPMiddleware: func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				hookCalled = true
				return next(ctx, method, req)
			}
		},
	}

	mcpServer := NewMCPServerWithHooks(logger, hooks)
	authServer := NewAuthServer("test-server", logger)
	ts := httptest.NewServer(buildHTTPMuxWithOptions(mcpServer, authServer, true, logger, defaultRateLimiters(), hooks))
	defer ts.Close()

	token, err := authServer.GenerateAccessToken("alice@example.com", []string{"tools:read", "tools:execute"}, time.Hour)
	if err != nil {
		t.Fatalf("GenerateAccessToken(%q) failed: %v", "alice@example.com", err)
	}

	ctx := t.Context()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		DisableStandaloneSSE: true,
		HTTPClient:           &http.Client{Transport: &bearerRoundTripper{token: token}},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "telemetry-test", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("client.Connect(%q) failed: %v", transport.Endpoint, err)
	}
	defer cs.Close()

	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{"message": "ping"},
	}); err != nil {
		t.Fatalf("cs.CallTool(%q) failed: %v", "echo", err)
	}

	if !hookCalled {
		t.Errorf("ServerHooks.MCPMiddleware was not invoked")
	}

	foundCallEvent := false
	for line := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if rec["event"] == "mcp_request_completed" && rec["method"] == "tools/call" {
			foundCallEvent = true
			if rec["tool"] != "echo" {
				t.Errorf("mcp_request_completed tool = %v, want %q", rec["tool"], "echo")
			}
			if rec["sub"] != "alice@example.com" {
				t.Errorf("mcp_request_completed sub = %v, want %q", rec["sub"], "alice@example.com")
			}
			if rec["transport"] != transportStreamableHTTP {
				t.Errorf("mcp_request_completed transport = %v, want %q", rec["transport"], transportStreamableHTTP)
			}
			if rec["is_error"] != false {
				t.Errorf("mcp_request_completed is_error = %v, want false", rec["is_error"])
			}
			if _, ok := rec["duration_ms"]; !ok {
				t.Errorf("mcp_request_completed missing duration_ms field: %v", rec)
			}
		}
	}
	if !foundCallEvent {
		t.Errorf("MCPTelemetryMiddleware(%q) missing mcp_request_completed event in logs:\n%s", "tools/call", out.String())
	}
}

func TestHTTPServer_ZeroWriteTimeoutAndStatelessKeepAliveSafe(t *testing.T) {
	srv := newHTTPServer(":0", http.NewServeMux())
	if srv.WriteTimeout != 0 {
		t.Errorf("newHTTPServer WriteTimeout = %v, want 0 (streams must not be severed at 60s)", srv.WriteTimeout)
	}

	// Verify stateless subscriptions/listen does not trigger server->client ping
	// failures ("stateless servers cannot make requests").
	var logBuf syncBuffer
	logger := newCloudLoggingLogger(&logBuf, slog.LevelDebug)
	mcpServer := NewMCPServer(logger)
	authServer := NewAuthServer("test-server", logger)
	ts := httptest.NewServer(buildHTTPMux(mcpServer, authServer, false, logger))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	listenBody := `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"},"toolsListChanged":true}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/mcp", strings.NewReader(listenBody))
	if err != nil {
		t.Fatalf("http.NewRequestWithContext(subscriptions/listen) failed: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")

	resp, err := http.DefaultClient.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}

	if strings.Contains(logBuf.String(), "stateless servers cannot make requests") {
		t.Errorf("stateless server logged ping failure during subscriptions/listen:\n%s", logBuf.String())
	}
}
