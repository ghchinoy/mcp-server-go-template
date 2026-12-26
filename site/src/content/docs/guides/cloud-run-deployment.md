---
title: Google Cloud Run Deployment
description: Deploying a non-root Go container with fail-closed security config, trusted proxy hops, and Cloud Monitoring to Google Cloud Run.
sidebar:
  order: 8
---

## 1. Multi-Stage Non-Root Dockerfile

The included `Dockerfile` compiles a static Go 1.27 binary (with embedded `runtime_skills/`) and runs it as a non-root user (`appuser`, UID `10001`) inside `alpine:3.21`:

```dockerfile
FROM golang:1.27-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /mcp-server .

FROM alpine:3.21
RUN apk --no-cache upgrade && apk --no-cache add ca-certificates \
    && adduser -D -H -u 10001 appuser
COPY --from=builder /mcp-server /mcp-server
USER appuser
EXPOSE 8080
ENV PORT=8080
ENTRYPOINT ["/mcp-server"]
```

Both `.dockerignore` and `.gcloudignore` include `!runtime_skills/**` after `*.md` so embedded SEP-2640 skills are present at compile time.

## 2. Production Environment Variables

Cloud Run sets `K_SERVICE` automatically, which activates Cloud Logging JSON output and fail-closed production checks:

* **`JWT_SIGNING_KEY` (required, 32+ random bytes):** Mount from Secret Manager. Startup exits immediately if missing or shorter than 32 bytes when `K_SERVICE` is set.
* **`PUBLIC_BASE_URL` (recommended):** Canonical HTTPS origin (for example `https://mcp.example.com`) for RFC 9728, RFC 8414, and RFC 8707 metadata.
* **`TRUSTED_PROXY_HOPS=1`:** Extracts the rightmost Google Front End client IP from `X-Forwarded-For` for rate limiting and audit logs.
* **`CLOUD_TRACE_PROJECT` (or `GOOGLE_CLOUD_PROJECT`):** Links `X-Cloud-Trace-Context` to `logging.googleapis.com/trace`.

> **Identity Provider Note:** When `K_SERVICE` is set, `/authorize` returns `501 Not Implemented` by default so demo auto-approval cannot issue tokens in production. Integrate your identity provider and consent UI (or pass `ALLOW_DEMO_AUTHORIZE=true` only in isolated sandboxes).

## 3. Deploying via `gcloud`

```bash
export GCP_PROJECT="your-project-id"

gcloud run deploy mcp-server \
    --source . \
    --project "$GCP_PROJECT" \
    --region us-central1 \
    --allow-unauthenticated \
    --port 8080 \
    --memory 256Mi \
    --cpu 1 \
    --session-affinity \
    --set-env-vars "TRUSTED_PROXY_HOPS=1,CLOUD_TRACE_PROJECT=$GCP_PROJECT,PUBLIC_BASE_URL=https://mcp.example.com" \
    --set-secrets "JWT_SIGNING_KEY=mcp-jwt-signing-key:latest"
```

### Why `--session-affinity`?
Streamable HTTP requests at `/mcp` are stateless and execute on any replica. Keeping `--session-affinity` ensures legacy SSE clients connected to `/sse` route follow-up `POST ?sessionId=` callbacks to the same container instance.

## 4. Provision Cloud Monitoring

After deploying, run `./scripts/observability.sh --project "$GCP_PROJECT" --service mcp-server` to create the 4 low-cardinality Cloud Logging metrics and 3-row Cloud Monitoring dashboard.
