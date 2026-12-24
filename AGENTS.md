# Agent Instructions & Repository Guidelines

This document establishes operational instructions, editorial quality standards, and contribution policies for working on **`mcp-server-go-template`**.

---

## 🚫 Contribution Policy

* **No Pull Requests:** We do not accept pull requests on this template repository. This policy keeps the template minimal, unencumbered, and easily cloneable without architectural drift.
* **Issues are Welcomed:** We love issues! Please report bugs, client compatibility quirks (Cursor, Claude, OpenCode, Spark), or RFC feature requests at [github.com/ghchinoy/mcp-server-go-template/issues](https://github.com/ghchinoy/mcp-server-go-template/issues).

---

## ✍️ Editorial Quality & Writing Standards

All documentation, READMEs, guides, and Agent Skills in this repository are audited against the **`technical-post-editorial`** rules from [agent-skills](https://github.com/ghchinoy/agent-skills) and validated using [docstats](https://github.com/ghchinoy/docstats).

### The Two-Axis Scorecard Floor
Before committing documentation changes, verify that the text satisfies:

1. **Axis A — Readability & Audience Fit:**
   * **Target Audience:** Systems, Platform, and Backend Engineers.
   * **Target Reading Level:** Grade 12.0 to 15.0 (Dense Engineering Guide).
2. **Axis B — House-Style Conformity (Score Floor: $\ge 9.0 / 10.0$):**
   * **No Prose Em Dashes:** Do not use `—` in body prose. Use colons, commas, periods, or parentheticals.
   * **No Non-Technical Filler Adverbs:** Prohibit intensifiers, hedges, and conversational softeners. Technical adverbs (`statelessly`, `atomically`, `recursively`, `cryptographically`, `synchronously`) are permitted.
   * **No Conversational Openers:** State observations directly without introductory preamble phrases.
   * **Direct Framing:** State solutions directly rather than setting up contrast frames.
   * **Active Voice & Named Actors:** Ensure statements identify the specific actor or system performing the action.
   * **Full Rule Definitions:** See [`technical-post-editorial`](https://github.com/ghchinoy/agent-skills/tree/main/plugins/repo-authoring/skills/technical-post-editorial) for detailed rubric definitions.

### Running docstats Locally
If you have [docstats](https://github.com/ghchinoy/docstats) available:
```bash
uv run python -c "
from metrics import _sync_analyze_document
with open('README.md') as f:
    r = _sync_analyze_document(f.read(), 'README.md')
    print('Readability Grade:', r.readability.text_standard)
    print('AI Tell Score:', r.ai_patterns.ai_tell_score)
"
```

---

## ⚙️ Engineering Invariants

1. **Stateless Serverless Mode:** Keep `Stateless: true` enabled via `github.com/ghchinoy/mcpkit/transport` (`transport.NewMultiplexer`). Do not introduce stateful in-memory session dependencies into the Streamable HTTP POST handler.
2. **Zero-Trust SSRF Defense:** Outbound client metadata resolution requests must pass through `netsec.SafeHTTPClient()` (from `github.com/ghchinoy/mcpkit/netsec`) to block private and loopback IP connections.
3. **Dual-Emit Outputs:** Tool handlers should return human-readable Markdown text (`Content`) and typed structs (`StructuredContent`).
4. **Verification Gates:**
   * Run Go test suite: `go test -v ./...`
   * Run Astro Starlight build: `cd site && npm run build`
