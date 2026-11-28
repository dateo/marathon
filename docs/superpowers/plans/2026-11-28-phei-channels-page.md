# phei Channels Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A read-only Channels page in the stack's web UI showing phei's running channels and how to add the others, with channel config that survives setup.

**Architecture:** The user keeps channel settings in `phei/channels.yaml` and secrets in `phei/phei.env`; `scripts/phei-config.py` merges the YAML into `phei/phei.yaml`, compose hands the env file to phei only. The broker proxies phei's `/api/drivers` and `/api/me` to `GET /api/phei/channels`; a new web UI page renders them plus static how-to cards.

**Tech Stack:** Python 3 (no PyYAML at runtime), Docker Compose v2.39, Go (broker, `net/http`), React 19 + Vite + Vitest.

**Spec:** `docs/superpowers/specs/2026-11-28-phei-channels-page-design.md`

## Global Constraints

- No config writes and no restart from the UI; the page is read-only.
- `phei-config.py` must work without PyYAML (blocks are copied as text) and stay idempotent.
- Secrets never appear on the page; snippets use placeholders only.
- External cloud drivers (fixed list): `microsoft`, `slack`, `signal`, `whatsapp`. Internal: `inbox`, `log`, `mail`, `matrix`, `rocketchat`.
- How-to content follows phei's docs at commit `ae3fdf5` (`docs/<driver>.md`); doc links point to `https://gitlab.autonubil.net/czeumer/phei/-/blob/main/docs/<driver>.md`.
- Compose commands in this environment need `env -u SONARQUBE_TOKEN -u SENTRY_AUTH_TOKEN` (empty exports in the shell override `.env`).
- Before recreating the session-broker, check its inbox is empty (`/api/inbox` items == 0); if not, stop and ask.

## Review Focus

1. `channels.yaml` with only `drivers:` (no addresses/routes): the user keeps the default inbox route.
2. `channels.yaml` routes given: they replace the default route instead of being appended (a duplicated `routes:` key would be invalid YAML for phei).
3. phei unreachable or the broker without a phei token: the page shows a clear message, not an empty list that looks like "no channels".
4. A running driver that the UI's lists don't know (a future plugin): shown, marked "unknown", no crash.
5. `phei/phei.env` missing: `docker compose config` still succeeds (optional env_file).

---

### Task 1: Channel config that survives setup

**Files:**
- Modify: `scripts/phei-config.py`
- Modify: `compose.yaml` (service `phei`)
- Modify: `.gitignore`
- Test: `tests/test_stack.py` (class `PheiTests`)

**Interfaces:**
- Produces: `phei/channels.yaml` format (top-level `drivers:`, `addresses:`, `routes:` blocks, phei's own syntax); `phei/phei.env` as phei's only secret source.

- [ ] **Step 1: Write the failing tests** in `PheiTests`:
  - `test_channels_are_merged_into_the_config`: temp dir with `.env` (`USER_NAME=dev`) and `phei/channels.yaml` containing
    ```yaml
    drivers:
      matrix:
        homeserver: https://matrix.example.org
        access_token_env: PHEI_MATRIX_TOKEN
    addresses:
      matrix: "@dev:example.org"
    routes:
      - driver: inbox
      - driver: matrix
        events: [ask]
    ```
    Run `scripts/phei-config.py <env> <out>` (the script finds `channels.yaml` next to `<out>`). Assert with `yaml.safe_load(out)`: `config['drivers']['matrix']['homeserver'] == 'https://matrix.example.org'`; `user['addresses'] == {'matrix': '@dev:example.org'}`; `user['routes'] == [{'driver': 'inbox'}, {'driver': 'matrix', 'events': ['ask']}]`; `token_sha256` unchanged in count (6); second run leaves the file byte-identical.
  - `test_channels_without_routes_keep_the_inbox_route`: `channels.yaml` with only `drivers:`; assert `user['routes'] == [{'driver': 'inbox'}]` and `'drivers'` present.
  - `test_no_channels_file_gives_todays_config`: no `channels.yaml`; assert no `drivers` key and routes `[{'driver': 'inbox'}]`.
  - `test_phei_gets_only_its_own_env_file`: compose `services.phei.env_file == [{'path': './phei/phei.env', 'required': False}]`; `.gitignore` lines contain `phei/channels.yaml` and `phei/phei.env`.

- [ ] **Step 2: Run** `python3 -m unittest tests.test_stack.PheiTests -v` — Expected: the four new tests FAIL (KeyError / AssertionError), the older ones pass.

- [ ] **Step 3: Implement** in `scripts/phei-config.py`: `channels_blocks(path: Path) -> dict[str, str]` splits the file into its top-level blocks by lines matching `^[a-z_]+:` (key → block text without the key line; unknown keys ignored with a warning to stderr). `main` appends the `drivers:` block at top level, and under the user indents `addresses:` and `routes:` blocks by 4 spaces, emitting `routes:` from channels.yaml instead of the default when present. Compose: add the optional `env_file` to `phei`. `.gitignore`: add both files.

- [ ] **Step 4: Run** `python3 -m unittest discover -s tests` — Expected: all pass except the known, pre-existing `test_agent_mounts`; and `env -u SONARQUBE_TOKEN -u SENTRY_AUTH_TOKEN docker compose config -q` exits 0 without `phei/phei.env`.

- [ ] **Step 5: Commit** (with the user's go): `gtt chore -m "phei channels in phei/channels.yaml and phei/phei.env, merged by phei-config.py" -t 30m`

### Task 2: Broker endpoint `GET /api/phei/channels`

**Files:**
- Modify: `broker/phei.go`
- Modify: `broker/main.go` (route in `uiMux`)
- Test: `broker/phei_test.go`

**Interfaces:**
- Consumes: `pheiSource.do(ctx, method, path, body, hdr, out) error`, `fakePhei` (test helper, extend it with `GET /api/drivers` and `GET /api/me`).
- Produces: `GET /api/phei/channels` (signed in) → `200 {"channels": [{"name": string, "capabilities": {…}}], "questionMode": string}`; phei off → `503 {"error": "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)"}`; phei unreachable/error → `502 {"error": "phei: <reason>"}`.

- [ ] **Step 1: Write the failing test** `TestPheiChannels`: fake phei answers `/api/drivers` with `[{"name":"inbox","capabilities":{"buttons":true}},{"name":"matrix","capabilities":{"threads":true}}]` and `/api/me` with `{"id":"dev","question_mode":"mirror"}`; `GET /api/phei/channels` with bearer `ui` → 200, `channels` names `["inbox","matrix"]`, `questionMode == "mirror"`. Harness without `phei` → 503. Fake server closed → 502.

- [ ] **Step 2: Run** `cd broker && go test -count=1 -run TestPheiChannels .` — Expected: FAIL (404 from the mux).

- [ ] **Step 3: Implement** `func (b *Broker) handlePheiChannels(w http.ResponseWriter, r *http.Request)` in `broker/phei.go`, registered as `mux.HandleFunc("GET /api/phei/channels", b.authUI(b.handlePheiChannels))`.

- [ ] **Step 4: Run** `cd broker && go vet ./... && go test -count=1 ./...` — Expected: `ok stackbroker`.

- [ ] **Step 5: Commit** together with Task 3 (the page is the endpoint's only user).

### Task 3: Channels page in the web UI

**Files:**
- Create: `broker/webui/src/lib/channels.js` (driver list: name, label, `external` flag, doc link, config snippet, secrets list)
- Create: `broker/webui/src/pages/Channels.jsx`
- Create: `broker/webui/src/pages/Channels.test.jsx`
- Modify: `broker/webui/src/App.jsx` (route `#/channels`, nav entry "Channels", page list at `App.jsx:29`)
- Rebuild: `broker/web/` (`npm run build`)

**Interfaces:**
- Consumes: `GET /api/phei/channels` (Task 2) via `api()` from `@/lib/api`.
- Produces: `export const DRIVERS` (array of `{name, label, external, doc, snippet, secrets: [{env, what}]}`) and `export function isExternal(name) -> boolean|null` (`null` = unknown) in `lib/channels.js`; `export function ChannelsPage({ onSignedOut })`.

- [ ] **Step 1: Write the failing tests** in `Channels.test.jsx` (mock `@/lib/api` like `Panels.test.jsx`):
  - `lists running channels with their reach`: api returns channels `inbox`, `slack`, `futurechat` and mode `mirror` → rows show "inbox" with "internal", "slack" with "external cloud", "futurechat" with "unknown"; text "mirror" present.
  - `offers how-to only for channels not running`: the same data → how-to cards for `mail`, `matrix`, `microsoft`, `rocketchat`, `signal`, `whatsapp`, none for `slack`; each card has a link whose `href` ends with `docs/<driver>.md`.
  - `explains when phei is unreachable`: api rejects with `Error("phei: connection refused")` → the message is shown and no "No channels" empty state.
  - `isExternal`: `microsoft`, `slack`, `signal`, `whatsapp` → `true`; `inbox`, `log`, `mail`, `matrix`, `rocketchat` → `false`; `futurechat` → `null`.

- [ ] **Step 2: Run** `cd broker/webui && npx vitest run src/pages/Channels.test.jsx` — Expected: FAIL (module not found).

- [ ] **Step 3: Implement** `lib/channels.js` with one entry per driver, its snippet and secrets taken from phei's `docs/<driver>.md` at `ae3fdf5` (placeholders only; secrets as `*_env` names, explained as "put `NAME=…` in `phei/phei.env`"), plus the apply line `./scripts/phei-config.py && docker compose up -d phei` shown once at the top of the how-to section. `Channels.jsx` follows `Usage.jsx`'s page structure and components (`Card`, `Badge`, `EmptyState`, `ErrorLine`).

- [ ] **Step 4: Run** `cd broker/webui && npx vitest run && npm run build` — Expected: all test files pass, `✓ built`.

- [ ] **Step 5: Commit** Tasks 2+3 (with the user's go): `gtt chore -m "Channels page: phei's running channels and how to add one" -t 1h`

### Task 4: Deploy and check live

- [ ] **Step 1:** Run `scripts/phei-config.py`. Without a `channels.yaml` the output must be byte-identical to today's `phei/phei.yaml` (the script prints nothing about writing it). Then `docker compose up -d --no-deps phei` so phei gets the optional `env_file` (a recreate; phei keeps its state on `phei_state`).
- [ ] **Step 2:** Inbox empty? Then rebuild and recreate only `session-broker` (Global Constraints).
- [ ] **Step 3:** `curl` `GET /api/phei/channels` with `BROKER_TOKEN` on `http://10.208.1.4:8791` → `inbox` and `log`, mode `mirror`; open `#/channels` in the UI and see the how-to cards.
