# Docker for the agents, with every download and start approved

Date: 2026-12-02 · Status: draft

## Intent

Agents should be able to use Docker (`docker pull`, `run`, `build`, `compose`,
testcontainers) without getting the host's Docker. It is an opt-in switch: a
stack that does not turn it on looks exactly as today. When it is on, every
download and every new container waits for the user's approval in the broker
inbox (web UI, stackctl Inbox tab, phone push), the same way Claude Code's
permission prompts already do.

## Goals

- One switch in `.env` turns Docker for the agents on or off.
- Agents use the normal Docker CLI; `DOCKER_HOST` points at a gate.
- The gate asks the user before: image pull, image build, container create,
  exec into a container. Reads (`ps`, `inspect`, `logs`, `images`, events) and
  stop/kill/remove pass without asking.
- Things that would leave the Docker daemon are refused outright, approved or not.
- The host's Docker socket is never mounted into any container.

## Non-goals

- Per-agent isolation inside Docker: the agents share one daemon and can see and
  stop each other's containers. (Labelling and filtering by agent can come later.)
- The local-model agent (`claude-local-1`, `local-net`, no route out) gets no Docker.
- Registry logins and private registries.
- Rootless or Sysbox runtimes.

## Anti-goals

- An approval path that a container can approve for itself, or that an agent can
  get around by talking to the daemon directly.
- Breaking the "no container gets the Docker socket" rule (README, SECURITY.md).
- Changing anything for stacks that leave the switch off.

## Constraints found in the project

- `scripts/agents-config.py` writes the agents `claude-1` … `claude-N`
  (`AGENT_COUNT`, up to 64) into `compose.agents.yaml` and owns `COMPOSE_FILE`
  in `.env` (`compose_files`); a hand-edited `COMPOSE_FILE` would be rewritten.
- `agent-mounts.yaml` (per site, ignored by Git) holds extra mounts for every
  `claude-N`; `agents-config.py` already copies its folders into `qemu-mcp` and
  passes their targets as `QEMU_ROOTS` (`qemu_text`).
- The broker's `/hook` already turns a `PermissionRequest` into an inbox item and
  blocks the HTTP request until it is answered (`broker/main.go`, `handleHook`,
  `block`); answers come wrapped in `hookSpecificOutput` with `{"behavior":"allow"}`
  or `{"behavior":"deny","message":…}`. Permission items have no timeout of their
  own (`maxWait` 0); when the caller closes the request the item is removed.
- Agents are on `mcp-net` with hostnames `claude-<n>`; services run with
  `no-new-privileges`.
- Repositories are bind-mounted into the agents from `SHARED_REPOS_DIR` at
  `REPOS_TARGET` (default `/home/<user>/src/repos`).

## Approaches considered

- **A. Gate in front of a separate `docker:dind` daemon (picked).** The daemon is
  privileged but reachable only by the gate (TLS client certs); a filter bug is
  contained in the dind container, not the host.
- **B. Gate in front of the host socket.** No privileged container, but the gate
  holds host root and the filter is the only barrier; breaks the stack's rule.
- **C. Sysbox runtime per agent.** Best isolation, but needs host install and gives
  no single place to approve each pull or start, which is the point.

## Design

### The switch

`DOCKER_FOR_AGENTS=on` in `.env` (default `off`, documented in `.env.example`,
so stackctl's Env tab shows and edits it). `scripts/agents-config.py` (run by
`setup.sh` and `make up`) acts on it:

- `compose_files` adds `compose.docker.yaml` to `COMPOSE_FILE` when on and takes
  it out when off;
- `compose.agents.yaml` gets, when on, the Docker additions per `claude-N`
  (network and environment, below), and for `dind` and `docker-gate` the
  folders of `agent-mounts.yaml`, as `qemu_text` does for `qemu-mcp`.

Compose reads `COMPOSE_FILE` itself, so `make`, the scripts, stackctl's host
worker and plain `docker compose` all see the same set. Off, nothing below exists.

### Services (in `compose.docker.yaml`)

- **`dind`** — `docker:<pinned>-dind`, `privileged: true`, TLS on 2376 with
  certs generated into a volume (`DOCKER_TLS_CERTDIR`). Data in a `dind_data`
  volume so pulled images survive restarts. The shared repos are bind-mounted at
  the same `REPOS_TARGET` path, and the folders of `agent-mounts.yaml` at their
  agent paths, so `docker run -v $PWD:/src` from any repo tree works.
  Networks: `docker-net` (agents reach published container ports here) and a
  default egress network for pulls.
- **`docker-gate`** — new Go service in `docker-gate/` (style of `broker/`).
  Listens on plain TCP 2375 on `docker-net`; forwards to `dind:2376` with the
  client cert, which only it mounts. Talks to the broker on `mcp-net` with its own
  token. `no-new-privileges`, read-only root.
- **Agents (every `claude-N`, never `claude-local-N`)** — join `docker-net`; get
  `DOCKER_HOST=tcp://docker-gate:2375` and
  `TESTCONTAINERS_HOST_OVERRIDE=dind`, `TESTCONTAINERS_RYUK_DISABLED=true`. The agent image always contains the
  Docker CLI with the buildx and compose plugins (harmless without `DOCKER_HOST`).

Agents can reach `dind`'s published ports but not its API: it requires a client
cert only the gate has.

### What the gate does per request

| Request | Action |
|---|---|
| `GET`/`HEAD` anything; `_ping`; events | pass |
| container stop/kill/restart/remove/wait/attach/logs, network & volume create/remove, image remove/tag | pass |
| `POST /images/create` (pull) | ask: image and tag, agent |
| `POST /build` (classic builder) | ask: tag, Dockerfile `FROM` lines when readable from the context tar |
| BuildKit: `/session` and `/grpc` upgrades | ask once per build: agent and tag/target where the request shows them; approval covers that connection, including the base-image pulls inside it (not asked one by one) |
| `POST /containers/create` | check the refuse list, then ask: image, command, mounts, published ports, user, agent |
| `POST /containers/{id}/start` | pass when the gate approved that container's create; otherwise ask |
| `POST /containers/{id}/exec`, `PUT /containers/{id}/archive` | pass into a container the gate approved; otherwise ask: container, command |
| `POST /containers/prune`, `/images/prune`, `/volumes/prune`, `/networks/prune` | pass (cleanup without Ryuk) |
| `POST /containers/{id}/update`, `/plugins/*`, `/swarm/*`, `/secrets`, `/configs`, `/services` | refuse |
| anything else | refuse (allow-list, not deny-list) |

**Refused at create, never asked:** `Privileged`; `NetworkMode`, `PidMode`,
`IpcMode`, `UTSMode`, `UsernsMode`, `CgroupnsMode` set to `host`; `CapAdd`;
`Devices`, `DeviceRequests`, `DeviceCgroupRules`; `SecurityOpt` containing
`unconfined`; bind mounts (in `Binds` or `Mounts`) whose source is not under one of
`DOCKER_BIND_ROOTS` (the gate's environment, written by `agents-config.py`:
`REPOS_TARGET` plus the `agent-mounts.yaml` folder targets, `:`-separated, like
`QEMU_ROOTS`). Named volumes and tmpfs are fine. The same checks apply to
exec (`Privileged`) and to `POST /build` options (`networkmode=host`).

**Ways around the bind check, and what closes them** (decided with the user
after Task 3):

- *Disguised binds.* A `local` volume with `o=bind` or `device=` is a bind mount
  under another name. The create check refuses such `VolumeOptions`, and
  `POST /volumes/create` gets the same check (refused on match).
- *Symlinks in a repo.* A link inside a root can point anywhere in dind, and
  privileged dind has the host's `/dev`, its own socket and its TLS keys.
  Mitigations: dind listens on TCP only (`--host=tcp://0.0.0.0:2376`, no unix
  socket); the gate has the roots mounted read-only at the same paths, resolves
  every bind source with `filepath.EvalSymlinks` and refuses unless the
  resolved path is still under a root, at create and again right before it
  forwards the start. A missing path is refused.
- *Residual risk, accepted for now:* an agent that swaps a link between the
  gate's start check and dind's mount can still win that race. Closing it is
  a follow-up: a spike on rootless dind (`docker:dind-rootless`), where the
  daemon and its containers have no host root to reach.

**Files in the repos.** When a create bind-mounts a path under
`DOCKER_BIND_ROOTS` and sets no `User`, the gate sets `User` to
`HOST_UID:HOST_GID`, so files written into the repos stay the user's. An
explicit `--user` other than root is kept and shown in the approval.

**Root never touches the repos** (decided with the user after the final
review: dind is privileged without a user namespace, so root in a container is
root on the host's repo files, and a setuid file or git hook written there is
host root). A container that binds below a root, directly or through
`VolumesFrom`:

- is refused when it names root (`0`, `root`, `0:…`, `root:…`), without asking;
- runs as `HOST_UID:HOST_GID` when it names no user;
- always gets `no-new-privileges`, so a setuid file in its image gains nothing;
- shows `VolumesFrom` in the approval.

Exec into such a container is refused when it names root or a user other than
the container's own. File copies into it (`PUT …/archive`) are refused without
asking: the root daemon unpacks the tar itself, and `copyUIDGID` would not stop
device nodes or `security.capability` xattrs (decided with the user after the
fix-wave re-review; the agent has the repos mounted and copies there).

**The agents' `docker` command** is auto-allowed in Claude's permissions, so
it is a wrapper (`/usr/local/bin/docker`, first in `PATH`) that keeps the CLI on
the gate: no other hosts, contexts, configs or builders (`DOCKER_CONFIG` pinned
to a read-only config, the default builder only), only the buildx/builder
subcommands that build, read or prune, and local file outputs (`cp` out,
`build -o`, `save -o`, `--cidfile`, …) only inside the repos, never below a dot
folder. Local files the CLI reads and hands on (`cp` into a container, build
contexts, `-f`, `--build-context`, `--secret src=`, `--env-file`, `load -i`,
`import`, compose `-f`/`--env-file`) must be inside the repos and never below a
dot folder of HOME, but may be dot files inside a repo (the agent reads those
anyway; decided by the controller after fix wave 3); `--ssh` and secrets
from the environment are refused. `docker compose` asks in Claude first: the
managed settings add the ask rule `Bash(docker compose:*)`, which outranks the
`Bash(docker:*)` allow rule (decided with the user after the third re-review);
the wrapper refuses `compose` after a global option, which the rule would not
match. Because Claude Code matches rules against the command text, odd
spellings (`docker  compose`, `docker "compose"`, `docker $C`) would hit the
allow rule; a PreToolUse hook on Bash (`stack-docker-ask-hook`,
`agents/docker-ask-hook.py`, decided with the user after the fourth re-review)
returns "ask" for any command that mentions compose, names docker by a path,
gives docker a non-literal subcommand or feeds it through xargs, also in auto
mode; it never allows. `bypassPermissions` mode is not supported with Docker
for the agents (nothing asks there). The wrapper exports the physical `$PWD`,
so compose's default project name and `${PWD}` come from the folder a symlink
leads to. The compose check stays as an extra layer. Before every compose
subcommand except `ls`
and `version` (config included: it prints env files) the wrapper reads the
compose files compose will load (only `-f`, which must exist, or the default
names; `COMPOSE_*` settings in the environment or in any env file compose loads
are not supported for the agents and refused) and refuses `include:` and
`extends:` with `file:` (not supported for the agents; remote compose files are
refused too),
then runs `docker compose config` (same options, every profile; the
uninterpolated run first, with its errors hidden, so no env file is read before
its path passed) and refuses a `provider` (Compose runs it as a local program),
`models`, `build.ssh`, a local `cache_to`, secrets/configs from `environment:`,
and contexts, Dockerfiles, secret/config files, `env_file` and `label_file`
outside the repos or below HOME's dot folders; `compose watch` and `up --watch` are refused. The compose part
lives in `agents/docker-compose-check.sh`, sourced by the wrapper. An argument
form it cannot parse is refused. `docker login` and private registries are not
supported.

Left open in the wrapper, accepted (fix wave 3): the check-then-write race (a
symlink swap through an approved repo container can redirect a `docker cp` or
`build -o` write); the compose check-then-run race (about 65 to 140 ms between
the wrapper's `config` and the command: a compose file swapped in that window
can bring a provider again, a local program outside the gate); input
redirection (`docker load < file`, `import - < file`) is not seen; dot entries inside a copied or built tree (`cp ctr:/p/. <repo>/sub`
can place `sub/.git/…`); exec into an approved repo container can write anything
in the repos, `.git/hooks` too; shell redirection (`docker … > ~/file`) is not
seen by the wrapper, and whether `Bash(docker:*)` covers it is Claude Code's
decision; a folder in `agent-mounts.yaml` that contains a PATH folder lets
`docker cp` write there; the project `.env` is interpolated unseen (`include:` and `extends: file:`
are refused).

**testcontainers.** Supported: agents get `TESTCONTAINERS_RYUK_DISABLED=true`
(Ryuk needs the raw socket, which the refuse list blocks) and
`TESTCONTAINERS_HOST_OVERRIDE=dind`; leftovers are cleaned with prune, which
passes. Each container a test creates is still asked once; execs and file copies
into it are not, except that copies into containers that bind a repository are refused
(see above).

The gate must proxy hijacked/upgraded connections (attach, exec start, BuildKit
`/session`, `/grpc`) byte for byte after the decision.

### Asking the user

The gate posts to a new broker endpoint `POST /hook/docker` (own token,
`DOCKER_GATE_TOKEN`, generated by `setup.sh`), body: agent, action, summary,
detail. The broker creates a `permission` item with `Tool: "Docker"` and reuses
`block`; the existing Allow/Deny buttons and push work unchanged. "Allow always"
is not offered for Docker items.

The agent is identified by the request's source IP, reverse-resolved through
Docker's DNS on `docker-net` (it answers with the container name, e.g.
`marathon-claude-2-1.marathon_docker-net.`, from which the gate takes `claude-2`;
`claude-local-N` never matches); anything else is `unknown` and is
refused. Agents cannot forge it the way they could a header.

On deny the gate answers `403` with the user's reason in Docker's error JSON
(`{"message":"denied by <user>: …"}`) so the CLI prints it. The gate enforces
the timeout itself (`DOCKER_GATE_WAIT`, default 600 s): it closes its request to
the broker, which drops the inbox item, and answers 403 "not approved in time".
If the agent's CLI gives up first, the gate cancels its broker request the same way. While waiting the CLI simply hangs, which is how `docker pull`
already behaves on a slow registry.

## Decided with the user

- Approach A.
- Opt-in, off by default.
- Every download and start is approved by the user.
- BuildKit builds: ask once per build; base-image pulls inside it are covered.
- testcontainers is a goal: execs and file copies into approved containers
  pass (copies into containers that bind a repository are refused), prune passes,
  Ryuk is off.
- Repo bind mounts without a user run as `HOST_UID:HOST_GID`; explicit non-root users
  are kept and shown; root with a repo bind is refused (final review).

## Calls made by the author (open to correction)

- Switch is `DOCKER_FOR_AGENTS=on`, applied by `agents-config.py` (it owns
  `COMPOSE_FILE` and writes the agents).
- One daemon shared by all agents.
- Approval at create, not at start; a start of an approved container passes.
- Bind mounts allowed only under the shared repos path.
- Unanswered requests are denied after 10 minutes.
- Stop/remove/logs pass without asking; only things that download or run code ask.
- Allowed bind roots follow the agents' folders: `REPOS_TARGET` plus the folders
  in `agent-mounts.yaml`, mounted into `dind` at the same paths (the `qemu-mcp`
  pattern). Nothing to keep in step by hand.
- `dind` pulls through `DOCKER_REGISTRY` as `--registry-mirror` when it is not
  `docker.io`, and trusts the same extra CA the agents get.
- With the switch on, the agents' Bash tool limit is raised
  (`BASH_MAX_TIMEOUT_MS` = `DOCKER_GATE_WAIT` + margin) and the agent is told to
  give Docker commands a long timeout or run them in the background; otherwise
  Claude Code kills a waiting `docker pull` after 2 minutes. `Bash(docker:*)` is
  allowed in Claude's own permissions so one action asks once, at the gate.
- Docker approvals go to the broker inbox only, not to phei (a second
  integration; can follow).

## Left to the builder

- Go structure of `docker-gate`, how approved container IDs are remembered
  (in memory is fine; a gate restart just re-asks).
- Exact Docker API version handling (prefix `/v1.xx/` on every path).
- Tests: table tests for the request classifier and the refuse list; a broker
  test for `/hook/docker`; compose tests that the default stack has no `dind`,
  no `docker-gate`, no `DOCKER_HOST`, and that `compose.docker.yaml` mounts the
  Docker socket nowhere.
- Docs: a how-to `docs/how-to/let-agents-use-docker.md`; README and SECURITY.md
  lines saying the privileged `dind` exists only when switched on.
