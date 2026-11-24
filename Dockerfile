# Multi-stage Dockerfile for high-performance, minimal Go MCP Server
FROM golang:1.26-alpine AS builder

WORKDIR /app

# Cache dependencies
COPY go.mod go.sum ./
RUN go mod download

# Build static binary
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /mcp-server .

# Production minimal runtime
FROM alpine:3.21

RUN apk --no-cache upgrade && apk --no-cache add ca-certificates

WORKDIR /

COPY --from=builder /mcp-server /mcp-server

EXPOSE 8080

ENV PORT=8080

ENTRYPOINT ["/mcp-server"]
