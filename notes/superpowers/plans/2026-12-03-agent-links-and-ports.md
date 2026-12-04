# Agent links and ports Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every agent gets forwarded ports behind the web UI's access check, and the web terminal turns agent URLs and absolute file paths into links that open in the browser.

**Architecture:** `scripts/agents-config.py` derives a port map from `.env` and writes it, with the published range, into `compose.agents.yaml`. The session broker runs one reverse-proxy listener per forwarded port and serves files it gets from the host worker (`stackctl serve`), which reads mounted files on the host and other files through `docker compose exec`. The web terminal rewrites links; a new viewer page shows files.

**Tech Stack:** Python 3 (agents-config, unittest), Go stdlib + `github.com/coder/websocket` (broker, tui), React 19 + xterm.js 6 + Vite + Vitest (web UI).

**Spec:** `notes/superpowers/specs/2026-12-03-agent-links-and-ports-design.md`

## Global Constraints

- `.env` keys: `AGENT_PORTS` (default `5`, `0` = off, max `10`), `AGENT_PORT_BASE` (default `8800`), `BROKER_PUBLIC_URL` (default empty).
- Container ports in every agent: `3000 … 3000+AGENT_PORTS-1`.
- Host port of `claude-N` port `k`: `AGENT_PORT_BASE + 10·(N-1) + k`; of `claude-local-N`: `AGENT_PORT_BASE + 500 + 10·(N-1) + k`.
- Broker env `AGENT_PORT_MAP`, format `claude-1:3000=8800,claude-1:3001=8801,…` (comma-separated `<agent>:<container port>=<host port>`).
- Agent env `STACK_PORTS` = `3000 3001 3002 3003 3004` (space-separated); `STACK_PORT_URLS` = `3000=<BROKER_PUBLIC_URL host>:8800 …` (space-separated `<port>=<url>`; empty when `BROKER_PUBLIC_URL` is empty).
- Published ports bind `${BROKER_BIND:-127.0.0.1}`, the web UI's interface.
- The proxy forwards neither the `stack_inbox` session cookie nor `stack_inbox_oidc`, and drops `Set-Cookie` lines naming them.
- File size cap: 5 MB (5·1024·1024 bytes). Worker answer timeout: 15 s.
- HTML grant: broker-signed (`b.sign("file-grant", …)`), valid 1 h, scope = one agent + one directory and below. Responses on `/files/` carry `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups`.
- No `--user` on `docker compose exec` for files; agent names checked with the existing `termAgentRe`.
- Commits: plain `git commit`, conventional subjects, no Co-Authored-By trailer, no "Generated with" line. Subagents stage only; the controller commits.
- Docs follow the repo's style (plain words, short sentences); every user-visible change gets a `docs/log.md` entry.

## Review Focus

- A dev server bound to `localhost` inside the agent: the proxy must answer with the 502 page naming `0.0.0.0`, not hang. (Task 2 test `TestPortProxyNothingListening`.)
- A page served on an agent port calling a state-changing web-UI route or opening `/api/term`: refused. (Task 2 test `TestAgentPortOriginRefused`.)
- A symlink inside a mounted folder pointing outside the mount (`repos/x -> /etc`): never read on the host. (Task 4 test `TestResolveFileSymlinkOutOfMount`.)
- A path with spaces or a trailing `:12:3`, or a URL glued to punctuation (`http://localhost:3000/).`): link text and target parsed right. (Task 5 tests.)
- Restarting `make up` with a different `AGENT_COUNT`: earlier agents keep their host ports. (Task 1 test `test_port_numbers_stable_across_counts`.)

---

### Task 1: Port map from agents-config

**Files:**
- Modify: `scripts/agents-config.py` (`compose_text`, `main`, new `port_map`)
- Modify: `.env.example` (the three keys, after the `BROKER_*` block)
- Test: `tests/test_stack.py` (new class `AgentPortTests`)
- Commit with this task: the spec and this plan.

**Interfaces:**
- Produces: `port_map(agents: int, local: int, count: int, base: int) -> list[tuple[str, int, int]]` (agent service, container port, host port), in agent order.
- Produces: `compose_text(..., ports=())` — new keyword `ports` (the `port_map` list) and `public_url=''`; emits per agent `STACK_PORTS`/`STACK_PORT_URLS`, and under `session-broker:` the `ports:` list `"${BROKER_BIND:-127.0.0.1}:<h>:<h>"` and `AGENT_PORT_MAP`.
- Produces: `port_problems(agents, local, count, base, broker_port) -> list[str]`; `main` prints them and exits 1 (same style as `override_problems`).

- [ ] **Step 1: Write the failing tests** in `AgentPortTests`:
  - `test_port_map_default`: `port_map(2, 1, 5, 8800)` starts `('claude-1', 3000, 8800)`, contains `('claude-2', 3004, 8814)` and `('claude-local-1', 3000, 9300)`; length 15.
  - `test_port_numbers_stable_across_counts`: entries of `port_map(1, 0, 5, 8800)` are a prefix of `port_map(4, 0, 5, 8800)`.
  - `test_ports_off`: `port_map(3, 1, 0, 8800) == []`; `compose_text(…, ports=[])` has no `STACK_PORTS`, no `AGENT_PORT_MAP`, no broker `ports:`.
  - `test_compose_publishes_range_on_broker_bind`: text contains `"${BROKER_BIND:-127.0.0.1}:8800:8800"` under `session-broker:` and `AGENT_PORT_MAP: claude-1:3000=8800,…`.
  - `test_agent_env`: `claude-1` gets `STACK_PORTS: 3000 3001 3002 3003 3004`; with `public_url='http://10.0.0.4:8791'` `STACK_PORT_URLS: 3000=http://10.0.0.4:8800 …`.
  - `test_port_problems`: `AGENT_PORTS=11` → problem; `agents=51` → problem (overlap with local range); `base=8790, broker_port=8791` → problem naming `AGENT_PORT_BASE`; defaults → `[]`.
  - `test_session_broker_block_merges`: with local agents and ports, `session-broker:` appears once (its `environment:` carries both `LLM_TOKEN_LOCAL_*` and `AGENT_PORT_MAP`).
- [ ] **Step 2: Run** `python3 -m unittest tests.test_stack.AgentPortTests -v` — expect failures (`port_map` missing).
- [ ] **Step 3: Implement** `port_map`, `port_problems`, the `compose_text` additions and `main` wiring (read `AGENT_PORTS`, `AGENT_PORT_BASE`, `BROKER_PORT`, `BROKER_PUBLIC_URL` from `values`; `BROKER_PUBLIC_URL` host = scheme + hostname, port replaced). Add the keys with comments to `.env.example`.
- [ ] **Step 4: Run** `python3 -m unittest tests.test_stack` — expect `OK`; then `python3 scripts/agents-config.py .env.example`-style check is covered by existing tests.
- [ ] **Step 5: Stage** `scripts/agents-config.py .env.example tests/test_stack.py notes/superpowers/specs/2026-12-03-agent-links-and-ports-design.md notes/superpowers/plans/2026-12-03-agent-links-and-ports.md`; controller commits `feat: agents-config gives every agent forwarded ports`.

### Task 2: Port proxy in the broker

**Files:**
- Create: `broker/ports.go`, `broker/ports_test.go`
- Modify: `broker/main.go` (start listeners after `uiMux`; route `GET /api/ports`)
- Modify: `broker/errors.go` (two pages: sign-in-first, nothing-listening)

**Interfaces:**
- Consumes: env `AGENT_PORT_MAP` (Task 1 format).
- Produces: `type portForward struct{ Agent string; Port, Host int }`; `parsePortMap(s string) ([]portForward, error)`.
- Produces: `func (b *Broker) portProxy(f portForward) http.Handler` — wrapped in `b.restrict`; needs `b.validSession(r)`.
- Produces: `GET /api/ports` (authUI) → `{"agents":{"claude-1":[{"port":3000,"host":8800},…]}}`; empty map when off.

- [ ] **Step 1: Write the failing tests** in `ports_test.go` (httptest backends stand in for agents; `portProxy` takes the target URL from a field the test can override, e.g. `b.portTarget = func(f portForward) string`):
  - `TestParsePortMap`: the Global Constraints format parses; `""` → empty; `claude-1:3000` (no host) → error; agent not matching `^claude(-local)?-[0-9]+$` → error.
  - `TestPortProxyNeedsSession`: no cookie → 401 with the sign-in page body containing a link to the web UI; valid cookie → backend body.
  - `TestPortProxyStripsBrokerCookies`: request with `stack_inbox=…; stack_inbox_oidc=…; app=1` → backend sees only `app=1`; backend `Set-Cookie: stack_inbox=x` and `Set-Cookie: app=2` → client gets only `app=2`.
  - `TestPortProxyWebSocket`: a WebSocket echo through the proxy works.
  - `TestPortProxyNothingListening`: closed backend → 502, body mentions `0.0.0.0` and `claude-1:3000`.
  - `TestPortProxyRestricted`: remote address outside `BROKER_ALLOW` → refused page.
  - `TestAgentPortOriginRefused`: on `uiMux`, a POST to a state-changing `authUI` route and `GET /api/term` with `Origin: http://host:8800` (Host `host:8791`) and a valid cookie → 403.
  - `TestAPIPorts`: returns the map grouped by agent; with no map → `{"agents":{}}`.
- [ ] **Step 2: Run** `cd broker && go test -run 'Port|APIPorts|AgentPortOrigin' ./...` — expect build failure / FAIL.
- [ ] **Step 3: Implement** with `httputil.ReverseProxy` (Rewrite: strip the two cookies; ModifyResponse: filter `Set-Cookie`; ErrorHandler: the 502 page). Listeners on `:<host port>` each with `ReadHeaderTimeout: 10s`; a failing listener logs and does not stop the broker.
- [ ] **Step 4: Run** `cd broker && go test ./...` — expect `ok`.
- [ ] **Step 5: Stage**; controller commits `feat(broker): forward the agent ports behind the web UI's access check`.

### Task 3: File relay in the broker

**Files:**
- Create: `broker/files.go`, `broker/files_test.go`
- Modify: `broker/main.go` (routes)

**Interfaces:**
- Produces (web UI side): `GET /api/file?agent=&path=` (authUI) → the file's bytes, `Content-Type` sniffed (`http.DetectContentType`, `text/html` also by `.html`/`.htm`), `X-Content-Type-Options: nosniff`, `Content-Disposition: inline`, and for HTML a header `X-Stack-File-Grant: /files/<token>/<path from the grant dir>`; errors as JSON `{"error": "…"}` with 404 (no such file), 413 (over 5 MB), 503 (no worker / timeout, message names `stackctl serve`).
- Produces (worker side, bearer-only): `GET /host/file-next?wait=25` → `{"id","agent","path"}` or 204; `POST /host/file?id=` with the raw body and header `X-File-Status: ok|missing|too-large|error`.
- Produces: `GET /files/{token}/{path...}` (no cookie needed, still `restrict`): validates the grant (`<agent>|<dir>|<expiry unix>|<sig>`, base64url), refuses `..` and paths outside `<dir>`, fetches through the same relay, sets the sandbox CSP.
- Never serve `/api/file` HTML inline on the broker origin: `/api/file` answers HTML with `Content-Type: text/plain` and the grant header; the viewer opens the grant URL.

- [ ] **Step 1: Write the failing tests** (a fake worker goroutine polls `/host/file-next` and posts back):
  - `TestFileRelayText`: worker answers `ok` with `package main` → `/api/file` 200, body equal, `text/plain`.
  - `TestFileRelayMissing` → 404; `TestFileRelayTooLarge` (worker status `too-large`, and also a body > 5 MB from the worker) → 413.
  - `TestFileRelayNoWorker`: nobody polls → 503 after the timeout (make the 15 s a variable the test shortens), body contains `stackctl serve`.
  - `TestFileHTMLGetsGrant`: `.html` → `text/plain` + `X-Stack-File-Grant`; GET that URL without cookie → 200, `Content-Security-Policy` exactly as in Global Constraints.
  - `TestFileGrantScope`: grant for `/r/site` refuses `/r/other/x.css`, `/r/site/../x` and an expired or tampered token (403).
  - `TestFileRelayValidates`: agent not matching the agent regex or a relative path → 400 before the worker sees it.
- [ ] **Step 2: Run** `cd broker && go test -run 'File' ./...` — FAIL.
- [ ] **Step 3: Implement** `fileStore` like `termStore` (pending queue + wake channel + per-request result channel).
- [ ] **Step 4: Run** `cd broker && go test ./...` — `ok`.
- [ ] **Step 5: Stage**; controller commits `feat(broker): show agent files through the host worker`.

### Task 4: File reads in the host worker

**Files:**
- Create: `tui/hostfile.go`, `tui/hostfile_test.go`
- Modify: `tui/hostworker.go` (`Run` starts `fileLoop`)

**Interfaces:**
- Consumes: Task 3 worker endpoints.
- Produces: `type bindMount struct{ Source, Target string }`; `agentBinds(ctx, agent string) ([]bindMount, error)` (`docker compose ps -q <agent>` + `docker inspect --format '{{json .Mounts}}'`, `Type == "bind"` only); `resolveFile(binds []bindMount, path string) (host string, ok bool, err error)`; `fileCommand(agent, path string) ([]string, bool)` → `compose exec -T <agent> cat -- <path>`, false for agents failing `termAgentRe` or non-absolute / non-clean paths; `readCapped(r io.Reader, max int64) ([]byte, bool)`.

- [ ] **Step 1: Write the failing tests:**
  - `TestResolveFileInMount`: binds `[{Source: tmp/repos, Target: /home/u/src/repos}]`, path `/home/u/src/repos/a/b.go` → `tmp/repos/a/b.go`, ok.
  - `TestResolveFileSymlinkOutOfMount`: `tmp/repos/x -> tmp/outside`, path `/home/u/src/repos/x/secret` → ok false (falls back to exec, never host read).
  - `TestResolveFileNotMounted`: `/tmp/out.html` → ok false.
  - `TestResolveFileLongestTarget`: nested mount targets pick the longest prefix; `/home/u/src/reposX/…` does not match `/home/u/src/repos`.
  - `TestFileCommand`: `("claude-1", "/tmp/a b")` → `[compose exec -T claude-1 cat -- /tmp/a b]`; `("x;rm", "/a")`, `("claude-1", "rel")`, `("claude-1", "/a/../b")` → false.
  - `TestReadCapped`: exactly 5 MB ok; 5 MB + 1 → too large.
- [ ] **Step 2: Run** `cd tui && go test -run 'ResolveFile|FileCommand|ReadCapped' ./...` — FAIL.
- [ ] **Step 3: Implement**, the loop modelled on `termLoop`; status mapping: host `ENOENT` / exec exit 1 with "No such file" → `missing`.
- [ ] **Step 4: Run** `cd tui && go test ./...` — `ok` (the known `TestNewSessionScriptPassesPromptSafely` failure from stale `/tmp/stack-prompt-*` files is pre-existing; note it, do not fix).
- [ ] **Step 5: Stage**; controller commits `feat(stackctl): the host worker reads agent files for the web UI`.

### Task 5: Links in the web terminal and the viewer page

**Files:**
- Create: `broker/webui/src/lib/agentlinks.js`, `broker/webui/src/lib/agentlinks.test.js`
- Create: `broker/webui/view.html`, `broker/webui/src/view-main.jsx`, `broker/webui/src/pages/Viewer.jsx`, `broker/webui/src/pages/Viewer.test.jsx`
- Modify: `broker/webui/src/pages/Terminal.jsx` (`openLink`, a path link provider), `broker/webui/vite.config.js` (third input `view`), `broker/web/` (build output, `npm run build`)
- Modify: `broker/web.go` if static routing needs `/view.html`

**Interfaces:**
- Consumes: `GET /api/ports`, `GET /api/file` and its `X-Stack-File-Grant` header.
- Produces: `rewriteAgentURL(uri: string, agent: string, ports, page: {protocol, hostname}) -> {url} | {notice} | null` (null: leave the URL alone); `findPaths(line: string) -> [{start, end, path, line?, col?}]`; `viewerHref(agent, path, line?) -> "/view.html?agent=…&path=…#L<line>"`.

- [ ] **Step 1: Write the failing tests** (`agentlinks.test.js`):
  - `http://localhost:3001/a?b#c` for `claude-1` with `3001→8801` on page `http:`/`10.0.0.4` → `http://10.0.0.4:8801/a?b#c`; same for `127.0.0.1`, `0.0.0.0`, `[::1]`, `claude-1`.
  - `http://localhost:5173/` → `{notice}` mentioning `5173` and `3000–3004`; `https://example.com` → null; ports empty → null for everything.
  - `findPaths("wrote /home/u/src/repos/app/main.go:42:7.")` → path `/home/u/src/repos/app/main.go`, line 42, col 7, trailing `.` excluded; `"see /tmp/out.html)"` excludes `)`; `"http://x/y/z"` yields no path; `"a/b"` (relative) yields none.
  - `Viewer.test.jsx`: text response → lines numbered, `#L12` row marked; HTML response with grant → an "Open page" link to the grant URL, nothing rendered inline; 503 → message with `stackctl serve`; image → `<img>`.
- [ ] **Step 2: Run** `cd broker/webui && npx vitest run src/lib/agentlinks.test.js src/pages/Viewer.test.jsx` — FAIL.
- [ ] **Step 3: Implement**; `Terminal.jsx` loads the ports once per agent, `openLink` uses `rewriteAgentURL` (notice via the page's existing toast/inline pattern), and registers a link provider over `findPaths`.
- [ ] **Step 4: Run** `cd broker/webui && npm test && npm run build`, then `cd broker && go test ./...` — all pass; `broker/web/view.html` exists.
- [ ] **Step 5: Stage** sources and the rebuilt `broker/web/`; controller commits `feat(web): agent links and paths open in the browser`.

### Task 6: Agents' instructions and docs

**Files:**
- Modify: `agents/managed-CLAUDE.md` (section "Showing the user a service or file")
- Create: `docs/how-to/open-agent-links-and-ports.md`
- Modify: `README.md` (feature line + how-to link), `docs/architecture/security.md` (agent ports, cookie stripping, sandboxed HTML, file reads), `docs/log.md` (entry under 2026-12-03), `docs/how-to/troubleshoot.md` (rows: 502 "nothing listening", "sign in first", viewer "no host worker")
- Test: `tests/test_stack.py` `DocsTests` (`test_agent_links_how_to_linked`), `AgentPortTests.test_managed_claude_mentions_ports` (mentions `STACK_PORTS`, `0.0.0.0`, `STACK_PORT_URLS`)

- [ ] **Step 1: Write the failing tests** named above.
- [ ] **Step 2: Run** `python3 -m unittest tests.test_stack -k agent_links -k managed_claude_mentions_ports` — FAIL.
- [ ] **Step 3: Write** the how-to (what it does, the port table, `BROKER_PUBLIC_URL`, TLS front proxy must forward the range, `AGENT_PORTS=0`, limits: no `dind` ports, no relative paths, HTML relative subresources only) and the other docs.
- [ ] **Step 4: Run** `python3 -m unittest tests.test_stack` — `OK`.
- [ ] **Step 5: Stage**; controller commits `docs: open agent links, files and ports in the browser`.
