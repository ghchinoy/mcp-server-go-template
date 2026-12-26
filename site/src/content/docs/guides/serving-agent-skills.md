---
title: Serving Agent Skills over MCP (SEP-2640)
description: Embedding and serving Agent Skills over io.modelcontextprotocol/skills using github.com/ghchinoy/mcpkit/skills.
sidebar:
  order: 6
---

## Prompts vs. SEP-2640 Agent Skills

Use **MCP Prompts** (`server.AddPrompt`) for short, user-triggered slash commands with typed arguments and autocompletion (such as `guided-lookup(word)`). Use the **MCP Skills Extension (SEP-2640, `io.modelcontextprotocol/skills`)** for multi-step agent playbooks, domain style guides, and multi-file bundles (`SKILL.md` plus `references/` and `scripts/`):

* **Progressive disclosure:** Hosts call `skills/list` to index lightweight YAML frontmatter and resource manifests, then lazy-load `SKILL.md` and companion files via `resources/read` only when needed.
* **Supporting files & directory browsing:** Every file under a skill directory is addressable at `skill://<name>/<path>`, with optional directory listing via `resources/directory/read`.
* **Content-bound integrity:** Every file entry carries its exact byte `size` and `sha256:<hex>` digest so hosts verify content before activating a skill.

---

## 1. Directory Layout (`runtime_skills/`)

Place runtime skills served over MCP inside `runtime_skills/` (separate from the repository's build-time `skills/mcp-go-scaffolder/` developer skill):

```text
runtime_skills/
└── dictionary-analyst/
    ├── SKILL.md
    └── references/
        └── query-guide.md
```

Each `SKILL.md` starts with lean [agentskills.io](https://agentskills.io/specification) YAML frontmatter whose `name` matches its directory name and carries a concise `description`.

---

## 2. Wiring `mcpkit/skills` in `mcp.go`

Embed `runtime_skills` once, advertise the extension on `mcp.ServerCapabilities`, and register handlers via [`github.com/ghchinoy/mcpkit/skills`](https://github.com/ghchinoy/mcpkit):

```go
//go:embed runtime_skills
var runtimeSkillsFS embed.FS

skillOpts := &skills.Options{
    Root:          "runtime_skills",
    DirectoryRead: true,
    CacheTTLMs:    300_000,
    CacheScope:    "public",
}
caps := &mcp.ServerCapabilities{}
skills.ApplyCapabilities(caps, skillOpts)

server := mcp.NewServer(impl, &mcp.ServerOptions{
    Capabilities: caps,
    SetCacheable: setCacheablePolicy,
})

reg, err := skills.Register(server, runtimeSkillsFS, skillOpts)
```

At startup, `skills.Load` rejects symbolic links and non-regular files, enforces SEP-2640 per-skill limits (`512` files and `16 MiB`) before reading file contents into memory, parses YAML frontmatter verbatim via `go.yaml.in/yaml/v3`, precomputes UTF-8 text and `sha256:` digests, and registers `skills/list`, `skills/get`, `resources/directory/read`, and `skill://` `resources/read` handlers.

In `setCacheablePolicy`, mark `skills.IsSkillResourceURI(params.URI)` as `public` with your static TTL and preserve positive `cacheable.TTLMs` values in the `default:` branch so extension TTLs are not overwritten.

---

## 3. Reusing One Embedded Source of Truth

`Registry.SkillContent(name)` returns the raw bytes of any loaded `SKILL.md`. Servers that also support legacy MCP `prompts/get` wrappers or A2A agent instructions can read directly from `reg.SkillContent(name)` instead of maintaining duplicate embeds.

---

## 4. Container Ignore Hygiene

If `.dockerignore` or `.gcloudignore` excludes `*.md`, add an explicit negation rule right after `*.md` so Cloud Build and Docker retain your embedded skill files:

```text
*.md
!runtime_skills/**
```

---

## Further Reading

* [Converting from MCP Prompts to MCP Skills with mcpkit](https://ghc.wtf/writing/converting-mcp-prompts-to-mcp-skills-with-mcpkit/): End-to-end migration walkthrough, gotchas, and measured `skills/list` payload savings on `eldamo-server`.
