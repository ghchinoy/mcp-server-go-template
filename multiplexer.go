package main

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultStreamKeepAlive = 25 * time.Second

// McpMultiplexerHandler routes incoming HTTP requests to either the modern
// Streamable HTTP transport (configured statelessly for MCP 2026-07-28 and
// serverless cold-start resilience) or the legacy Server-Sent Events (SSE)
// streaming transport during its 12-month deprecation window (SEP-2596).
//
// This dual-transport design allows a single server deployment to serve:
//   - Modern MCP 2026-07-28 and 2025-xx clients (OpenCode, Cursor, Gemini Spark, agy) via Streamable HTTP
//   - Legacy SSE clients via GET /sse streams and POST ?sessionId=... messages
type McpMultiplexerHandler struct {
	logger            *slog.Logger
	sseHandler        http.Handler
	streamableHandler http.Handler
}

// NewMcpMultiplexerHandler initializes both MCP transport handlers with structured
// slog observability, redacted OnRequestSummary hooks, and cancellation propagation.
func NewMcpMultiplexerHandler(getServer func(*http.Request) *mcp.Server, logger *slog.Logger) *McpMultiplexerHandler {
	if logger == nil {
		logger = slog.Default()
	}

	return &McpMultiplexerHandler{
		logger:     logger,
		sseHandler: mcp.NewSSEHandler(getServer, nil),
		streamableHandler: mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{
			Stateless:                    true,
			Logger:                       logger,
			PropagateRequestCancellation: true,
			StreamKeepAlive:              defaultStreamKeepAlive,
			// Logged at Debug because canonical dispatched telemetry is emitted
			// once per call by MCPTelemetryMiddleware (AddReceivingMiddleware).
			OnRequestSummary: func(ctx context.Context, summary mcp.StreamableHTTPRequestSummary) {
				loggerFromContext(ctx, logger).Debug("mcp streamable pre-dispatch summary",
					"method", summary.Method,
					"is_notification", summary.IsNotification,
					"is_response", summary.IsResponse,
				)
			},
		}),
	}
}

func (h *McpMultiplexerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := contextWithRequestLogger(r.Context(), requestLoggerWithBase(h.logger, r))
	if protoVer := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version")); protoVer != "" {
		ctx = contextWithProtocolVersion(ctx, protoVer)
	}

	// 1. Allow GET clients to explicitly force legacy SSE mode via request header
	//    (restricted to GET so Streamable-HTTP clients that attach this header
	//    unconditionally to POST handshakes do not get misrouted to SSEHandler).
	if r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("X-Mcp-Force-Sse"), "true") {
		h.sseHandler.ServeHTTP(w, r.WithContext(contextWithTransport(ctx, transportLegacySSE)))
		return
	}

	// 2. Check for legacy SSE sessionId query parameter (case-insensitive).
	hasSessionID := false
	for k := range r.URL.Query() {
		if strings.EqualFold(k, "sessionid") {
			hasSessionID = true
			break
		}
	}

	// 3. Route to Streamable HTTP if:
	//    - MCP-Protocol-Version header is present (SEP-2243 / 2026-07-28+)
	//    - Mcp-Session-Id header is present (2025-xx Streamable HTTP client)
	//    - HTTP DELETE method (session termination)
	//    - HTTP POST without legacy query sessionId (stateless JSON-RPC transport)
	if r.Header.Get("MCP-Protocol-Version") != "" ||
		r.Header.Get("Mcp-Session-Id") != "" ||
		r.Method == http.MethodDelete ||
		(r.Method == http.MethodPost && !hasSessionID) {
		h.streamableHandler.ServeHTTP(w, r.WithContext(contextWithTransport(ctx, transportStreamableHTTP)))
		return
	}

	// 4. Default fallback: Legacy Server-Sent Events (GET stream or POST with query sessionId).
	h.sseHandler.ServeHTTP(w, r.WithContext(contextWithTransport(ctx, transportLegacySSE)))
}
