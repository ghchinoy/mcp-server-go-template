package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	transportStreamableHTTP = "streamable-http"
	transportLegacySSE      = "sse"
)

// ServerHooks defines optional extension seams so downstream servers can attach
// OpenTelemetry (e.g. otelhttp, OTel spans, and histograms) or custom middleware
// without adding heavy telemetry exporters to the template's core go.mod.
type ServerHooks struct {
	HTTPMiddleware func(http.Handler) http.Handler
	MCPMiddleware  mcp.Middleware
}

// newLogger returns a Cloud Logging compatible JSON slog.Logger on stdout when
// running on Cloud Run (K_SERVICE != "") or when LOG_FORMAT=json is set.
// Otherwise it returns a human-readable text logger on stderr for local dev.
func newLogger() *slog.Logger {
	useJSON := strings.TrimSpace(os.Getenv("K_SERVICE")) != "" ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("LOG_FORMAT")), "json")
	if useJSON {
		return newCloudLoggingLogger(os.Stdout, slog.LevelInfo)
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// newCloudLoggingLogger creates a JSON slog.Logger formatted for Google Cloud
// Logging, mapping slog's "level" to "severity" (with WARN -> WARNING) and
// "msg" to "message".
func newCloudLoggingLogger(w io.Writer, level slog.Leveler) *slog.Logger {
	opts := &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch a.Key {
			case slog.LevelKey:
				a.Key = "severity"
				if lvl, ok := a.Value.Any().(slog.Level); ok {
					a.Value = slog.StringValue(cloudLoggingSeverity(lvl))
				}
			case slog.MessageKey:
				a.Key = "message"
			}
			return a
		},
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

func cloudLoggingSeverity(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "DEBUG"
	case level < slog.LevelWarn:
		return "INFO"
	case level < slog.LevelError:
		return "WARNING"
	default:
		return "ERROR"
	}
}

// normalizeTraceID validates that raw is a 32-character non-zero hexadecimal
// Cloud Trace ID and returns it normalized to lowercase ASCII hex.
func normalizeTraceID(raw string) (string, bool) {
	if len(raw) != 32 {
		return "", false
	}
	var buf [32]byte
	nonZero := false
	for i := range 32 {
		c := raw[i]
		switch {
		case c >= '0' && c <= '9':
			if c != '0' {
				nonZero = true
			}
			buf[i] = c
		case c >= 'a' && c <= 'f':
			nonZero = true
			buf[i] = c
		case c >= 'A' && c <= 'F':
			nonZero = true
			buf[i] = c + ('a' - 'A')
		default:
			return "", false
		}
	}
	if !nonZero {
		return "", false
	}
	return string(buf[:]), true
}

func traceProjectID() string {
	if p := strings.TrimSpace(os.Getenv("CLOUD_TRACE_PROJECT")); p != "" {
		return p
	}
	return strings.TrimSpace(os.Getenv("GOOGLE_CLOUD_PROJECT"))
}

// requestLogger returns a slog.Logger enriched with remoteIP, path, and
// Cloud Trace correlation fields extracted from X-Cloud-Trace-Context when valid.
func requestLogger(r *http.Request) *slog.Logger {
	return requestLoggerWithBase(slog.Default(), r)
}

func requestLoggerWithBase(base *slog.Logger, r *http.Request) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	if r == nil {
		return base
	}
	attrs := []any{
		"remoteIP", clientIP(r),
		"path", r.URL.Path,
	}
	if traceHeader := strings.TrimSpace(r.Header.Get("X-Cloud-Trace-Context")); traceHeader != "" {
		traceID, _, _ := strings.Cut(traceHeader, "/")
		if traceID, ok := normalizeTraceID(strings.TrimSpace(traceID)); ok {
			key, val := "traceId", traceID
			if proj := traceProjectID(); proj != "" {
				key = "logging.googleapis.com/trace"
				val = "projects/" + proj + "/traces/" + traceID
			}
			attrs = append(attrs, key, val)
		}
	}
	return base.With(attrs...)
}

type obsContextKey int

const (
	obsLoggerKey obsContextKey = iota
	obsTransportKey
	obsProtocolVersionKey
)

func contextWithRequestLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, obsLoggerKey, logger)
}

func loggerFromContext(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	if ctx != nil {
		if l, ok := ctx.Value(obsLoggerKey).(*slog.Logger); ok && l != nil {
			return l
		}
	}
	if fallback != nil {
		return fallback
	}
	return slog.Default()
}

func contextWithTransport(ctx context.Context, transport string) context.Context {
	return context.WithValue(ctx, obsTransportKey, transport)
}

func transportFromContext(ctx context.Context) string {
	if ctx != nil {
		if t, ok := ctx.Value(obsTransportKey).(string); ok && t != "" {
			return t
		}
	}
	return "unknown"
}

func contextWithProtocolVersion(ctx context.Context, version string) context.Context {
	return context.WithValue(ctx, obsProtocolVersionKey, version)
}

func protocolVersionFromContext(ctx context.Context) string {
	if ctx != nil {
		if v, ok := ctx.Value(obsProtocolVersionKey).(string); ok {
			return v
		}
	}
	return ""
}

// MCPTelemetryMiddleware returns a go-sdk receiving middleware that emits one
// canonical structured completion event (event="mcp_request_completed") across
// both Streamable HTTP and legacy SSE transports.
func MCPTelemetryMiddleware(fallbackLogger *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			start := time.Now()
			res, err := next(ctx, method, req)
			durationMs := time.Since(start).Milliseconds()

			isError := err != nil
			if !isError {
				if callRes, ok := res.(*mcp.CallToolResult); ok && callRes != nil && callRes.IsError {
					isError = true
				}
			}

			attrs := []any{
				"event", "mcp_request_completed",
				"method", method,
				"transport", transportFromContext(ctx),
				"duration_ms", durationMs,
				"is_error", isError,
				"ok", !isError,
			}

			if protoVer := protocolVersionFromContext(ctx); protoVer != "" {
				attrs = append(attrs, "protocol_version", protoVer)
			}

			if req != nil {
				switch p := req.GetParams().(type) {
				case *mcp.CallToolParamsRaw:
					if p != nil && p.Name != "" {
						attrs = append(attrs, "tool", p.Name)
					}
				case *mcp.CallToolParams:
					if p != nil && p.Name != "" {
						attrs = append(attrs, "tool", p.Name)
					}
				case *mcp.GetPromptParams:
					if p != nil && p.Name != "" {
						attrs = append(attrs, "prompt", p.Name)
					}
				case *mcp.ReadResourceParams:
					if p != nil && p.URI != "" {
						attrs = append(attrs, "resource", p.URI)
					}
				}
			}

			if info := sdkauth.TokenInfoFromContext(ctx); info != nil {
				if info.UserID != "" {
					attrs = append(attrs, "sub", info.UserID)
				}
				if cid, ok := info.Extra["client_id"].(string); ok && cid != "" {
					attrs = append(attrs, "client_id", cid)
				}
			}

			logger := loggerFromContext(ctx, fallbackLogger)
			level, msg := slog.LevelInfo, "mcp request completed"
			if isError {
				level, msg = slog.LevelWarn, "mcp request completed with error"
			}
			logger.Log(ctx, level, msg, attrs...)

			return res, err
		}
	}
}
