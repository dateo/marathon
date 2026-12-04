# Agent links in stackctl's terminal Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** stackctl's embedded agent terminal draws agent URLs and absolute paths as OSC 8 hyperlinks to the broker's forwarded ports and file viewer.

**Architecture:** A pure link finder (`tui/agentlinks.go`) mirrors the web UI's rules and the agents-config port formula. `termPane.renderLine` draws the row from midterm's cells itself and wraps link spans in OSC 8. The model hands the pane the link settings from `.env`.

**Tech Stack:** Go (bubbletea, midterm v0.2.5), Python unittest for the cross-check.

**Spec:** `notes/superpowers/specs/2026-12-03-tui-agent-links-design.md`

## Global Constraints

- OSC 8 form: `ESC ]8;;<url> ESC \` before the span, `ESC ]8;; ESC \` after it.
- Host port: `claude-N` → `AGENT_PORT_BASE + 10·(N-1) + k`; `claude-local-N` → `AGENT_PORT_BASE + 500 + 10·(N-1) + k`; container port `3000 + k`; `k < AGENT_PORTS`; defaults 5 / 8800; `AGENT_PORTS=0` = no ports.
- Viewer URL: `<BROKER_PUBLIC_URL>/view.html?agent=<agent>&path=<url-escaped path>` plus `#L<line>` when a line is given.
- Empty `BROKER_PUBLIC_URL`: no links at all.
- Path rules: start-of-line/whitespace/`('"` before `/`; a space ends it; trailing `.,;:)]}'"` excluded; `:` only kept when followed by digits (`:12`, `:12:3`); not inside a URL.
- Commits: plain `git commit`, conventional subjects, no attribution lines; subagents stage only.

## Review Focus

- A line with wide characters (CJK, emoji) before a link: the span columns must match midterm's cells. (Task 1 test `TestFindLinksAfterWideRune`.)
- A link at the very end of the row and a row that is all link: OSC 8 closed before the row's reset. (Task 2 test `TestRenderLinkedClosesAtRowEnd`.)
- `BROKER_PUBLIC_URL` with a trailing slash or a path: links built without `//`. (Task 1 test `TestLinkBaseTrailingSlash`.)
- Rendering must never panic or lose the existing fallback (`renderLine` recover). (Task 2.)

---

### Task 1: Link finder

**Files:**
- Create: `tui/agentlinks.go`, `tui/agentlinks_test.go`

**Interfaces:**
- Produces: `type linkConfig struct{ Base string; Ports map[string]map[int]int }` (agent → container port → host port); `linkConfigFromEnv(env *EnvFile) linkConfig`; `agentPortMap(agents, local, count, base int) map[string]map[int]int`; `type linkSpan struct{ Start, End int; URL string }` (cell columns, End exclusive); `findLinks(cfg linkConfig, agent string, row []rune) []linkSpan`.

- [ ] **Step 1: Write the failing tests** in `agentlinks_test.go`:
  - `TestAgentPortMap`: `agentPortMap(2, 1, 5, 8800)` has `claude-2[3004]==8814`, `claude-local-1[3000]==9300`; `count 0` → empty.
  - `TestFindLinksURL`: base `http://10.0.0.4:8791`, `claude-1` 3001→8801: row `see http://localhost:3001/a?b#c.` → one span covering exactly the URL (not the `.`), URL `http://10.0.0.4:8801/a?b#c`; same for `127.0.0.1`, `0.0.0.0`, `[::1]`, `claude-1`; `http://localhost:5173/` → none; `https://example.com/` → none.
  - `TestFindLinksPath`: `wrote /home/u/src/repos/app/main.go:42:7.` → URL `http://10.0.0.4:8791/view.html?agent=claude-1&path=%2Fhome%2Fu%2Fsrc%2Frepos%2Fapp%2Fmain.go#L42`, span excludes `.`; `(/tmp/out.html)` excludes `)`; `a/b` none; `http://x/y/z` yields only the URL rule's result (none here).
  - `TestFindLinksAfterWideRune`: `日本 /tmp/a` — span Start is the cell column (midterm stores a wide rune in one cell followed by a filler cell? check midterm's behaviour and assert the column it uses).
  - `TestLinkBaseTrailingSlash`: base `http://h:8791/` → `http://h:8791/view.html?…`.
  - `TestNoBaseNoLinks`: empty base → nil for every row.
- [ ] **Step 2: Run** `cd tui && go test -run 'AgentPortMap|FindLinks|LinkBase|NoBase' ./...` — FAIL.
- [ ] **Step 3: Implement** in `agentlinks.go`; `linkConfigFromEnv` reads `BROKER_PUBLIC_URL`, `AGENT_PORTS`, `AGENT_PORT_BASE`, `AGENT_COUNT`, `LOCAL_AGENT_COUNT` (bad numbers → defaults; `AGENT_PORTS` > 10 → no ports).
- [ ] **Step 4: Cross-check test:** the Go test `TestAgentPortMapMatchesPython` runs `python3 -c` importing `scripts/agents-config.py` `port_map(3, 2, 5, 8800)` and compares to `agentPortMap(3, 2, 5, 8800)`; skip when `python3` is missing.
- [ ] **Step 5: Run** `cd tui && go test ./...` (known stale-/tmp failure aside) — new tests pass.
- [ ] **Step 6: Stage** (spec and plan too); controller commits `feat(stackctl): find agent links like the web terminal`.

### Task 2: OSC 8 in the embedded terminal, docs

**Files:**
- Modify: `tui/term.go` (`termPane` gets `links linkConfig`; `renderLine` draws linked rows), `tui/termview.go` (`openTerm` passes `linkConfigFromEnv(m.env)` — check how `m.env` is loaded and refreshed)
- Test: `tui/term_test.go` or a new `tui/termlinks_test.go`
- Modify: `docs/how-to/open-agent-links-and-ports.md` (section "In stackctl"), `docs/log.md` (2026-12-03 entry)

**Interfaces:**
- Consumes: Task 1 `findLinks`, `linkConfigFromEnv`.
- Produces: `renderLinked(content []rune, format []midterm.Format, spans []linkSpan) string` — the row as midterm's `Line.Display` renders it, with OSC 8 open/close around each span.

- [ ] **Step 1: Write the failing tests:**
  - `TestRenderLinkedWrapsSpan`: content `go http://localhost:3000/ now`, one span → output contains `\x1b]8;;http://10.0.0.4:8800/\x1b\\http://localhost:3000/\x1b]8;;\x1b\\`, and `ansi.Strip` of the output equals the plain row.
  - `TestRenderLinkedClosesAtRowEnd`: span reaching the last column → output ends with the close sequence before any trailing reset.
  - `TestRenderLinkedNoSpans`: equals midterm's own `Line{Content, Format}.Display()`.
  - `TestPaneRendersLinks`: a `termPane` with a midterm terminal fed `echo`-style bytes containing a local URL and `links` set → `View()` contains the OSC 8 URL; with empty `Base` → no `]8;;`.
- [ ] **Step 2: Run** `cd tui && go test -run 'RenderLinked|PaneRendersLinks' ./...` — FAIL.
- [ ] **Step 3: Implement**; keep the `recover` fallback in `renderLine`; width math must stay right (lipgloss/ansi treat OSC 8 as zero width — assert in a test that `ansi.StringWidth` of a linked row equals the row's width).
- [ ] **Step 4: Docs:** how-to section "In stackctl": Cmd+click in iTerm2 (Option+Cmd+click while stackctl's mouse mode is on), needs `BROKER_PUBLIC_URL`, the web UI login in the browser, not in `make agent-N`, wrapped URLs not linked; log entry.
- [ ] **Step 5: Run** `cd tui && go test ./...`, `python3 -m unittest tests.test_stack` — pass (known stale-/tmp failure aside).
- [ ] **Step 6: Stage**; controller commits `feat(stackctl): agent links open in the browser from the embedded terminal`.
