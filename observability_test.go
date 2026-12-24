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

	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/ghchinoy/mcpkit/telemetry"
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

func TestMCPTelemetryMiddleware_EmitsCanonicalEvent(t *testing.T) {
	var out syncBuffer
	logger := telemetry.NewCloudLoggingLogger(&out, slog.LevelInfo)

	hookCalled := false
	hooks := &telemetry.ServerHooks{
		MCPMiddleware: func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				hookCalled = true
				return next(ctx, method, req)
			}
		},
	}

	mcpServer := NewMCPServerWithHooks(logger, hooks)
	authServer := NewAuthServer("test-server", logger)
	ts := httptest.NewServer(buildHTTPMuxWithOptions(mcpServer, authServer, true, logger, netsec.DefaultRateLimiters(), hooks, 0))
	defer ts.Close()

	token, err := authServer.GenerateAccessToken("alice@example.com", []string{"tools:read", "tools:execute"}, time.Hour)
	if err != nil {
		t.Fatalf("GenerateAccessToken(%q) failed: %v", "alice@example.com", err)
	}

	ctx := t.Context()
	clientTransport := &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		DisableStandaloneSSE: true,
		HTTPClient:           &http.Client{Transport: &bearerRoundTripper{token: token}},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "telemetry-test", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect(%q) failed: %v", clientTransport.Endpoint, err)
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
			if rec["client_name"] != "telemetry-test" || rec["client_version"] != "1.0.0" {
				t.Errorf("mcp_request_completed client = (%v, %v), want (telemetry-test, 1.0.0)", rec["client_name"], rec["client_version"])
			}
			if rec["transport"] != telemetry.TransportStreamableHTTP {
				t.Errorf("mcp_request_completed transport = %v, want %q", rec["transport"], telemetry.TransportStreamableHTTP)
			}
			if rec["is_error"] != false {
				t.Errorf("mcp_request_completed is_error = %v, want false", rec["is_error"])
			}
			if _, ok := rec["duration_ms"]; !ok {
				t.Errorf("mcp_request_completed missing duration_ms field: %v", rec)
			}
			if _, ok := rec["duration_us"]; !ok {
				t.Errorf("mcp_request_completed missing duration_us field: %v", rec)
			}
		}
		if msg, _ := rec["message"].(string); strings.Contains(msg, "server session") {
			t.Errorf("StatelessServerLogger emitted noisy session lifecycle log: %v", rec)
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
	logger := telemetry.NewCloudLoggingLogger(&logBuf, slog.LevelDebug)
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
