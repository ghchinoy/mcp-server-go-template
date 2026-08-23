package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// McpMultiplexerHandler routes incoming HTTP requests to either the modern
// Streamable HTTP transport (configured statelessly) or the legacy Server-Sent
// Events (SSE) streaming transport.
//
// This dual-transport design allows a single server deployment to serve:
//   - OpenCode, Cursor, and agy via Streamable HTTP (Stateless POST requests)
//   - Claude Desktop and legacy clients via SSE (GET /sse stream connections)
//   - Gemini Spark via dynamic DCR and Streamable HTTP
type McpMultiplexerHandler struct {
	sseHandler        http.Handler
	streamableHandler http.Handler
}

// NewMcpMultiplexerHandler initializes both MCP transport handlers.
func NewMcpMultiplexerHandler(getServer func(*http.Request) *mcp.Server) *McpMultiplexerHandler {
	return &McpMultiplexerHandler{
		sseHandler: mcp.NewSSEHandler(getServer, nil),
		streamableHandler: mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{
			Stateless: true,
		}),
	}
}

func (h *McpMultiplexerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Allow clients to explicitly force legacy SSE mode via request header.
	if strings.EqualFold(r.Header.Get("X-Mcp-Force-Sse"), "true") {
		h.sseHandler.ServeHTTP(w, r)
		return
	}

	// 2. Check for sessionId in URL query parameters (case-insensitive).
	hasSessionID := false
	for k := range r.URL.Query() {
		if strings.ToLower(k) == "sessionid" {
			hasSessionID = true
			break
		}
	}

	// 3. Route to Streamable HTTP if:
	//    - Mcp-Session-Id header is present (standard Streamable HTTP client session)
	//    - HTTP DELETE method (Streamable HTTP session termination)
	//    - HTTP POST without query sessionId (stateless JSON-RPC request transport)
	if r.Header.Get("Mcp-Session-Id") != "" ||
		r.Method == http.MethodDelete ||
		(r.Method == http.MethodPost && !hasSessionID) {
		h.streamableHandler.ServeHTTP(w, r)
		return
	}

	// 4. Default fallback: Server-Sent Events (GET stream establishment or POST with query sessionId).
	h.sseHandler.ServeHTTP(w, r)
}

// logMCPMethod is an HTTP middleware that peeks into incoming JSON-RPC POST bodies
// to log the MCP method name (e.g. "initialize", "tools/list", "tools/call").
func logMCPMethod(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Body != nil {
			bodyBytes, err := io.ReadAll(r.Body)
			if err == nil {
				r.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

				var rpcReq struct {
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				if json.Unmarshal(bodyBytes, &rpcReq) == nil && rpcReq.Method != "" {
					if rpcReq.Method == "tools/call" {
						var callParams struct {
							Name string `json:"name"`
						}
						_ = json.Unmarshal(rpcReq.Params, &callParams)
						log.Printf("[MCP] tools/call: %s (from %s)", callParams.Name, r.RemoteAddr)
					} else {
						log.Printf("[MCP] %s (from %s)", rpcReq.Method, r.RemoteAddr)
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
