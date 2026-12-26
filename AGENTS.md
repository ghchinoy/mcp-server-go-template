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
   * **Present-Tense Primary Docs:** Keep `README.md`, `site/` Starlight guides, and `docs/ARCHITECTURE.md` focused exclusively on current best practices. Do not litigate superseded SDK behaviors or historical migrations in primary user docs; record version history and upgrade narratives in `CHANGELOG.md`, `docs/adr/`, or companion articles.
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
   * Run Go vet, race tests, and vulnerability scan: `go vet ./... && go test -race -v ./... && govulncheck ./...`
   * Run Astro Starlight build: `cd site && npm run build`

---

## 🔄 Stitch Loop Triage & Remediation Policy

Both `mcp-server-go-template` (`Go MCP Server Template` workspace) and `github.com/ghchinoy/mcpkit` (`MCP Kit` workspace) are monitored by Stitch Loop.

1. **Verify Against Live Code First:** Inspect every active Stitch Loop insight directly against current `main` before acting. Dismiss insights that are already fixed in recent releases, superseded by `mcpkit`, or intentional starter-template trade-offs (such as local-dev defaults guarded by `K_SERVICE != ""`).
2. **Prefer Local Fixes for Shared Invariants:** Remediate verified security and hot-path findings locally when they affect architectural invariants (dependency ceiling, `mcpkit` package boundaries, production fail-closed guardrails, Go readability standards). Delegate isolated, non-conflicting hygiene work (such as standalone workflow YAML) to Stitch Loop PRs only at the maintainer's discretion.
3. **Fix Upstream in `mcpkit` First:** When a finding originates in shared transport, SSRF, rate-limiting, telemetry, or skills plumbing, fix and release it in `github.com/ghchinoy/mcpkit`, bump `go.mod` in `mcp-server-go-template`, and dismiss the corresponding insights across both workspaces.

---

## 🤝 Upstream Community Stewardship (`modelcontextprotocol/go-sdk`)

This repository and `mcpkit` build directly on [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) and the MCP specification. Participate as a respectful, high-signal upstream community member:

1. **Track Upstream Releases & SEPs:** Review `go-sdk` releases, `main` commits, and active SEPs to retire local wrappers whenever first-party SDK primitives mature (such as `extensions/skills` or `ServerRequest.ProtocolVersion()`).
2. **Respect the Spec-First Boundary:** Propose upstream changes only for core protocol bugs, security gaps in spec packages (`mcp`, `oauthex`, `auth`), or missing extensibility seams that prevent ecosystem libraries from composing cleanly. Keep opinionated operational helpers (filesystem/YAML skill loaders, full SSRF HTTP transports, per-tool `RequireScope` policy wrappers, Cloud Logging telemetry) in `mcpkit`.
3. **Verify on Release and `main` Before Reporting:** Confirm every bug or gap against both the latest tagged release and `main`, search existing issues to prevent duplicates, and read upstream `CONTRIBUTING.md` and issue/PR templates first.
4. **Issue First, Paced & Human in the Loop:** Never file upstream issues or open upstream PRs autonomously. Stagger enhancement proposals while an open issue awaits triage to respect small maintainer bandwidth. Draft concise, production-grounded issue reports (including exact `file:line` references, a minimal reproducer, a one-line AI assistance disclosure, and an explicit offer to submit a PR if you intend to implement it) for human review and submission via upstream issue forms.
5. **Wait for Maintainer Triage Before Opening PRs:** Do not open unsolicited fork PRs against `modelcontextprotocol/go-sdk` (their `require-linked-issue.yml` intake gate auto-closes PRs lacking an assigned or `help wanted` issue). Treat an issue as green-lit only after a repository maintainer confirms the approach and assigns the issue or adds `help wanted` (external contributor comments do not authorize a PR). Fork and submit a single-commit Go-style PR (`pkg: lowercase verb phrase`, linking `Fixes #N`).
