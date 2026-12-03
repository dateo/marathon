# Docker for the Agents Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An opt-in `DOCKER_FOR_AGENTS=on` gives every `claude-N` a Docker CLI whose pulls, builds, new containers and execs wait for the user's approval in the broker inbox.

**Architecture:** A privileged `docker:dind` daemon that only a new Go proxy, `docker-gate`, can reach (TLS client cert). The gate classifies each Docker API request (pass / ask / refuse), rewrites or refuses container configs, and asks the broker through a new `POST /hook/docker`, which reuses the inbox's permission items. `scripts/agents-config.py` switches it on: it adds `compose.docker.yaml` to `COMPOSE_FILE` and the Docker additions to `compose.agents.yaml`.

**Tech Stack:** Go 1.26 (stdlib only, like `broker/`), Docker Engine API, Docker Compose 2.39, Python 3 (`agents-config.py`), `unittest` (`tests/test_stack.py`).

**Spec:** `notes/superpowers/specs/2026-12-02-docker-in-docker-design.md`

## Global Constraints

- The host Docker socket is mounted into no container, ever (README, SECURITY.md).
- Off by default: with `DOCKER_FOR_AGENTS` unset or `off`, `compose.agents.yaml` and `COMPOSE_FILE` are byte-identical to today's.
- Only `claude-<n>` agents get Docker; `claude-local-<n>` never.
- The gate is an allow-list: a request it does not know is refused.
- Timeout: `DOCKER_GATE_WAIT` seconds, default `600`; unanswered means denied.
- Commits: plain `git commit`, conventional subject (`feat:`/`fix:`/`test:`/`docs:`), body in the repo's prose style, **no** `Co-Authored-By` or "Generated with" lines, **no** `gtt` (GitHub repo). End each commit command with `cd /tmp` (the user's gtt hook fires on fresh commits in the cwd).
- After each task's commit: `git fetch origin && git rebase origin/main`, resolve, rerun that task's tests. Never force-push without asking the user.
- Go code matches `broker/`: one package `main`, stdlib, comments in full sentences explaining why.

## Review Focus

1. Containers referenced by short ID or name (`docker exec web …` after `docker run --name web`) must count as approved → `TestApprovalsMatchIDPrefixAndName` (Task 2).
2. Bind sources that escape a root (`/home/dev/src/repos/../../etc`, `/home/dev/src/repos-evil`) must be refused → `TestBindRootsAreCleanedAndBounded` (Task 3).
3. The agent's CLI gives up (Bash timeout, Ctrl-C) while waiting: the inbox item disappears and the request is not forwarded later → `TestClientGoneCancelsAsk` (Task 4).
4. Requests from anything that is not a `claude-<n>` (a dind container, `claude-local-1`, unknown IP) are refused without asking → `TestUnknownAgentRefusedWithoutAsking` (Task 4).
5. Versioned and unversioned API paths (`/v1.47/containers/create`, `/containers/create`) classify the same → `TestClassifyStripsAPIVersion` (Task 2).

---

### Task 1: Broker endpoint `POST /hook/docker`

**Files:**
- Create: `broker/docker.go`, `broker/docker_test.go`
- Modify: `broker/main.go` (Config: add `DockerGateToken` from `DOCKER_GATE_TOKEN` next to `SpawnToken`; `hookMux`: `mux.HandleFunc("POST /hook/docker", b.handleDockerHook)` next to `/hook/spawn`), `compose.yaml` (session-broker env `DOCKER_GATE_TOKEN: ${DOCKER_GATE_TOKEN:-}`)

**Interfaces:**
- Produces: `POST /hook/docker`, bearer `DOCKER_GATE_TOKEN`; body `{"agent","action","summary","detail"}`; blocks until answered and replies with `permissionReply(...)`, i.e. `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"|"deny","message"?}}}`. When the caller disconnects the item is removed (existing `block`).

- [ ] **Step 1: Write the failing tests** in `broker/docker_test.go`, using `newHarness(t)` and `h.post` as `spawn_test.go` does, with `h.b.cfg.DockerGateToken = "gate"`:
  - `TestDockerHookOffWithoutToken`: token empty → `404`.
  - `TestDockerHookRejectsBadToken`: token `"hook"` → `401`.
  - `TestDockerHookRejectsBadAgent`: `agent: "../x"` → `400`.
  - `TestDockerHookAllowAndDeny`: post in a goroutine; the store gets one item with `Kind == "permission"`, `Tool == "Docker"`, `Agent == "claude-2"`, `Summary` as sent, `len(Suggestions) == 0`; answer via `POST /api/action` `allow` → reply `decision.behavior == "allow"`; second round `deny` with reason `"no"` → `behavior == "deny"`, `message == "no"`.
  - `TestDockerHookCallerGoneRemovesItem`: cancel the request context → store has no item afterwards.

- [ ] **Step 2: Run** `cd broker && go test -run DockerHook ./...` → FAIL (404 on every call / undefined field).

- [ ] **Step 3: Implement `func (b *Broker) handleDockerHook(w http.ResponseWriter, r *http.Request)`** in `broker/docker.go`: off (`404`) when `b.cfg.DockerGateToken == ""`; `bearer(r, token)` else `401`; decode with `http.MaxBytesReader` 64 KiB; `agentRe` else `400`; `Item{Kind: "permission", Tool: "Docker", Summary, Detail, Status: "pending", …}` as in `handleHook`; `b.block(w, r, &entry{Item: it, reply: make(chan any, 1)}, 0)`. Log `"%s: docker %s"`.

- [ ] **Step 4: Run** `cd broker && go test ./...` → PASS.

- [ ] **Step 5: Commit** `feat(broker): /hook/docker puts docker-gate's questions in the inbox`, then rebase.

### Task 2: docker-gate: request routes, agent identity, approvals

**Files:**
- Create: `docker-gate/go.mod` (`module dockergate`, `go 1.26`), `docker-gate/route.go`, `docker-gate/route_test.go`, `docker-gate/agent.go`, `docker-gate/agent_test.go`

**Interfaces:**
- Produces:
  - `type Verdict int` with `Pass`, `Ask`, `Refuse`.
  - `type Route struct { Verdict Verdict; Kind, Ref string }`; `Kind` ∈ `pull`, `load`, `build`, `buildkit`, `create`, `start`, `exec`, `archive`, `other`; `Ref` is the container reference from the path.
  - `func classify(method, path string) Route` (path without query).
  - `func agentFrom(names []string) string`: reverse-DNS names → `"claude-<n>"` or `""`.
  - `type approvals struct{…}`; `func newApprovals() *approvals`; `(*approvals).add(id, name string)`; `(*approvals).has(ref string) bool`.

- [ ] **Step 1: Write the failing tests.**
  - `TestClassify` (table) — Pass: any `GET`/`HEAD`; `POST /_ping`; `POST /containers/x/{stop,kill,restart,wait,attach,resize,pause,unpause,rename}`; `DELETE /containers/x`, `/images/x`, `/networks/x`, `/volumes/x`; `POST /networks/create`, `/networks/x/{connect,disconnect}`, `/volumes/create`, `/images/x/tag`; `POST /{containers,images,volumes,networks,build}/prune`; `POST /exec/x/{start,resize}`; `POST /session`. Ask: `POST /images/create`→`pull`, `/images/load`→`load`, `/build`→`build`, `/grpc`→`buildkit`, `/containers/create`→`create`, `/containers/x/start`→`start` (Ref `x`), `/containers/x/exec`→`exec`, `PUT /containers/x/archive`→`archive`. Refuse: `POST /containers/x/update`, `/plugins/pull`, `/swarm/init`, `/secrets/create`, `/configs/create`, `/services/create`, `/images/x/push`, `/auth`, `/commit`, `PATCH /anything`.
  - `TestClassifyStripsAPIVersion`: `/v1.47/containers/create` and `/containers/create` → same `Route`.
  - `TestAgentFrom`: `["marathon-claude-2-1.marathon_docker-net."]`→`claude-2`; `["claude-12."]`→`claude-12`; `["marathon-claude-local-1-1.x."]`→`""`; `["marathon-dind-1.x."]`→`""`; `nil`→`""`.
  - `TestApprovalsMatchIDPrefixAndName`: after `add("0123456789abcdef…64 hex", "web")`: `has` true for the full ID, its 12-char prefix, `"web"`, `"/web"`; false for an 11-char prefix, `"other"`, `""`.

- [ ] **Step 2: Run** `cd docker-gate && go test ./...` → FAIL (undefined).

- [ ] **Step 3: Implement** in `route.go` (`classify`, version prefix `^/v\d+\.\d+` stripped first; anything not in the table is `Refuse`) and `agent.go` (`agentFrom`: first label of the name, matched against `(?:^|-)(claude-\d+)(?:-\d+)?$`, and rejecting anything containing `claude-local-`; `approvals` behind a `sync.Mutex`).

- [ ] **Step 4: Run** `cd docker-gate && go test ./... && go vet ./...` → PASS.

- [ ] **Step 5: Commit** `feat(docker-gate): classify Docker API requests and know the agents`, then rebase.

### Task 3: docker-gate: what a container, exec or build may do

**Files:**
- Create: `docker-gate/policy.go`, `docker-gate/policy_test.go`

**Interfaces:**
- Produces:
  - `type Policy struct { Roots []string; User string }` (`User` is `"UID:GID"`).
  - `func (p Policy) Create(body []byte, name string) (out []byte, summary, detail string, err error)`: `err != nil` is a refusal, and its text is the reason shown to the agent.
  - `func (p Policy) Exec(body []byte) (summary string, err error)`
  - `func (p Policy) Build(q url.Values, buildContext []byte) (summary, detail string, err error)`: `buildContext` is the context tar, or `nil` when it was too large to buffer.
  - `func readContext(r io.Reader, limit int64) (head []byte, body io.Reader, whole bool)`: buffers up to `limit`; `body` replays everything (`io.MultiReader`); `whole` is false when the context was larger.
  - `func underRoots(path string, roots []string) bool`

- [ ] **Step 1: Write the failing tests.**
  - `TestCreateRefuses` (table, each `err != nil`, the reason names the field): `HostConfig.Privileged: true`; `NetworkMode`/`PidMode`/`IpcMode`/`UTSMode`/`UsernsMode`/`CgroupnsMode` `"host"`; `CapAdd: ["NET_ADMIN"]`; `Devices: [{…}]`; `DeviceRequests: [{…}]`; `DeviceCgroupRules: ["c 1:3 rwm"]`; `SecurityOpt: ["seccomp=unconfined"]`, `["apparmor=unconfined"]`; `Binds: ["/var/run/docker.sock:/var/run/docker.sock"]`; `Mounts: [{Type: "bind", Source: "/etc"}]`.
  - `TestCreateAllows`: named volume `Binds: ["data:/data"]`, `Mounts: [{Type: "volume"}]`, `{Type: "tmpfs"}`, bind under a root → `err == nil`.
  - `TestBindRootsAreCleanedAndBounded`: roots `["/home/dev/src/repos"]`; `underRoots` true for `/home/dev/src/repos` and `/home/dev/src/repos/a/b`; false for `/home/dev/src/repos/../../etc`, `/home/dev/src/repos-evil`, `relative/path`.
  - `TestCreateSetsUserForRepoBinds`: bind under a root, no `User` → `out` has `Config.User == "1000:1000"`; with `User: "0"` → unchanged and `detail` contains `user 0`; no repo bind → `User` stays empty. Unknown fields in the body (e.g. `"Healthcheck"`) survive the round trip.
  - `TestCreateSummary`: `summary` contains the image and `name`; `detail` lists command, mounts, published ports, user.
  - `TestExecRefusesPrivileged`: `{"Privileged": true}` → err; `{"Cmd": ["sh","-c","ls"]}` → summary contains `sh -c ls`.
  - `TestBuild`: `networkmode=host` → err; `t=app:dev` with a context tar containing `Dockerfile` `FROM golang:1.26 AS b\nFROM alpine` → summary contains `app:dev`, detail contains both `FROM` lines; `dockerfile=build/Dockerfile` honoured; `nil` context → no `FROM` lines, no error. `TestReadContext`: a 20 MiB reader with limit 16 MiB → `whole == false` and `body` yields all 20 MiB unchanged; a small one → `whole == true`.

- [ ] **Step 2: Run** `cd docker-gate && go test -run 'Create|Bind|Exec|Build' ./...` → FAIL.

- [ ] **Step 3: Implement.** Decode the body into `map[string]any` (keeps unknown fields) and re-encode only when `User` is set. `underRoots` uses `path.Clean` and an `IsAbs` check, and matches `root` or `root + "/"` as a prefix. In `Binds`, a source that starts with `/` is a bind and anything else is a named volume. `Build` walks the tar with `archive/tar` and takes the lines matching `(?i)^\s*FROM\s`. Task 4 calls `readContext` with a 16 MiB limit and passes `head` only when `whole` is true.

- [ ] **Step 4: Run** `cd docker-gate && go test ./... && go vet ./...` → PASS.

- [ ] **Step 5: Commit** `feat(docker-gate): refuse what leaves dind, run repo containers as the user`, then rebase.

### Task 4: docker-gate: the proxy, the broker client, the binary

**Files:**
- Create: `docker-gate/ask.go`, `docker-gate/gate.go`, `docker-gate/gate_test.go`, `docker-gate/main.go`, `docker-gate/Dockerfile`

**Interfaces:**
- Consumes: `classify`, `agentFrom`, `approvals` (Task 2); `Policy` (Task 3); `/hook/docker` (Task 1).
- Produces:
  - `type Request struct { Agent, Action, Summary, Detail string }`; `type Decision struct { Allow bool; Message string }`.
  - `type Asker interface { Ask(ctx context.Context, q Request) (Decision, error) }`; `type brokerAsker struct{ URL, Token string; Client *http.Client }` posts to `URL + "/hook/docker"`.
  - `type Gate struct { Upstream *url.URL; Transport http.RoundTripper; Asker Asker; Policy Policy; Wait time.Duration; Lookup func(ctx context.Context, ip string) ([]string, error) }` with `func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request)`.
  - Env (main.go): `DOCKER_GATE_LISTEN` (`:2375`), `DIND_URL` (`https://dind:2376`), `DOCKER_CERT_PATH` (`/certs/client`: `ca.pem`, `cert.pem`, `key.pem`), `BROKER_URL` (`http://session-broker:8790`), `DOCKER_GATE_TOKEN` (required), `DOCKER_GATE_WAIT` (`600`), `DOCKER_BIND_ROOTS` (`:`-separated), `DOCKER_GATE_USER`; flag `-health` like the broker's.

- [ ] **Step 1: Write the failing tests** in `gate_test.go`, with an `httptest` upstream that records requests and a fake `Asker`:
  - `TestPassForwards`: `GET /v1.47/containers/json` reaches the upstream unchanged; the asker is not called.
  - `TestAskAllowForwards` / `TestAskDenyRefuses`: `POST /images/create?fromImage=alpine` → asker gets `Agent: "claude-2"`, `Action: "pull"`, a summary containing `alpine`; allow → forwarded; deny with `"not now"` → `403`, body `{"message":"denied: not now"}`, upstream not called.
  - `TestRefuseWithoutAsking`: create with `Privileged` → `403` with the policy reason; asker not called.
  - `TestStartOfApprovedCreatePasses`: approved create, upstream replies `201 {"Id":"<64 hex>"}` with `?name=web` → a later `POST /containers/web/start` and `/containers/<12 hex>/exec` and `PUT …/archive` pass without asking; `/containers/other/start` asks.
  - `TestUnknownAgentRefusedWithoutAsking`: `Lookup` returns `marathon-claude-local-1-1.x.` (and, separately, an error) → `403`; asker not called.
  - `TestClientGoneCancelsAsk`: the fake asker blocks until its context is done; cancel the client request → the asker's context is cancelled within 1 s and the upstream never sees the request.
  - `TestTimeoutDenies`: `Wait: 50ms`, the asker blocks → `403` `not approved in time`.
  - `TestUpgradeIsProxied`: an approved `POST /grpc` with `Connection: Upgrade`, `Upgrade: h2c` reaches an upstream that answers `101` and echoes bytes; the client reads its echo back.
  - `TestBrokerAsker`: against an `httptest` broker replying `permissionReply` JSON for `allow` and for `deny` with `message` → `Decision{true,""}`, `Decision{false,"no"}`; sends `Authorization: Bearer <token>`.

- [ ] **Step 2: Run** `cd docker-gate && go test ./...` → FAIL.

- [ ] **Step 3: Implement.** `ServeHTTP`: agent from `Lookup(r.RemoteAddr host)` → `agentFrom`, `""` → refuse. Classify, and for `start`/`exec`/`archive` check `approvals.has(Ref)` first. For Ask, build the `Request` from `Policy`, then call `Ask` under `context.WithTimeout(r.Context(), g.Wait)`. Forward through one `httputil.ReverseProxy` (it handles `101` upgrades) whose `ModifyResponse` records the `Id` from a `201` create together with the `name` query. A replaced body needs `ContentLength` set. Errors use Docker's shape, `{"message": …}`, with `403`. `main.go` builds the TLS transport from `DOCKER_CERT_PATH` and uses `net.DefaultResolver.LookupAddr`. The `Dockerfile` follows `broker/Dockerfile`'s build and distroless stages (`/docker-gate`, `USER nonroot`, `EXPOSE 2375`).

- [ ] **Step 4: Run** `cd docker-gate && go test -race ./... && go vet ./... && docker build -f docker-gate/Dockerfile .` → PASS, image builds.

- [ ] **Step 5: Commit** `feat(docker-gate): the gate between the agents and dind`, then rebase.

### Task 5: The switch: compose.docker.yaml and agents-config.py

**Files:**
- Create: `compose.docker.yaml`
- Modify: `scripts/agents-config.py` (`compose_files`, `compose_text`, new `docker_text`, `main`), `.env.example` (new block after `AGENT_COUNT`), `tests/test_stack.py` (new `DockerSwitchTests`; extend `generated_stack` if needed to merge `networks`)

**Interfaces:**
- Consumes: the gate's env names (Task 4); the broker's `DOCKER_GATE_TOKEN` (Task 1).
- Produces:
  - `.env`: `DOCKER_FOR_AGENTS=off|on` and `DOCKER_GATE_TOKEN` (generated, `secrets.token_hex(32)`, only when on and empty, as `LLM_TOKEN_LOCAL_<n>` is).
  - `compose_files(current, root, docker=False)` adds or removes `compose.docker.yaml` (placed after `compose.agents.yaml`).
  - `docker_text(mounts, values) -> list[str]`: the `dind` and `docker-gate` additions, i.e. the folder mounts from `folder_mounts` on `dind`, `DOCKER_BIND_ROOTS` = `REPOS_TARGET` plus the folder targets on `docker-gate`, and `command: ["--registry-mirror=https://<DOCKER_REGISTRY>"]` on `dind` when `DOCKER_REGISTRY` is not `docker.io`.
  - `compose_text(agents, local, mounts, qemu=(), docker=())`: when `docker` is non-empty, each `claude-N` also gets `networks: [mcp-net, docker-net]` and the environment `DOCKER_HOST: tcp://docker-gate:2375`, `TESTCONTAINERS_HOST_OVERRIDE: dind`, `TESTCONTAINERS_RYUK_DISABLED: "true"`, `BASH_DEFAULT_TIMEOUT_MS: "120000"`, `BASH_MAX_TIMEOUT_MS: "900000"`. `claude-local-N` gets none of these.
  - `compose.docker.yaml` contains:
    - `dind`: `docker:28-dind` pinned to a digest, `privileged: true`, `hostname: dind`, `DOCKER_TLS_CERTDIR=/certs`, volumes `dind_data:/var/lib/docker`, `dind_certs:/certs`, and `${REPOS_TARGET…}` bound from `SHARED_REPOS_DIR`. Its entrypoint appends `/stack-ca.d/*.crt` to `/etc/ssl/certs/ca-certificates.crt` when present, then runs `exec dockerd-entrypoint.sh "$@"`. Networks: `docker-net` and `dind-egress`.
    - `docker-gate`: build `docker-gate/Dockerfile`, image `local/docker-gate:latest`. Mounts `dind_certs`, subpath `client`, read-only at `/certs/client`. Env as in Task 4, with `DOCKER_GATE_USER: ${HOST_UID:-1000}:${HOST_GID:-1000}`. Networks: `docker-net` and `mcp-net`. `read_only: true`, `no-new-privileges`, and `depends_on` on `dind` and `session-broker`.
    - Networks: `docker-net` (`internal: true`) and `dind-egress`. Volumes: `dind_data` and `dind_certs`.

- [ ] **Step 1: Write the failing tests** (`DockerSwitchTests`, built on `generated_stack`):
  - `test_off_changes_nothing`: the env without `DOCKER_FOR_AGENTS` and with `=off` → `compose.agents.yaml` text and the `.env` `COMPOSE_FILE` are identical to each other and contain no `docker`.
  - `test_on_adds_file_token_and_agent_settings`: `DOCKER_FOR_AGENTS=on`, `AGENT_COUNT=2`, `LOCAL_AGENT_COUNT=1` → `COMPOSE_FILE` ends with `compose.docker.yaml`; `DOCKER_GATE_TOKEN` is 64 hex; a second run keeps the same token; `claude-1` and `claude-2` have `DOCKER_HOST` and `docker-net`; `claude-local-1` has neither.
  - `test_switching_off_removes_the_file`: on, then off → `compose.docker.yaml` is gone from `COMPOSE_FILE`.
  - `test_bind_roots_follow_agent_mounts`: `mounts` with a bind at `/home/dev/src/github.com` → `docker-gate` has `DOCKER_BIND_ROOTS` ending in `:/home/dev/src/github.com`, and `dind` mounts that target.
  - `test_registry_mirror`: `DOCKER_REGISTRY=mirror.example:5000` → `dind` command contains `--registry-mirror=https://mirror.example:5000`; with `docker.io` → no command.
  - `test_docker_compose_never_mounts_the_socket`: no volume source in `compose.docker.yaml` or the generated file contains `docker.sock`; only `dind` is `privileged`.
  - `test_compose_docker_has_no_duplicate_keys`: the `ComposeFileTests` strict loader applied to `compose.docker.yaml`.

- [ ] **Step 2: Run** `python3 -m unittest tests.test_stack.DockerSwitchTests` → FAIL.

- [ ] **Step 3: Implement** the interfaces above and the `.env.example` block (`DOCKER_FOR_AGENTS=off`, with a comment saying what `on` does and that the privileged `dind` exists only then; also `DOCKER_GATE_WAIT=600`). In `main`, docker is on when `values.get('DOCKER_FOR_AGENTS','').strip().lower() == 'on'`, and `DOCKER_GATE_TOKEN` is added to the `Updated .env` list.

- [ ] **Step 4: Run** `python3 -m unittest tests.test_stack` (all) → PASS. Then, in a temp copy of a real `.env` set to `on`, run `python3 scripts/agents-config.py <tmp>/.env && COMPOSE_FILE=… docker compose --env-file <tmp>/.env config -q` → exit 0.

- [ ] **Step 5: Commit** `feat: DOCKER_FOR_AGENTS switches on dind and the gate for the agents`, then rebase.

### Task 6: The agent side: CLI, permissions, instructions

**Files:**
- Modify: `agents/Dockerfile` (new `RUN` block after the Chrome block, same style), `agents/managed-settings.json` (`permissions.allow` with `"Bash(docker:*)"` and `"Bash(docker compose:*)"`), `agents/managed-CLAUDE.md` (new short section), `tests/test_stack.py` (`DevToolingTests`)

**Interfaces:**
- Consumes: `DOCKER_HOST` from Task 5.

- [ ] **Step 1: Write the failing tests** in `DevToolingTests`:
  - `test_docker_cli_in_image`: the Dockerfile installs `docker-ce-cli`, `docker-buildx-plugin` and `docker-compose-plugin` from `download.docker.com` with a keyring under `/etc/apt/keyrings`, does **not** install `docker-ce` or `containerd`, and ends that block with `docker --version`.
  - `test_docker_allowed_in_claude_permissions`: `managed-settings.json` → `permissions.allow` contains `Bash(docker:*)`; its `hooks` are unchanged (same keys as before).
  - `test_agents_told_about_the_gate`: `managed-CLAUDE.md` mentions `DOCKER_HOST`, `run_in_background` or a long `timeout`, and that a refusal is final (no retrying with other flags).

- [ ] **Step 2: Run** `python3 -m unittest tests.test_stack.DevToolingTests` → FAIL.

- [ ] **Step 3: Implement.** The instructions section (in the file's own tone) says:
  - Docker exists only when `DOCKER_HOST` is set.
  - Every pull, build, new container and exec waits for the user, so give such commands `timeout: 900000` or run them in the background.
  - A `403 denied` or `refused by docker-gate` is the user's or the policy's answer: report it, don't work around it.
  - Repos mount by their own path (`-v "$PWD":/src`); other host paths are refused.
  - For testcontainers, Ryuk is off, so clean up with `docker container prune`.

- [ ] **Step 4: Run** `python3 -m unittest tests.test_stack` → PASS; `docker compose build claude-1` (or the agent image target) → builds, `docker run --rm local/claude-tmux:latest docker --version` prints a version.

- [ ] **Step 5: Commit** `feat: Docker CLI in the agent image, allowed and explained to Claude`, then rebase.

### Task 7: Docs and the end-to-end check

**Files:**
- Create: `docs/how-to/let-agents-use-docker.md`
- Modify: `README.md` (feature line plus the security sentence at "no container gets the Docker socket": add "; with `DOCKER_FOR_AGENTS=on` a privileged `dind` runs the agents' containers, behind docker-gate"), `SECURITY.md` (same in its scope list, with `docker-gate/` added), `tests/test_stack.py` (`DocsTests`: the how-to exists and README links it)

- [ ] **Step 1: Write the failing test** `DocsTests.test_docker_how_to_linked` → FAIL; then write the how-to. It covers:
  - switching on, then `make up`;
  - what asks, what passes and what is refused (the spec's table, shortened);
  - testcontainers;
  - a private CA (mount it into `dind` at `/stack-ca.d/` in `compose.override.yaml`);
  - repo trees through `agent-mounts.yaml`;
  - switching off: `dind_data` stays until `docker volume rm`.

  Run the test → PASS.

- [ ] **Step 2: End to end** on this machine with a backup of `.env`:
  1. Set `DOCKER_FOR_AGENTS=on` and run `make up`.
  2. In `claude-2`, run `docker pull alpine`; the inbox shows "claude-2 … pull alpine". Allow it; the pull completes.
  3. Run `docker run --rm -v "$PWD":/src alpine touch /src/.dind-probe`. One ask; afterwards the file belongs to `HOST_UID`. Delete it.
  4. `docker run --privileged alpine` is refused without an ask.
  5. Run `docker pull busybox` and deny it; the CLI prints the reason.
  6. Run `docker build -t probe .` in a scratch dir; there is one ask.
  7. Set `DOCKER_FOR_AGENTS=off` and run `make up`. `docker compose ps` shows no `dind` or `docker-gate`.
  8. Restore `.env`.

  Record the results in the commit body.

- [ ] **Step 3: Commit** `docs: how agents use Docker through the gate`, then rebase. Push only when the user asks.
