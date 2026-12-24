---
title: Google Cloud Run Deployment
description: Deploying a minimal non-root multi-stage Go container with session affinity to Google Cloud Run.
---

## 1. Multi-Stage Non-Root Dockerfile

The included `Dockerfile` compiles a static Go 1.27 binary and runs it as a non-root user (`appuser`) inside `alpine:3.21`:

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

## 2. Deploying via `gcloud`

Set `JWT_SIGNING_KEY` (32+ random bytes) and `PUBLIC_BASE_URL` (your canonical Cloud Run HTTPS origin) in your service environment variables, then deploy:

```bash
export GCP_PROJECT="your-project-id"

gcloud run deploy mcp-server \
    --source . \
    --project $GCP_PROJECT \
    --region us-central1 \
    --allow-unauthenticated \
    --port 8080 \
    --memory 256Mi \
    --cpu 1 \
    --session-affinity
```

### Why `--session-affinity`?
Streamable HTTP requests at `/mcp` are stateless and execute on any replica. Keeping `--session-affinity` ensures legacy clients using long-lived SSE connections on `/sse` route subsequent messages to the same container instance.
