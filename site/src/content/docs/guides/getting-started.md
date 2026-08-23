---
title: Quickstart Guide
description: Clone, build, run, and test your Go MCP server in minutes.
---

## Prerequisites

* **Go 1.25 or higher** installed.
* **Git** installed.

## 1. Clone the Template

```bash
git clone https://github.com/ghchinoy/mcp-server-go-template.git
cd mcp-server-go-template
```

## 2. Run the Server Locally

```bash
go run .
```

The server starts immediately on port `8080`:
* **MCP Ingress Endpoint:** `http://localhost:8080/sse`
* **OAuth AS Discovery:** `http://localhost:8080/.well-known/oauth-authorization-server`
* **Protected Resource Metadata:** `http://localhost:8080/.well-known/oauth-protected-resource`
* **Health Liveness Check:** `http://localhost:8080/healthz`

## 3. Generate a Testing Bearer Token

Generate a 24-hour signed JWT for local tool execution:

```bash
make token UID=developer@example.com
```

## 4. Run the Integration Tests

```bash
make test
```

All client-server integration tests run using Go's standard `httptest.NewServer` and `mcp.NewClient`.
