# Cloud Observability Guide

`mcp-server-go-template` emits Cloud Logging compatible structured JSON logs on stdout whenever `K_SERVICE` is set (automatic on Cloud Run) or `LOG_FORMAT=json` is configured. It ships an idempotent [`scripts/observability.sh`](../scripts/observability.sh) bootstrap script that creates **4 low-cardinality Cloud Logging counter metrics** and a **3-row Cloud Monitoring dashboard**.

```bash
# Validate generated metric and dashboard JSON without mutating GCP
./scripts/observability.sh --project my-gcp-project --service mcp-server --dry-run

# Create or update metrics and dashboard in place
./scripts/observability.sh --project my-gcp-project --service mcp-server
```

---

## 1. Structured Event Schema & Trace Correlation

[`github.com/ghchinoy/mcpkit/telemetry`](https://github.com/ghchinoy/mcpkit) maps `slog` keys for native Cloud Logging ingestion (`severity` with `WARN` mapped to `WARNING`, and `message`) and enriches every request logger via `telemetry.RequestLogger(r, ...)` with:

* `remoteIP`: Extracted right-to-left using `TRUSTED_PROXY_HOPS` (`1` on Cloud Run behind Google Front End).
* `path`: HTTP request path (`/mcp`, `/sse`, `/api/oauth/token`, `/api/oauth/register`).
* `logging.googleapis.com/trace`: Validated 32-hex lowercase Cloud Trace ID parsed from `X-Cloud-Trace-Context` when `CLOUD_TRACE_PROJECT` or `GOOGLE_CLOUD_PROJECT` is set.

`server.AddReceivingMiddleware(telemetry.MCPTelemetryMiddleware(logger))` emits one canonical `mcp_request_completed` event across both Streamable HTTP and legacy SSE containing `method`, `tool` / `prompt` / `resource`, `sub`, `client_name`, `client_version`, `transport`, `protocol_version`, `duration_ms`, `duration_us`, `is_error`, and `ok`. Passing `telemetry.StatelessServerLogger(logger)` to `mcp.ServerOptions.Logger` (and automatically inside `transport.NewMultiplexer`) suppresses ephemeral stateless `server session connected/disconnected` INFO chatter while keeping `mcp_request_completed` at `INFO`.

### Optional OpenTelemetry Seam

Core `go.mod` intentionally omits OpenTelemetry exporter modules to keep container builds small and fast. Downstream services that want distributed OTel spans or Prometheus/OTLP histograms can wire `otelhttp` and an MCP span wrapper through `ServerHooks` (`NewMCPServerWithHooks` and `buildHTTPMuxWithOptions`).

---

## 2. Cardinality Guardrails

Cloud Monitoring charges per active time series, so metric labels must remain strictly bounded:

| Metric | Labels (Bounded) | Excluded from Metric Labels (Query via Logs Panels) |
| :--- | :--- | :--- |
| `<prefix>_mcp_tool_calls` | `tool`, `transport`, `ok` | `sub`, `client_id`, `remoteIP`, `duration_ms` |
| `<prefix>_mcp_methods` | `method`, `transport` | `sub`, `client_id`, `remoteIP` |
| `<prefix>_auth_events` | `event` (`token_issued`, `auth_rejected`, `dcr_registered`) | `sub`, `client_id`, `remoteIP` |
| `<prefix>_security_events` | `event` (`rate_limited`, `origin_rejected`) | `remoteIP`, `bucket` |

Never attach `sub`, `client_id`, `remoteIP`, or request IDs to log-based metric labels. Inspect per-user and per-session activity in Cloud Logging instead.

---

## 3. Dashboard Layout

* **Row 1 (Built-in Cloud Run Metrics):** Request rate by status class (`2xx`/`4xx`/`5xx`), p50/p95 request latency, container memory utilization (p95), and active vs. idle container instance count.
* **Row 2 (Low-Cardinality Log-Based Counters):** MCP tool calls (`tool`, `transport`, `ok`), MCP methods (`method`, `transport`), OAuth 2.1 lifecycle events, and security guardrail rejections.
* **Row 3 (Embedded Cloud Logging Logs Panels):** Recent `mcp_request_completed` events (showing `sub`, `tool`, `duration_ms`, and trace links) and `severity >= WARNING` rejections (`rate_limited`, `auth_rejected`, and tool errors).

---

## 4. Useful `gcloud logging read` Queries

### Inspect recent MCP tool calls for a specific user (`sub`)

```bash
gcloud logging read \
  'resource.type="cloud_run_revision" AND resource.labels.service_name="mcp-server" AND jsonPayload.event="mcp_request_completed" AND jsonPayload.sub="developer@example.com"' \
  --project="my-gcp-project" \
  --limit=50 \
  --format='table(timestamp,jsonPayload.method,jsonPayload.tool,jsonPayload.transport,jsonPayload.duration_ms,jsonPayload.is_error)'
```

### Audit rate-limit and auth rejections

```bash
gcloud logging read \
  'resource.type="cloud_run_revision" AND resource.labels.service_name="mcp-server" AND severity>=WARNING' \
  --project="my-gcp-project" \
  --limit=50 \
  --format='table(timestamp,severity,jsonPayload.event,jsonPayload.bucket,jsonPayload.reason,jsonPayload.remoteIP)'
```
