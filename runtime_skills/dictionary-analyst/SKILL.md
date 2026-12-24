---
name: dictionary-analyst
description: Research vocabulary terms, inspect structured lexicon entries, and compose etymological summaries using the server's dictionary_lookup tool and lexicon://word/{word} resource template.
license: Apache-2.0
metadata:
  version: "1.0.0"
---

# Dictionary Analyst

Use this workflow when answering vocabulary questions against the MCP server's lexicon dataset.

## Steps

1. Run `dictionary_lookup` with the user's keyword or category filter to discover matching slugs and parts of speech.
2. Read the canonical structured record via `resources/read` on `lexicon://word/{word}` for full definition metadata.
3. Follow the formatting and citation rules in `references/query-guide.md` when presenting multi-word comparisons.
