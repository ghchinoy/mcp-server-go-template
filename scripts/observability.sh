#!/usr/bin/env bash
# Provisions low-cardinality Cloud Logging metrics and a Cloud Monitoring
# dashboard for Go MCP servers built from mcp-server-go-template.
# Idempotent: re-running updates existing metrics and the dashboard in place.
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: ./scripts/observability.sh [options]

  --env-file FILE           Load defaults from an env file (default: ./.env if present).
                            Precedence: CLI flags > shell env > env file > script defaults.
  --project ID              Google Cloud project (env GOOGLE_CLOUD_PROJECT / GCP_PROJECT, or gcloud default)
  --service NAME            Cloud Run service name (env SERVICE_NAME, default mcp-server)
  --metric-prefix PREFIX    Prefix for log-based metric names (default mcp_server)
  --dry-run                 Print the plan and validate generated configs without mutating GCP
  -h, --help                Show this help

Creates/updates 4 low-cardinality log-based counter metrics:
  - <prefix>_mcp_tool_calls     (labels: tool, transport, ok)
  - <prefix>_mcp_methods        (labels: method, transport)
  - <prefix>_auth_events        (label: event)
  - <prefix>_security_events    (label: event)

and a 3-row Cloud Monitoring dashboard ("Go MCP Server (<service>)") combining
Cloud Run traffic/latency/memory/instances, MCP/auth/security counters, and
embedded Cloud Logging Logs Panels (keeping high-cardinality sub/client_id out
of metric labels).
USAGE
}

die() { echo "error: $*" >&2; exit 1; }

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ENV_FILE=""
ARGS=("$@")
for ((i = 0; i < ${#ARGS[@]}; i++)); do
  if [[ "${ARGS[$i]}" == "--env-file" && $((i + 1)) -lt ${#ARGS[@]} ]]; then
    ENV_FILE="${ARGS[$((i + 1))]}"
  fi
done
if [[ -z "$ENV_FILE" && -f "${REPO_ROOT}/.env" ]]; then
  ENV_FILE="${REPO_ROOT}/.env"
fi

load_env_file() {
  local file="$1" line key val
  [[ -f "$file" ]] || die "env file not found: $file"
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line#"${line%%[![:space:]]*}"}"
    [[ -z "$line" || "$line" == \#* ]] && continue
    [[ "$line" == *=* ]] || continue
    key="${line%%=*}"
    val="${line#*=}"
    key="${key%"${key##*[![:space:]]}"}"
    [[ "$key" =~ ^[A-Z_][A-Z0-9_]*$ ]] || continue
    val="${val#"${val%%[![:space:]]*}"}"
    val="${val%"${val##*[![:space:]]}"}"
    if [[ ( "$val" == \"*\" && "$val" == *\" ) || ( "$val" == \'*\' && "$val" == *\' ) ]]; then
      val="${val:1:${#val}-2}"
    fi
    if [[ -z "${!key+x}" ]]; then
      export "${key}=${val}"
    fi
  done < "$file"
}

[[ -n "$ENV_FILE" ]] && load_env_file "$ENV_FILE"

PROJECT="${GOOGLE_CLOUD_PROJECT:-${GCP_PROJECT:-}}"
SERVICE="${SERVICE_NAME:-mcp-server}"
METRIC_PREFIX="${OBSERVABILITY_METRIC_PREFIX:-mcp_server}"
DRY_RUN=false

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env-file) shift 2 ;;
    --project) PROJECT="${2:?}"; shift 2 ;;
    --service) SERVICE="${2:?}"; shift 2 ;;
    --metric-prefix) METRIC_PREFIX="${2:?}"; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

if [[ "$DRY_RUN" == false ]]; then
  command -v gcloud >/dev/null || die "gcloud CLI is required"
fi
if [[ -z "$PROJECT" ]] && command -v gcloud >/dev/null 2>&1; then
  PROJECT="$(gcloud config get-value project 2>/dev/null || true)"
fi
if [[ -z "$PROJECT" || "$PROJECT" == "(unset)" ]]; then
  if [[ "$DRY_RUN" == true ]]; then
    PROJECT="example-project"
  else
    die "set --project or GOOGLE_CLOUD_PROJECT"
  fi
fi
[[ "$SERVICE" =~ ^[a-z0-9-]+$ ]] || die "invalid --service '${SERVICE}'"
[[ "$METRIC_PREFIX" =~ ^[a-z][a-z0-9_]*$ ]] || die "invalid --metric-prefix '${METRIC_PREFIX}'"

M_TOOLS="${METRIC_PREFIX}_mcp_tool_calls"
M_METHODS="${METRIC_PREFIX}_mcp_methods"
M_AUTH="${METRIC_PREFIX}_auth_events"
M_SECURITY="${METRIC_PREFIX}_security_events"
DASHBOARD_TITLE="Go MCP Server (${SERVICE})"

TMPDIR_OBS="$(mktemp -d)"
trap 'rm -rf "$TMPDIR_OBS"' EXIT

BASE_FILTER='resource.type=\"cloud_run_revision\" AND resource.labels.service_name=\"'"${SERVICE}"'\"'

cat > "${TMPDIR_OBS}/${M_TOOLS}.json" <<EOF
{
  "name": "${M_TOOLS}",
  "description": "Completed MCP tool calls from AddReceivingMiddleware (low-cardinality labels: tool, transport, ok).",
  "filter": "${BASE_FILTER} AND jsonPayload.event=\"mcp_request_completed\" AND jsonPayload.method=\"tools/call\"",
  "metricDescriptor": {
    "metricKind": "DELTA",
    "valueType": "INT64",
    "labels": [
      { "key": "tool", "valueType": "STRING", "description": "Registered MCP tool name" },
      { "key": "transport", "valueType": "STRING", "description": "MCP transport (streamable-http or sse)" },
      { "key": "ok", "valueType": "STRING", "description": "Tool execution succeeded (true or false)" }
    ]
  },
  "labelExtractors": {
    "tool": "EXTRACT(jsonPayload.tool)",
    "transport": "EXTRACT(jsonPayload.transport)",
    "ok": "EXTRACT(jsonPayload.ok)"
  }
}
EOF

cat > "${TMPDIR_OBS}/${M_METHODS}.json" <<EOF
{
  "name": "${M_METHODS}",
  "description": "All completed MCP JSON-RPC methods by method and transport.",
  "filter": "${BASE_FILTER} AND jsonPayload.event=\"mcp_request_completed\"",
  "metricDescriptor": {
    "metricKind": "DELTA",
    "valueType": "INT64",
    "labels": [
      { "key": "method", "valueType": "STRING", "description": "MCP JSON-RPC method" },
      { "key": "transport", "valueType": "STRING", "description": "MCP transport (streamable-http or sse)" }
    ]
  },
  "labelExtractors": {
    "method": "EXTRACT(jsonPayload.method)",
    "transport": "EXTRACT(jsonPayload.transport)"
  }
}
EOF

cat > "${TMPDIR_OBS}/${M_AUTH}.json" <<EOF
{
  "name": "${M_AUTH}",
  "description": "OAuth 2.1 lifecycle events (token_issued, auth_rejected, dcr_registered).",
  "filter": "${BASE_FILTER} AND jsonPayload.event=(\"token_issued\" OR \"auth_rejected\" OR \"dcr_registered\")",
  "metricDescriptor": {
    "metricKind": "DELTA",
    "valueType": "INT64",
    "labels": [
      { "key": "event", "valueType": "STRING", "description": "Auth event type" }
    ]
  },
  "labelExtractors": {
    "event": "EXTRACT(jsonPayload.event)"
  }
}
EOF

cat > "${TMPDIR_OBS}/${M_SECURITY}.json" <<EOF
{
  "name": "${M_SECURITY}",
  "description": "Guardrail and abuse rejection events (rate_limited, origin_rejected).",
  "filter": "${BASE_FILTER} AND jsonPayload.event=(\"rate_limited\" OR \"origin_rejected\")",
  "metricDescriptor": {
    "metricKind": "DELTA",
    "valueType": "INT64",
    "labels": [
      { "key": "event", "valueType": "STRING", "description": "Security guardrail event type" }
    ]
  },
  "labelExtractors": {
    "event": "EXTRACT(jsonPayload.event)"
  }
}
EOF

write_dashboard_json() {
  local out="$1" etag="${2:-}" etag_field=""
  if [[ -n "$etag" ]]; then
    etag_field="\"etag\": \"${etag}\","
  fi
  cat > "$out" <<EOF
{
  "displayName": "${DASHBOARD_TITLE}",
  ${etag_field}
  "mosaicLayout": {
    "columns": 12,
    "tiles": [
      {
        "xPos": 0, "yPos": 0, "width": 6, "height": 4,
        "widget": {
          "title": "Cloud Run Request Count (by status class)",
          "xyChart": {
            "dataSets": [{
              "plotType": "STACKED_BAR",
              "legendTemplate": "\${metric.labels.response_code_class}",
              "timeSeriesQuery": {
                "timeSeriesFilter": {
                  "filter": "metric.type=\"run.googleapis.com/request_count\" resource.type=\"cloud_run_revision\" resource.label.\"service_name\"=\"${SERVICE}\"",
                  "aggregation": {
                    "alignmentPeriod": "60s",
                    "perSeriesAligner": "ALIGN_RATE",
                    "crossSeriesReducer": "REDUCE_SUM",
                    "groupByFields": ["metric.label.response_code_class"]
                  }
                }
              }
            }],
            "yAxis": { "label": "req/s", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 6, "yPos": 0, "width": 6, "height": 4,
        "widget": {
          "title": "Cloud Run Request Latency (p50 / p95)",
          "xyChart": {
            "dataSets": [
              {
                "plotType": "LINE", "legendTemplate": "p50",
                "timeSeriesQuery": {
                  "timeSeriesFilter": {
                    "filter": "metric.type=\"run.googleapis.com/request_latencies\" resource.type=\"cloud_run_revision\" resource.label.\"service_name\"=\"${SERVICE}\"",
                    "aggregation": { "alignmentPeriod": "60s", "perSeriesAligner": "ALIGN_DELTA", "crossSeriesReducer": "REDUCE_PERCENTILE_50" }
                  }
                }
              },
              {
                "plotType": "LINE", "legendTemplate": "p95",
                "timeSeriesQuery": {
                  "timeSeriesFilter": {
                    "filter": "metric.type=\"run.googleapis.com/request_latencies\" resource.type=\"cloud_run_revision\" resource.label.\"service_name\"=\"${SERVICE}\"",
                    "aggregation": { "alignmentPeriod": "60s", "perSeriesAligner": "ALIGN_DELTA", "crossSeriesReducer": "REDUCE_PERCENTILE_95" }
                  }
                }
              }
            ],
            "yAxis": { "label": "ms", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 0, "yPos": 4, "width": 6, "height": 4,
        "widget": {
          "title": "Container Memory Utilization (p95)",
          "xyChart": {
            "dataSets": [{
              "plotType": "LINE", "legendTemplate": "memory p95",
              "timeSeriesQuery": {
                "timeSeriesFilter": {
                  "filter": "metric.type=\"run.googleapis.com/container/memory/utilizations\" resource.type=\"cloud_run_revision\" resource.label.\"service_name\"=\"${SERVICE}\"",
                  "aggregation": { "alignmentPeriod": "60s", "perSeriesAligner": "ALIGN_DELTA", "crossSeriesReducer": "REDUCE_PERCENTILE_95" }
                }
              }
            }],
            "yAxis": { "label": "ratio", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 6, "yPos": 4, "width": 6, "height": 4,
        "widget": {
          "title": "Container Instances & CPU Utilization",
          "xyChart": {
            "dataSets": [{
              "plotType": "STACKED_AREA", "legendTemplate": "\${metric.labels.state}",
              "timeSeriesQuery": {
                "timeSeriesFilter": {
                  "filter": "metric.type=\"run.googleapis.com/container/instance_count\" resource.type=\"cloud_run_revision\" resource.label.\"service_name\"=\"${SERVICE}\"",
                  "aggregation": {
                    "alignmentPeriod": "60s", "perSeriesAligner": "ALIGN_MAX", "crossSeriesReducer": "REDUCE_SUM",
                    "groupByFields": ["metric.label.state"]
                  }
                }
              }
            }],
            "yAxis": { "label": "instances", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 0, "yPos": 8, "width": 6, "height": 4,
        "widget": {
          "title": "MCP Tool Calls (by tool, transport, ok)",
          "xyChart": {
            "dataSets": [{
              "plotType": "STACKED_BAR", "legendTemplate": "\${metric.labels.tool} [\${metric.labels.transport}] ok=\${metric.labels.ok}",
              "timeSeriesQuery": {
                "timeSeriesFilter": {
                  "filter": "metric.type=\"logging.googleapis.com/user/${M_TOOLS}\" resource.type=\"cloud_run_revision\"",
                  "aggregation": {
                    "alignmentPeriod": "300s", "perSeriesAligner": "ALIGN_SUM", "crossSeriesReducer": "REDUCE_SUM",
                    "groupByFields": ["metric.label.tool", "metric.label.transport", "metric.label.ok"]
                  }
                }
              }
            }],
            "yAxis": { "label": "calls", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 6, "yPos": 8, "width": 6, "height": 4,
        "widget": {
          "title": "MCP Methods (by method & transport)",
          "xyChart": {
            "dataSets": [{
              "plotType": "STACKED_BAR", "legendTemplate": "\${metric.labels.method} [\${metric.labels.transport}]",
              "timeSeriesQuery": {
                "timeSeriesFilter": {
                  "filter": "metric.type=\"logging.googleapis.com/user/${M_METHODS}\" resource.type=\"cloud_run_revision\"",
                  "aggregation": {
                    "alignmentPeriod": "300s", "perSeriesAligner": "ALIGN_SUM", "crossSeriesReducer": "REDUCE_SUM",
                    "groupByFields": ["metric.label.method", "metric.label.transport"]
                  }
                }
              }
            }],
            "yAxis": { "label": "requests", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 0, "yPos": 12, "width": 6, "height": 4,
        "widget": {
          "title": "OAuth 2.1 Events (token_issued / auth_rejected / dcr_registered)",
          "xyChart": {
            "dataSets": [{
              "plotType": "STACKED_BAR", "legendTemplate": "\${metric.labels.event}",
              "timeSeriesQuery": {
                "timeSeriesFilter": {
                  "filter": "metric.type=\"logging.googleapis.com/user/${M_AUTH}\" resource.type=\"cloud_run_revision\"",
                  "aggregation": {
                    "alignmentPeriod": "300s", "perSeriesAligner": "ALIGN_SUM", "crossSeriesReducer": "REDUCE_SUM",
                    "groupByFields": ["metric.label.event"]
                  }
                }
              }
            }],
            "yAxis": { "label": "events", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 6, "yPos": 12, "width": 6, "height": 4,
        "widget": {
          "title": "Security Guardrail Events (rate_limited / origin_rejected)",
          "xyChart": {
            "dataSets": [{
              "plotType": "STACKED_BAR", "legendTemplate": "\${metric.labels.event}",
              "timeSeriesQuery": {
                "timeSeriesFilter": {
                  "filter": "metric.type=\"logging.googleapis.com/user/${M_SECURITY}\" resource.type=\"cloud_run_revision\"",
                  "aggregation": {
                    "alignmentPeriod": "300s", "perSeriesAligner": "ALIGN_SUM", "crossSeriesReducer": "REDUCE_SUM",
                    "groupByFields": ["metric.label.event"]
                  }
                }
              }
            }],
            "yAxis": { "label": "events", "scale": "LINEAR" }
          }
        }
      },
      {
        "xPos": 0, "yPos": 16, "width": 6, "height": 5,
        "widget": {
          "title": "Recent MCP Calls (sub, client_id, tool, duration_ms)",
          "logsPanel": {
            "resourceNames": ["projects/${PROJECT}"],
            "filter": "${BASE_FILTER} AND jsonPayload.event=\"mcp_request_completed\""
          }
        }
      },
      {
        "xPos": 6, "yPos": 16, "width": 6, "height": 5,
        "widget": {
          "title": "Warnings & Rejections (severity >= WARNING)",
          "logsPanel": {
            "resourceNames": ["projects/${PROJECT}"],
            "filter": "${BASE_FILTER} AND severity>=WARNING"
          }
        }
      }
    ]
  }
}
EOF
}

DASH_FILE="${TMPDIR_OBS}/dashboard.json"
write_dashboard_json "$DASH_FILE" ""

if command -v python3 >/dev/null 2>&1; then
  for f in "${TMPDIR_OBS}/${M_TOOLS}.json" "${TMPDIR_OBS}/${M_METHODS}.json" "${TMPDIR_OBS}/${M_AUTH}.json" "${TMPDIR_OBS}/${M_SECURITY}.json" "$DASH_FILE"; do
    python3 -m json.tool "$f" >/dev/null || die "generated invalid JSON: $f"
  done
fi

cat <<PLAN
Go MCP Server Cloud Observability plan
  Config file   : ${ENV_FILE:-none}
  Project       : ${PROJECT}
  Service       : ${SERVICE}
  Metrics (4)   : ${M_TOOLS}, ${M_METHODS}, ${M_AUTH}, ${M_SECURITY}
  Dashboard     : ${DASHBOARD_TITLE}
PLAN

if [[ "$DRY_RUN" == true ]]; then
  echo
  echo "Dry run complete (JSON validated; no GCP resources modified)."
  exit 0
fi

upsert_metric() {
  local name="$1" file="$2"
  if gcloud logging metrics describe "$name" --project="$PROJECT" >/dev/null 2>&1; then
    echo "Updating log-based metric ${name}..."
    gcloud logging metrics update "$name" --project="$PROJECT" --config-from-file="$file" >/dev/null
  else
    echo "Creating log-based metric ${name}..."
    gcloud logging metrics create "$name" --project="$PROJECT" --config-from-file="$file" >/dev/null
  fi
}

upsert_metric "$M_TOOLS" "${TMPDIR_OBS}/${M_TOOLS}.json"
upsert_metric "$M_METHODS" "${TMPDIR_OBS}/${M_METHODS}.json"
upsert_metric "$M_AUTH" "${TMPDIR_OBS}/${M_AUTH}.json"
upsert_metric "$M_SECURITY" "${TMPDIR_OBS}/${M_SECURITY}.json"

EXISTING_DASH="$(gcloud monitoring dashboards list \
  --project="$PROJECT" \
  --filter="displayName=\"${DASHBOARD_TITLE}\"" \
  --format='value(name)' | head -n 1 || true)"

if [[ -n "$EXISTING_DASH" ]]; then
  ETAG="$(gcloud monitoring dashboards describe "$EXISTING_DASH" --project="$PROJECT" --format='value(etag)')"
  write_dashboard_json "$DASH_FILE" "$ETAG"
  echo "Updating dashboard ${EXISTING_DASH}..."
  gcloud monitoring dashboards update "$EXISTING_DASH" --project="$PROJECT" --config-from-file="$DASH_FILE" >/dev/null
  DASH_NAME="$EXISTING_DASH"
else
  echo "Creating dashboard '${DASHBOARD_TITLE}'..."
  DASH_NAME="$(gcloud monitoring dashboards create --project="$PROJECT" --config-from-file="$DASH_FILE" --format='value(name)')"
fi

DASH_ID="${DASH_NAME##*/}"
echo
echo "Observability ready."
echo "Dashboard URL: https://console.cloud.google.com/monitoring/dashboards/builder/${DASH_ID}?project=${PROJECT}"
