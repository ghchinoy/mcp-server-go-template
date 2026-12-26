---
title: Packaging as an Agent Plugin (v1.0.0)
description: Packaging your Go MCP server and skills as an Agent Plugin conforming to agent-plugins.org.
sidebar:
  order: 9
---

Package your Go MCP server as an **[Agent Plugin](https://agent-plugins.org)** so assistants (Cursor, OpenCode, Claude Code, Antigravity) can discover the remote MCP server (`mcp.json`) alongside companion Agent Skills (`skills/`) in a single bundle.

---

## 1. Package Structure

Keep build-time or plugin-distributed skills in `skills/` and runtime MCP SEP-2640 skills embedded in `runtime_skills/`:

```text
my-mcp-plugin/
├── plugin.json               # Plugin root manifest (name, version, metadata)
├── mcp.json                  # MCP server connection definitions
├── skills/                   # Agent Plugin distributed skills
│   └── domain-analysis/
│       ├── SKILL.md
│       └── references/
│           └── playbook.md
├── runtime_skills/           # Embedded skills served over MCP SEP-2640
├── LICENSE
└── README.md
```

---

## 2. Manifest Configuration (`plugin.json`)

Create `plugin.json` at the root targeting the canonical **v1.0.0** schema:

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "my-mcp-plugin",
  "version": "1.0.0",
  "description": "Production Go MCP tools and workflow skills",
  "author": {
    "name": "Your Name",
    "url": "https://github.com/username"
  },
  "repository": "https://github.com/username/my-mcp-plugin",
  "license": "Apache-2.0",
  "keywords": ["mcp", "go", "ai-agents"]
}
```

---

## 3. Server Configuration (`mcp.json`)

Declare your remote Streamable HTTP endpoint in `mcp.json`:

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json",
  "mcpServers": {
    "remote-service": {
      "type": "streamable-http",
      "url": "https://your-server.run.app/mcp"
    }
  }
}
```

---

## 4. Authoring Accompanying Skills

Add `SKILL.md` workflow documents explaining how and when to orchestrate your tools. To serve those exact same skills directly from your Go binary to any SEP-2640 MCP host, see the [Serving Agent Skills over MCP (SEP-2640)](/mcp-server-go-template/guides/serving-agent-skills/) guide.

For advanced multi-plugin authoring and marketplace manifest generation, refer to the [agent-plugin-authoring toolchain](https://github.com/ghchinoy/agent-skills/tree/main/plugins/agent-plugin-authoring).
