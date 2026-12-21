---
type: Howto
title: "How do I let the agents use Docker?"
description: "Give the agents Docker without the host's Docker: switch on DOCKER_FOR_AGENTS, approve each pull, build and container start in the inbox, what passes and what is refused, testcontainers, a private CA, repositories from agent-mounts.yaml, the remaining risk, and switching it off."
tags: [howto, docker, dind, docker-gate, security, testcontainers]
aliases: [docker-in-docker, dind, docker-gate, DOCKER_FOR_AGENTS, DOCKER_HOST, testcontainers]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T19:30:00Z"}
sources:
  - {id: compose-docker, resource: ../../compose.docker.yaml, title: "The dind and docker-gate services, TLS-only API, networks and volumes"}
  - {id: gate-route, resource: ../../docker-gate/route.go, title: "Which Docker API requests pass, ask or are refused"}
  - {id: gate-policy, resource: ../../docker-gate/policy.go, title: "The refuse list, the bind checks and the root rule"}
  - {id: gate-inspect, resource: ../../docker-gate/inspect.go, title: "The start check and what makes a repository container"}
  - {id: gate-ask, resource: ../../docker-gate/gate.go, title: "Asking, the timeout, the BuildKit grants, the start limit and the refusals"}
  - {id: gate-main, resource: ../../docker-gate/main.go, title: "The gate settings and their defaults"}
  - {id: gate-agent, resource: ../../docker-gate/agent.go, title: "Which agent a request comes from"}
  - {id: gate-live, resource: ../../docker-gate/live.go, title: "The marathon.agent label and the read-only live port"}
  - {id: gate-volumes, resource: ../../docker-gate/volumes.go, title: "Which named volumes are an agent's own"}
  - {id: gate-images, resource: ../../docker-gate/images.go, title: "The gate's record of who built an image"}
  - {id: broker-live, resource: ../../broker/live.go, title: "/api/live/docker, passed on to the gate"}
  - {id: livepane, resource: ../../broker/webui/src/components/livepane.jsx, title: "The Docker tab of the live view"}
  - {id: broker-docker, resource: ../../broker/docker.go, title: "The inbox item for a Docker question"}
  - {id: wrapper, resource: ../../agents/docker-wrapper.sh, title: "The agents' docker command"}
  - {id: compose-check, resource: ../../agents/docker-compose-check.sh, title: "The compose project check before every compose command"}
  - {id: ask-hook, resource: ../../agents/docker-ask-hook.py, title: "The PreToolUse hook that makes disguised docker commands ask"}
  - {id: managed-settings, resource: ../../agents/managed-settings.json, title: "The ask rule for docker compose and the hook"}
  - {id: agent-image, resource: ../../agents/Dockerfile, title: "The read-only /etc/docker-agent config and /usr/local/bin first in PATH"}
  - {id: profile, resource: ../../agents/profile.sh, title: "/usr/local/bin first in PATH for login shells"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "The switch, the agents' Docker settings and the extra folders"}
  - {id: managed-claude, resource: ../../agents/managed-CLAUDE.md, title: "What the agents are told about Docker"}
  - {id: env-example, resource: ../../.env.example, title: "DOCKER_FOR_AGENTS and DOCKER_GATE_WAIT"}
  - {id: design, resource: ../../notes/superpowers/specs/2026-12-02-docker-in-docker-design.md, title: "The Docker-in-Docker design"}
---

# How do I let the agents use Docker?

With one switch the agents get Docker: `docker pull`, `run`, `build`, `compose` and
testcontainers work as usual. They do not get the host's Docker. Their commands go to
`docker-gate`, which asks you in the inbox (web UI, stackctl's Inbox tab, a push to your phone)
before every download and every new container, and forwards to a Docker daemon of the stack's
own, `dind` (Docker-in-Docker).[^design]

```mermaid
flowchart LR
  A[Agent claude-N] -- "DOCKER_HOST tcp://docker-gate:2375" --> G[docker-gate]
  G -- "asks: POST /hook/docker" --> B[session-broker inbox]
  G -- "TLS client certificate, on dind-api" --> D[dind, privileged]
  A -- "published ports, dind:port" --> D
  R[(Shared repositories)] --- A
  R --- D
```

Only `docker-gate` holds the client certificate for `dind`'s API, and only `docker-gate`
shares `dind-api`, the network that API listens on. The agents reach the ports of the
containers they started (`dind:<port>`, on `docker-net`), not the daemon.[^compose-docker]

# How do I switch it on?

1. In `.env`, set `DOCKER_FOR_AGENTS=on`, or in stackctl's Env tab. The web UI's **Settings**
   page shows it but does not change it: it decides what the host runs.[^env-example]
2. Run `make up`.

`make up` runs `scripts/agents-config.py`, which adds `compose.docker.yaml` to `COMPOSE_FILE`,
writes `DOCKER_GATE_TOKEN` into `.env`, gives every `claude-N` the network `docker-net` and
`DOCKER_HOST=tcp://docker-gate:2375`, and starts `dind` and `docker-gate`. The local-model
agents (`claude-local-N`) get no Docker.[^agents-config]

The agents' Bash tool may then wait up to 15 minutes, since an approval can take up to
`DOCKER_GATE_WAIT` seconds (default 600).[^gate-main] Their instructions tell the agent to give Docker commands
a long timeout or run them in the background.[^managed-claude] Keep `DOCKER_GATE_WAIT` at about 880 or below:
Claude Code's Bash tool stops a command after 900 seconds, so a longer wait only lets a foreground
command die before your answer counts (a command in the background is not cut off).

# How do I watch the containers?

Open the agent's conversation and its live view (the panel button at the top right), tab
**Docker**. It lists the containers the agent created, running ones first, with state, image,
ports and status, and shows the chosen one's log live. **All agents' containers** shows every
agent's.[^livepane] See [Use the web UI from your phone](use-the-web-ui-from-your-phone.md#how-do-i-watch-the-browser-vms-and-containers-beside-the-conversation).

docker-gate labels every container it creates with `marathon.agent=<agent>`, over any label of
that name the agent set, and the view lists only containers with that label: what someone made
in dind some other way does not show.[^gate-live] The broker reads the list and the logs from the gate's
second port, 2380 (`DOCKER_GATE_LIVE_LISTEN`), with `DOCKER_GATE_TOKEN`, which the agents do
not hold; that port only reads (`/live/containers`, `/live/logs`) and passes nothing else to
dind.[^broker-live]

# What asks, what passes, what is refused?

| Request | What happens |
|---|---|
| Reads: `ps`, `inspect`, `logs`, `images`, events | Passes[^gate-route] (about a container: only the agent's own, see below) |
| Stop, kill, pause, rename, remove a container of the agent's own; create, inspect or remove a volume of its own; prune | Passes. A container, network, volume or image prune removes only what carries the agent's `marathon.agent` label; `docker volume ls` lists only its own volumes |
| Remove an image | Passes for an image the agent built and for a pulled one; refused for one another agent built; asks for one whose builder is unknown (see [Images](#images-and-volumes-between-agents)) |
| Restart a container | Like a start, below |
| Create a network (`bridge` driver only), remove one, `docker network connect` and `disconnect` | Passes for the agent's own networks and containers |
| `docker tag` | Asks: which image gets which name, who built it, and which image the name held before. A tag could give an agent's own image the name of one you know. Refused when the image, or the image the name held, is another agent's build |
| `docker pull` | Asks: image, tag, agent[^broker-docker] |
| `docker load` | Asks |
| `docker build` (BuildKit, the default) | Asks. One approval covers at most 8 more BuildKit connections of the agent, within 2 minutes of the approval, and within that only while one is open or for 10 s after the last closes[^gate-ask]. The base-image pulls inside are covered. The question shows no image tag or `FROM` lines: the gate cannot see inside BuildKit's traffic |
| `docker build` (classic builder) | Asks per build: tag, the Dockerfile's `FROM` lines when readable, a remote context, the network, the build args. Refused when a tag would take the name of another agent's image; the image gets the `marathon.agent` label |
| `docker run`, `docker create` | Checks the refuse list, then asks: image with its short ID and who built it (another agent's build or an image of unknown origin is named in the question's first line), new named volumes, command, mounts (read-only ones marked), `--volumes-from`, tmpfs, a read-only root filesystem, every namespace mode (`--network`, `--pid`, `--ipc`, ... `container:<name>` too), cgroup parent, sysctls, security options, published ports, networks, the names of the environment variables (not their values), user, agent |
| Starting or restarting a container the gate approved | Passes up to 5 times a minute per container, then asks again; any other start or restart asks |
| `docker exec`, `docker cp` into a container the gate approved | Passes; into any other asks. `docker cp` into a container that mounts a repository is refused, exec see below |
| `docker update`, plugins, swarm, secrets, configs, services, anything not listed | Refused |

Refused at once, without asking you:[^gate-policy]

- `--privileged`, `--cap-add`, `--device`, GPUs, a `--security-opt` that loosens confinement
  (such as `seccomp=unconfined`; `no-new-privileges` is fine), changed masked or read-only paths;
- `--network host`, `--pid host`, `--ipc host`, `--uts host`, `--userns host`, `--cgroupns host`;
  `docker build --network host`; `docker exec --privileged`;
- a bind mount from outside the repositories and the folders of `agent-mounts.yaml`; a bind
  source with a symlink anywhere in its path below those folders, even one that points inside
  them (mount the folder the link leads to instead); a path that does not exist;
- a volume that is a bind mount under another name (`local` driver with `o=bind` or `device=`),
  at `docker volume create` and in `docker run --mount`;
- a restart policy (`--restart`) on a container that bind-mounts a repository or uses
  `--volumes-from`: such a container could restart later, past the gate's check;
- a network driver other than `bridge` (`macvlan`, `ipvlan` and the like reach your LAN
  directly);
- root in a container that mounts a repository, see below;
- anything about a container, exec or network of another agent: it answers `No such
  container`, as if it did not exist. That covers `--volumes-from`, `--pid`, `--ipc` and
  `--network container:<name>` naming another agent's container;
- a named volume of another agent, or one without an owner, in `-v name:/path` or `--mount`;
  `docker volume inspect` or `rm` of another agent's volume (`no such volume`); `docker volume
  create` with a name another agent's volume holds; a `marathon.agent` label set on a volume in
  `--mount`;
- deleting or tagging an image another agent built, and a tag (or a classic build's `-t`) that
  would take the name of one;
- `docker cp` into a container that mounts a repository (see below).

## Root never touches the repositories

`dind` is privileged and has no user namespace: root in one of its containers is root on your
host's files. A setuid binary or a git hook that root writes into a repository would be host
root the next time you use it. So a container that bind-mounts a repository, takes the
volumes of another container (`--volumes-from`), or joins another container's PID or IPC
namespace (`--pid container:<name>`, `--ipc container:<name>`: root there reaches the other
container's files through `/proc/<pid>/root`); the last two count as mounting one whatever they
name:

- runs as your host user (`HOST_UID:HOST_GID`) when it names no `--user`, so the files it writes
  are yours;
- is refused, without asking, when `--user` is root (`0`, `root`, `0:<group>`, `root:<group>`)
  or a name: a name can mean uid 0 in the image, which the gate cannot see. Give a number
  other than 0 (`--user 1000:1000`); a root group alone (`1000:0`) is fine;
- always runs with `no-new-privileges`, so a setuid file in its image gains nothing;
- takes `docker exec` only as its own user: `-u 0`, `-u root` and any other user are refused;
- takes no `docker cp` into it, without asking. `dind`'s root daemon unpacks the archive
  itself, and even with the files owned by your user it would create device nodes and file
  capabilities (`security.capability`) in your repository. The agent has the repositories
  mounted, so it copies there directly. `docker cp` out of such a container, and into one that
  mounts no repository, work as before.

A container that mounts no repository may still run as root. A repository container from
before this rule (running as root or without `no-new-privileges`) is not started again and
takes no exec: remove it and create it anew.[^gate-inspect]

## What does the agent see?

Each refusal is a `403` in Docker's error format, so the CLI prints it:

| Message | Meaning |
|---|---|
| `denied` or `denied: <your reason>` | You chose Deny |
| `… is not allowed`, `… is not allowed through docker-gate`, `… outside the allowed roots` | The refuse list, without asking |
| `not approved in time` | Nobody answered within `DOCKER_GATE_WAIT` seconds; the inbox item is gone |
| `docker: … only talks to docker-gate`, `… builds go to docker-gate's daemon` | The agent's `docker` command refused `-H`, `--context`, another builder or `DOCKER_HOST`; see below |
| `docker: … writes local files only inside the repositories`, `… starts with a dot` | The agent's `docker` command refused a file it would write (`docker cp`, `-o`, `--cidfile`, …); see below |
| `copying files into container … is not allowed: it mounts the repositories` | `docker cp` into a repository container; copy into the repository directly |
| `docker: Docker for the agents is off` | The switch is off |
| `could not ask the user` | The broker was not reachable |

While the gate waits for you, the CLI waits too, as on a slow registry. "Allow always" is not
offered for Docker items.

# Does testcontainers work?

Yes. Every agent has `TESTCONTAINERS_RYUK_DISABLED=true` (Ryuk needs the raw Docker socket,
which the refuse list blocks) and `TESTCONTAINERS_HOST_OVERRIDE=dind`, so tests reach their
containers' ports on `dind`.[^agents-config] Each container a test creates is asked once; the execs and file
copies into it are not, except that copies into a container that binds a repository are refused.
Without Ryuk, nothing removes the containers after a test run: clean up
with `docker container prune`, which passes.

# Pulls through a private CA or registry mirror

`dind` pulls through `DOCKER_REGISTRY` as a registry mirror when that is not `docker.io`. When
the registry or a proxy uses a certificate of your own CA, mount the CA into `dind` at
`/stack-ca.d/` in `compose.override.yaml`; every `*.crt` there is trusted on the next start:

```yaml
services:
  dind:
    volumes:
      - /usr/local/share/ca-certificates/company-ca.crt:/stack-ca.d/company-ca.crt:ro
```

Then `make up`. To pick up a changed CA later, recreate `dind`
(`docker compose up -d --force-recreate dind`).

The `dind` image itself also comes through `DOCKER_REGISTRY`. Some pull-through caches only
carry the images they were set up for and have no `docker` image; `make up` (or `docker compose
pull`) then stops with `…/docker@sha256:… not found` or `repository …/docker not found`. Pull
`dind` from Docker Hub instead: set `DIND_REGISTRY=docker.io` in `.env` and run `make up`. It
replaces `DOCKER_REGISTRY` for the `dind` image alone, in both services that run it (`dind`
and `dind-certs`), and the digest `compose.docker.yaml` pins still applies, so the next update
of marathon brings its new `dind` as usual.

A Harbor registry usually still has the image, in its Docker Hub proxy project rather than at
the top: `<registry>/<proxy project>/library/docker:28-dind@sha256:…`, for example
`registry.example.com/dockerhub/library/docker`. Harbor reads the first part of the path as the
project, so `<registry>/docker` asks for a project named `docker`. To keep pulling through your
cache, set `DIND_REGISTRY` to the path up to `library`, for example
`DIND_REGISTRY=registry.example.com/dockerhub/library`.

The containers the agents start still pull through `DOCKER_REGISTRY` as a mirror; when the
cache lacks an image, `dind` falls back to Docker Hub by itself.

# Repositories outside the shared folder

`docker run -v "$PWD":/src` works from any folder of the shared repositories
(`SHARED_REPOS_DIR`, in the agents at `REPOS_TARGET`). Folders you mount into the agents through
`agent-mounts.yaml` work the same way: `agents-config.py` mounts them into `dind` at the same
path, and read-only into `docker-gate`, which uses them to resolve symlinks, and adds them to
`DOCKER_BIND_ROOTS`. Files in `agent-mounts.yaml`, such as a kubeconfig, are not passed on.
After a change to `agent-mounts.yaml`, run `make up`.

# How is it protected, and what is left?

- **No host Docker.** No container gets the host's Docker socket. `dind` is the stack's only
  privileged container and exists only with the switch on.
- **No direct way to the daemon.** `dind` listens on TCP with TLS only and no unix socket,
  and only on `dind-api`, a network it shares with `docker-gate` alone. A one-shot service,
  `dind-certs`, makes the certificates: the client certificate and key go into a volume only
  `docker-gate` mounts, the CA key into one only `dind-certs` mounts. Neither is ever in
  `dind`'s filesystem, so a container that wins the symlink race below finds no key there to
  take.
- **Who asks.** The gate tells the agents apart by their address on `docker-net`, which Docker's
  DNS turns into the container name. An agent cannot claim to be another one; any other caller
  is refused.[^gate-agent]
- **Bind sources.** The gate refuses a bind source with a symlink in any part of its path
  below the allowed folders, or that is missing, at create and again before it forwards every
  start and restart. Starts and restarts of an approved container pass at most 5 times a
  minute before the gate asks again, so a race cannot be retried for free.
- **Agents apart.** A container belongs to the agent that created it (the `marathon.agent`
  label the gate sets). Every request about a container, an exec instance or a network
  connection is checked against it, and approvals count only for the agent that got them.
  Named volumes carry the same label; images are judged by the gate's own record of who built
  them,[^gate-images] see [Images and volumes between agents](#images-and-volumes-between-agents).
- **Root never touches the repositories**, as above.
- **Only docker-gate's daemon, and no files outside the repositories.** Claude Code lets the
  agents run `docker` without asking (`Bash(docker:*)`). The `docker` they run is a wrapper
  (`/usr/local/bin/docker`, first in `PATH`, so a `docker` in `~/go/bin` does not shadow it) in
  front of the real CLI.[^wrapper][^agent-image][^profile] Without it, the rule would let an agent reach any Docker daemon its SSH
  keys reach (`docker -H ssh://host`), run a CLI plugin it wrote into `~/.docker/cli-plugins`, or
  have `docker cp` write into `~/.claude`, all without a question. The wrapper:
  - refuses `-H`/`--host`, `-c`/`--context`, `--config`, `docker context`, a set
    `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `BUILDX_CONFIG` or `BUILDX_BUILDER`, and a `DOCKER_HOST`
    other than `tcp://docker-gate:2375`;
  - points the CLI at a read-only config baked into the image (`/etc/docker-agent`, an empty
    `config.json`): no plugins, aliases or extra plugin folders of the agent's own, and no
    `docker login`. The agents pull public images (through `DOCKER_REGISTRY` when set); private
    registries are not supported. `docker login`, `logout` and `trust` are refused. buildx and
    compose, which come with the image, work;
  - builds only on the default builder (`dind` through the gate): `docker buildx` and
    `docker builder` `install`, `uninstall`, `create`, `use`, `rm`, `stop`, `dial-stdio`,
    `bake`, `inspect` with a name or `--bootstrap`, and any subcommand other than `build`, `ls`,
    `du`, `prune`, `version`, `imagetools`, `inspect` and `history` `ls`/`inspect`/`logs`/`rm`
    are refused; so is `--builder` in `build`, `buildx`, `builder`, `image build` and `compose build`/`up`
    (`docker compose exec svc tool --builder x` passes).
    buildx gets a state folder made for each call, so a builder file written there beforehand
    is never read;
  - lets the CLI write local files only inside the repositories and the folders of
    `agent-mounts.yaml` (`DOCKER_BIND_ROOTS`, read from the agent's own environment at start),
    never below a file or folder whose name starts with a dot (`.git`, `.claude`, `.env`) and
    never below a dot folder of the agent's home. That covers `docker cp`/`container cp` and
    `compose cp` out of a container, `-o`/`--output` of `build`, `buildx build` and
    `image build` (a path, or `dest=` of `type=local`, `tar`, `oci` or `docker`),
    `--cache-to type=local,dest=`, `save -o`, `export -o`, `compose config -o`,
    `compose export -o`, `--cidfile`, `--iidfile` and `--metadata-file`. An output that
    gets a whole folder of files it cannot see (a local build output, `docker cp ctr:/dir/. dest`)
    must not be the top of a repository or a root: name a subfolder. `-` (stdout) is fine.
    An option form the wrapper cannot parse (quotes in `-o`, `-xo` with an unknown `-x`,
    unknown `docker cp` or compose options) is refused.
  - lets the CLI read local files it hands to the daemon, a build or a container only inside
    the repositories and never below a dot folder of the agent's home (`~/.ssh`, `~/.claude`,
    `~/.docker`): the source of `docker cp`/`container cp`/`compose cp` into a container (`-` is
    fine), the build context, `-f`/`--file` (`-` and URLs are fine), `--build-context` (images,
    targets and URLs are fine, `oci-layout://` is refused), `--secret` `src=` (a secret from the
    environment, `env=` or one without `src=`, is refused), `--cache-from type=local,src=`,
    `--policy filename=`, `--env-file` and `--label-file` of `run`, `create` and `exec`,
    `--security-opt seccomp=`, `docker load -i`, `docker import` (URLs and `-` are fine), and
    for compose `-f`, `--env-file`, `--project-directory`, `run --env-from-file`, the `.env`
    compose reads and the `compose.yaml` it finds on its own.
    `--ssh` is refused: it would hand the build the agent's SSH keys. Dot files inside a
    repository may be read (`--env-file .env`, `env_file: .env`, `.devcontainer/Dockerfile`):
    the agent reads them anyway;
  - **`docker compose` asks in Claude first.** `agents/managed-settings.json` has the ask rule
    `Bash(docker compose:*)`,[^managed-settings] which outranks the `Bash(docker:*)` allow rule: every compose
    command shows up as a normal permission question with the whole command, and the gate's own
    questions (pulls, builds, new containers) follow after you allow it. The rule only matches a
    command that starts with `docker compose`, so the wrapper refuses `compose` after a global
    option (`docker -D compose …`). Claude Code matches that rule against the command text, so
    `docker  compose` (two spaces), `docker "compose"` or `docker $C` would slip past it to the
    allow rule. A PreToolUse hook on Bash (`stack-docker-ask-hook`), a text heuristic on top of
    the wrapper, makes such commands ask: any command that mentions compose in any spelling
    as a word of its own (not inside a name such as `compose.yaml`, `compose*.yaml` or
    `COMPOSE_FILE`, so `grep`, `cat` and `git diff` on the compose files do not ask), names docker by a path (`/usr/bin/docker`), has the word docker followed by something other
    than a plain word after a single space (wherever it stands: in `if`/`while`/`case` bodies,
    behind `timeout`, `stdbuf` or a redirect), or feeds docker its arguments through `xargs`
    asks, also in auto mode. docker on its own (`command -v docker &&`, `-- docker | head`) or
    before a path (`ls docker docker/*`) does not, and neither does the text of a quoted heredoc
    that `cat`, `tee`, `git`, `python3` or `node` reads as data, such as a commit message, unless
    the command names a shell, `eval` or `source` anywhere. The hook reads the code of
    context-mode's `ctx_execute` (in any language) and `ctx_batch` the same way, since that
    plugin runs code past the Bash rules. The hook never allows anything.[^ask-hook] A command that does not start with
    docker (an obfuscated `sh` pipeline, say) is not covered by `Bash(docker:*)` at all; in auto
    mode the auto-mode classifier decides it instead of a prompt. In
    `bypassPermissions` mode nothing asks, so that mode is not supported with Docker for the
    agents. The compose check below stays as an extra layer;
  - checks a compose project before every compose subcommand except `ls` and `version`
    (`docker compose config` itself reads env files and prints them; an unknown subcommand is
    refused). Compose files come only from `-f` (the file must exist; with `--project-directory`
    a relative one is refused) or the default `compose.yaml` and its override found on its own.
    `COMPOSE_*` settings (`COMPOSE_FILE`, `COMPOSE_ENV_FILES`, `COMPOSE_PROJECT_DIRECTORY`,
    `COMPOSE_PATH_SEPARATOR`, and `COMPOSE_BAKE`) in the environment are refused, and so is any env file compose
    would load (the project's `.env`, every `--env-file`) that mentions `COMPOSE_`: those
    settings are not supported for the agents (use `-f`). It reads those compose files and
    refuses a project that uses `include:` or `extends:` with `file:`: those pull in more
    files and env files unseen, so they are not supported for the agents. A remote compose file
    (`oci://`, git) is refused for the same reason. Then it runs `docker compose config` with
    the same options and every profile, first without interpolation (that run names the env
    files without reading them, and its errors are not shown), and refuses a service with a `provider` (Compose runs its `type` as a program in the agent,
    outside the gate), `models`, `build.ssh`, `build.cache_to` to a local folder, secrets or
    configs from `environment:`, and a build context, Dockerfile, additional context,
    `cache_from` `src=`, secret or config `file:`, `env_file` or `label_file` outside the
    repositories or below a dot folder of the agent's home. A project that `config` cannot resolve is refused, and
    so is `-f -` (stdin). `docker compose watch` and `up --watch` are refused: watch syncs local
    folders into containers.[^compose-check]

  Calling `/usr/bin/docker` directly is not covered by the rule, so Claude Code asks you first, as
  for any other command.
- **No host networking in builds.** `dind` switches BuildKit's `network-host` entitlement off,
  so `RUN --network=host` fails.

**The remaining risk, accepted for now:** an agent that swaps a symlink in a repository between
the gate's last check and the moment `dind` mounts it can still win that race and bind-mount
another path of `dind` into a container: runc resolves the path again when it mounts, after
the gate looked. The gate's checks only narrow the window. What the container gets is `dind`'s
filesystem, and it runs as your user with `no-new-privileges` (it mounts a repository). It
gets neither the client key nor the CA key, which are not there. It can read what is readable
in `dind`'s filesystem (other containers' image layers, the server key) and write where your
user may. You still approved that container in the inbox, but the question showed the harmless
path. Only switch Docker on for agents whose work you would trust with that. Closing the gap is
a follow-up (a rootless `dind`).

Also left, by design:

- Approved containers reach what `dind` reaches through its way out (`dind-egress`): the
  internet, your LAN and the host's published ports.
- One approved BuildKit connection that an agent keeps open can still carry several builds
  (solves) through a client of its own. The gate counts connections, not solves: the solves
  are gRPC calls inside an HTTP/2 stream, and telling them apart would need an HTTP/2 and
  HPACK decoder in the gate, which has no dependencies and does not parse that traffic. A
  count of HTTP/2 streams would be small to add but counts every call (workers, status,
  solves) and so bounds nothing a user can reason about. The gate no longer lets new
  connections in after 2 minutes; what one held connection builds is still credited to that
  agent (below).

Left open in the wrapper, accepted:

- **Check, then write.** The wrapper checks a local output path, then the CLI writes it. An
  agent that wins a symlink swap in between (for example through an approved container that
  mounts the repository) can still redirect a `docker cp` or `build -o` write.
- **The physical working folder.** The wrapper hands every docker command the physical
  folder as `$PWD` (it resolves symlinks first). Run from a symlinked folder, compose then
  takes its default project name and `${PWD}` in compose files from the folder the link
  leads to, not from the link's name.
- **Check, then run, for compose.** Between the wrapper's `docker compose config` and the real
  command lie about 65 to 140 ms. An agent that swaps the compose file in that window (from a
  background process) gets the swapped file run, which can bring a provider again (a service
  `provider` is a local program run in the agent, outside the gate, without a question).
- **Dot entries inside a tree.** The wrapper sees the folder a copy or build output lands in,
  not the names inside it: `docker cp ctr:/p/. <repo>/sub` can place `sub/.git/…`, and a copy
  or build context that contains `.env` sends it along.
- **Exec into an approved repository container** can write anything in the repositories,
  `.git/hooks` too.
- **Shell redirection** (`docker … > ~/file`) is done by the shell, not the wrapper. Whether
  Claude Code's `Bash(docker:*)` rule covers a command with a redirect is Claude Code's
  decision. Input redirection is not seen either: `docker load < file` and
  `docker import - < file` send any file the agent can read to the daemon.
- **A PATH folder in `agent-mounts.yaml`.** A site that lists a folder containing a PATH folder
  of the agents (or such a folder itself) lets `docker cp` write there.
- **Files compose reads on its own:** the `.env` of the project folder (it must be in the
  repositories, but its values are interpolated unseen). `include:` and `extends:` with
  `file:` are refused, as above.

The agents share one daemon: `docker ps` and `docker images` list everything, but an agent
can act only on its own containers and volumes, and change only its own and pulled images.

## Images and volumes between agents

**Volumes.** `docker volume create` and a container create that names a missing volume
(`-v cache:/cache`, `--mount type=volume,src=cache`) make the volume with the
`marathon.agent` label; the gate creates such a volume itself, after you allowed the
container, and the question lists it as `new volume`. Only that agent may mount, inspect or
remove it; `docker volume ls` and `docker volume prune` see only its own.[^gate-volumes] Anonymous volumes
(from an image's `VOLUME`, or `-v /path`) and volumes from before this change have no owner:
no agent can mount or inspect them, any agent can remove one, which the daemon refuses while a
container still uses it. A volume prune therefore never removes anonymous volumes; `docker rm
-v` and `--rm` do.

**Images.** An image's labels cannot say who made it: a Dockerfile sets any label, base images
pass theirs on, and the gate cannot add one to a BuildKit build. So the gate keeps its own
record by image ID. Every pull, import, load, classic build and BuildKit connection it let
through is a producer while it runs; an image ID the gate sees for the first time belongs to
the producers that ran since it last looked (two agents building at once both own it; then
neither may delete it alone).

- Pulled images are shared: any agent may run, tag or delete them, as anyone can pull them
  again.
- An image an agent built (or loaded, or imported) only that agent may delete or tag, and no
  one else's tag or classic `-t` may take its name.
- Push is refused for all images.
- The create question names who built the image (`built by claude-1 (another agent)`), so an
  image that took the name of one you know (`alpine:3.20`) does not pass for it; if the name
  points at another image by the time you answer, the create is refused.
- The record lives in the gate's memory. After a restart of `docker-gate`, images already
  there have no known origin: those with a registry digest count as pulled; for the others
  (`made locally by an unknown agent`) a removal asks you, and the create and tag questions
  name them.
- Not covered: a BuildKit build's `-t` can still move any name, the other agent's image
  included (the gate cannot see the tag); the create question then shows the new image's
  builder. The `marathon.agent` label on images only narrows `docker image prune`: classic
  builds get it, BuildKit builds only with `--label marathon.agent=<agent>`, and an image built
  from another agent's image inherits that agent's label.

# How do I switch it off?

Set `DOCKER_FOR_AGENTS=off` in `.env` and run `make up`. `agents-config.py` takes
`compose.docker.yaml` out of `COMPOSE_FILE` and the Docker settings out of the agents;
`dind` and `docker-gate` are removed, and the agents' `docker` says
`Docker for the agents is off`. Any value other than `on` is off; `agents-config.py` warns
about one that is neither `on` nor `off`. The pulled images and build cache stay in the volume
`dind_data` (and the certificates in `dind_ca`, `dind_server_certs` and `docker_gate_certs`)
until you remove them:

```bash
docker volume rm marathon_dind_data marathon_dind_ca marathon_dind_server_certs marathon_docker_gate_certs
```

## Updating from a version with `dind_certs`

Before this change, `dind` made its certificates itself, in the volume `dind_certs`, client
key included. After the update, `make up` creates the new volumes and `dind-certs` makes new
certificates. Then remove the old volume, which still holds a client key that `dind` trusts
until the new CA replaces it:

```bash
docker compose up -d --force-recreate dind-certs dind docker-gate
docker volume rm marathon_dind_certs
```

Containers made before the update have no `marathon.agent` label. No agent can use them, but
any agent can remove them (`docker rm -f`).

The volumes carry the compose project's name; `docker volume ls` shows them.

# What if it does not work?

| Symptom | What to do |
|---|---|
| `Docker for the agents is off` or `Cannot connect to the Docker daemon` | The switch is off, or the agent was not recreated: run `make up`. `docker compose ps` should show `dind` and `docker-gate`. |
| `User … is not allowed for a container that mounts the repositories` | Leave `--user` out, or give a number other than 0. |
| A command hangs | It waits for your answer in the inbox. |
| `not approved in time` | Answer within `DOCKER_GATE_WAIT` seconds, or raise it in `.env` and run `make up`. |
| `… outside the allowed roots` | The path is not in the repositories or a folder of `agent-mounts.yaml`. |
| `… is a symlink, and bind sources may not pass through one` | Mount the folder the link leads to, by its real path (`realpath`). |
| `No such container: … only containers you created are yours to use` | Another agent made the container. Each agent works with its own. |
| `no such volume (docker-gate: only volumes you created are yours to use)`, or `volume … is not yours to mount` | Another agent made the volume, or it has no owner (anonymous, or from before volume ownership). Use a volume of your own. An agent can remove a volume without an owner once no container uses it, see [Images and volumes](#images-and-volumes-between-agents). |
| `volume name … is taken` | Another agent's volume has that name. Choose another. |
| `image … is not yours to delete` (or `tag`, `replace`) | Another agent built it. Build or tag under another name; that agent can remove it. |
| `image … changed while waiting for the answer` | The name pointed at another image when you answered. Run the command again. |
| A start or restart asks again although you approved the container | It was started more than 5 times in a minute. |
| `docker-gate only serves the numbered agents` | The request came from somewhere other than a `claude-N` on `docker-net`. |
| Pulls fail with certificate errors | Mount your CA at `/stack-ca.d/`, see above. |
| `make up` stops at `dind` or `dind-certs` with `…/docker@sha256:… not found` | Your `DOCKER_REGISTRY` cache has no `docker` image: set `DIND_REGISTRY=docker.io` in `.env` (or, for Harbor, the path of its Docker Hub proxy project up to `library`), see above. |
| `docker: … writes local files only inside the repositories` or `… starts with a dot` | Write into a repository or a folder of `agent-mounts.yaml`, outside `.git` and other dot folders; for a build output, a subfolder rather than the repository's top. |
| `docker login is not allowed`, or a pull from a private registry fails | The agents' docker keeps no credentials; use public images or `DOCKER_REGISTRY`. |

The logs: `docker compose logs docker-gate` (every question, answer and refusal) and
`docker compose logs dind`.

[^compose-docker]: `compose.docker.yaml`: the `dind-certs`, `dind` and `docker-gate` services, `dind`'s TLS-only API on `dind-api`, `docker-net`, `dind-egress`, the certificate volumes and the BuildKit entitlement.
[^gate-route]: `docker-gate/route.go`: which requests pass, ask or are refused.
[^gate-policy]: `docker-gate/policy.go`: the refuse list, the bind checks and the root rule.
[^gate-volumes]: `docker-gate/volumes.go`: which named volumes are an agent's own.
[^gate-images]: `docker-gate/images.go`: the gate's record of who built an image.
[^gate-inspect]: `docker-gate/inspect.go`: the start check and what makes a container a repository container.
[^gate-ask]: `docker-gate/gate.go`: asking, the timeout, the BuildKit grants, the start limit and the refusals; `docker-gate/owner.go`: which containers, execs and networks are an agent's own; `docker-gate/volumes.go` and `docker-gate/images.go`: volume ownership and the record of who built an image.
[^gate-main]: `docker-gate/main.go`: `DOCKER_GATE_WAIT` (default 600) and `DOCKER_GATE_LIVE_LISTEN` (default `:2380`).
[^gate-agent]: `docker-gate/agent.go`: which agent a request comes from, by its compose service name.
[^gate-live]: `docker-gate/live.go`: the `marathon.agent` label and the live view's port: the containers and their logs.
[^broker-live]: `broker/live.go`: `/api/live/docker/…`, passed on to the gate's port 2380.
[^livepane]: `broker/webui/src/components/livepane.jsx`: the **Docker** tab.
[^broker-docker]: `broker/docker.go`: the inbox item for a Docker question.
[^wrapper]: `agents/docker-wrapper.sh`: the agents' `docker` command.
[^compose-check]: `agents/docker-compose-check.sh`: the compose project check.
[^ask-hook]: `agents/docker-ask-hook.py`: `stack-docker-ask-hook`, the text heuristic that makes disguised docker commands ask.
[^managed-settings]: `agents/managed-settings.json`: the `Bash(docker compose:*)` ask rule and the PreToolUse hook.
[^agent-image]: `agents/Dockerfile`: the read-only `/etc/docker-agent` config and `/usr/local/bin` first in `PATH`.
[^profile]: `agents/profile.sh`: `/usr/local/bin` first in `PATH` for login shells.
[^agents-config]: `scripts/agents-config.py`: the switch, the agents' settings (`DOCKER_HOST`, testcontainers, Bash timeouts) and the folders.
[^managed-claude]: `agents/managed-CLAUDE.md`: what the agents are told about Docker.
[^env-example]: `.env.example`: `DOCKER_FOR_AGENTS` and `DOCKER_GATE_WAIT`.
[^design]: `notes/superpowers/specs/2026-12-02-docker-in-docker-design.md`: the design.
