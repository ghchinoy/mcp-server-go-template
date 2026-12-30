---
title: Observability & Rate Limiting
description: Cloud Logging JSON slog, Cloud Trace correlation, MCP telemetry middleware, bounded IPv6 /64 rate limiting, and Cloud Monitoring dashboards.
sidebar:
  order: 7
---

## 1. Structured Cloud Logging & Trace Correlation (`mcpkit/telemetry`)

`telemetry.NewLogger()` writes Cloud Logging compatible JSON (`severity` with `WARN` mapped to `WARNING`, and `message`) to stdout whenever `K_SERVICE` is set or `LOG_FORMAT=json` is configured, and human-readable text to stderr locally.

* **Canonical MCP completion events:** `server.AddReceivingMiddleware(telemetry.MCPTelemetryMiddleware(logger))` emits one `event="mcp_request_completed"` log entry across both Streamable HTTP and legacy SSE containing `method`, `tool` / `prompt` / `resource`, `sub`, `client_name`, `client_version`, `transport`, `protocol_version`, `duration_ms`, `duration_us`, `is_error`, and `ok`.
* **Cloud Trace linking:** `telemetry.NewRequestLoggerFunc` attaches `remoteIP`, `path`, and validated `logging.googleapis.com/trace`, 16-hex `logging.googleapis.com/spanId`, and `logging.googleapis.com/trace_sampled` fields parsed from `X-Cloud-Trace-Context` (converting decimal span IDs to zero-padded hex) or W3C `traceparent` when `CLOUD_TRACE_PROJECT` or `GOOGLE_CLOUD_PROJECT` is set.
* **Quiet stateless lifecycle logs:** Passing `telemetry.StatelessServerLogger(logger)` to `mcp.ServerOptions.Logger` (and automatically inside `transport.NewMultiplexer`) suppresses ephemeral `server session connected/disconnected` INFO chatter while keeping `mcp_request_completed` at `INFO`.
* **Optional OpenTelemetry seam:** Wire `otelhttp` or OTel MCP spans through `telemetry.ServerHooks` (`NewMCPServerWithHooks` and `buildHTTPMuxWithOptions`) without adding OTel exporter modules to core `go.mod`.

---

## 2. Bounded Rate Limiting & Proxy-Safe Client IPs (`mcpkit/netsec`)

`netsec.DefaultRateLimiters()` pairs right-to-left `TRUSTED_PROXY_HOPS` `X-Forwarded-For` parsing (`netsec.ClientIP`) with bounded per-IP token buckets (`maxEntries = 4096`, IPv6 `/64` prefix aggregation, O(1) LRU eviction, and a flood overflow guard) plus `netsec.MaxBodyBytes`:

| Endpoint Group | Sustained Rate | Burst | Body Limit |
| :--- | :--- | :--- | :--- |
| `/api/oauth/register` (DCR) | `10 / hour` | `5` | `64 KiB` |
| `/authorize`, `/api/oauth/token` | `1 / sec` | `15` | `64 KiB` |
| `/mcp`, `/sse`, `/` | `20 / sec` | `100` (agent fan-out safe) | `4 MiB` |

Rejected requests return `429 Too Many Requests` with `Retry-After` and emit a trace-correlated `WARNING` log (`event="rate_limited"`, `bucket`, `remoteIP`). Set `TRUSTED_PROXY_HOPS=1` on Cloud Run behind Google Front End so clients cannot spoof leftmost `X-Forwarded-For` values.

---

## 3. One-Command Cloud Monitoring Dashboard

Provision **4 low-cardinality Cloud Logging counter metrics** and a **3-row Cloud Monitoring dashboard** with [`scripts/observability.sh`](https://github.com/ghchinoy/mcp-server-go-template/blob/main/scripts/observability.sh):

```bash
# Preview and validate generated metric and dashboard JSON
./scripts/observability.sh --project my-gcp-project --service mcp-server --dry-run

# Create or update metrics and dashboard in place
./scripts/observability.sh --project my-gcp-project --service mcp-server
```

Metric labels stay strictly bounded (`tool`, `method`, `transport`, `ok`, `event`). High-cardinality fields (`sub`, `client_id`, `remoteIP`, `duration_us`) live in embedded Cloud Logging Logs Panels and `gcloud logging read` queries rather than billable metric labels. See [`docs/observability.md`](https://github.com/ghchinoy/mcp-server-go-template/blob/main/docs/observability.md) for ready-to-run `gcloud logging read` queries.
