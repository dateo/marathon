---
name: cross-repo-impact
description: Assess cross-repository dependencies and impact before potentially breaking changes. Consult CGC and Graphify MCPs when available.
---

# Cross-repository impact review

1. Clarify the symbol, API, event, data type, contract or module being changed.
2. Query `cgc-mcp` for declarations, references, imports and call chains across repositories. If `graphify-mcp` has complementary facts, consult it too. Do not guess tool names; inspect available MCP tools.
3. Check actual source of each high-impact dependent and locate compatibility tests.
4. Classify consumers as direct, transitive, and uncertain; cite repository paths, symbols and call sites.
5. Propose a migration sequence, compatibility strategy and smoke tests. Do not alter unrelated repositories without confirmation.
6. If a graph service is missing or stale, state the limitation; supplement with git/ripgrep without implying coverage is complete.
