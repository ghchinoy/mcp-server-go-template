# Lexicon Query Guide

## Preferred Tool and Resource Order

- Start with `dictionary_lookup` when the exact slug is unknown or when searching by part of speech or category.
- Prefer direct `resources/read` on `lexicon://word/{word}` when the exact slug is known; responses carry a 5-minute public cache hint (`ttlMs: 300000`).
- Use `completion/complete` on `lexicon://word/{word}` to expand partial prefixes before prompting the user for clarification.

## Response Formatting

- Quote the canonical term and part of speech first.
- Include the category label and concise definition.
- Note when no entry matches instead of inventing definitions.
