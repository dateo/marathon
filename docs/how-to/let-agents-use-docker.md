---
type: Howto
title: "How do I let the agents use Docker?"
description: "Give the agents Docker without the host's Docker: switch on DOCKER_FOR_AGENTS, approve each pull, build and container start in the inbox, what passes and what is refused, testcontainers, a private CA, repositories from agent-mounts.yaml, the remaining risk, and switching it off."
tags: [howto, docker, dind, docker-gate, security, testcontainers]
aliases: [docker-in-docker, dind, docker-gate, DOCKER_FOR_AGENTS, DOCKER_HOST, testcontainers]
status: stable
timestamp: "2026-12-02T22:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-12-02T22:00:00Z"}
sources:
  - compose.docker.yaml
  - docker-gate/route.go
  - docker-gate/policy.go
  - docker-gate/gate.go
  - docker-gate/agent.go
  - broker/docker.go
  - scripts/agents-config.py
  - agents/managed-CLAUDE.md
  - .env.example
  - docs/superpowers/specs/2026-12-02-docker-in-docker-design.md
---

# How do I let the agents use Docker?

With one switch the agents get Docker: `docker pull`, `run`, `build`, `compose` and
testcontainers work as usual. They do not get the host's Docker. Their commands go to
`docker-gate`, which asks you in the inbox (web UI, stackctl's Inbox tab, a push to your phone)
before every download and every new container, and forwards to a Docker daemon of the stack's
own, `dind` (Docker-in-Docker).

```mermaid
flowchart LR
  A[Agent claude-N] -- "DOCKER_HOST tcp://docker-gate:2375" --> G[docker-gate]
  G -- "asks: POST /hook/docker" --> B[session-broker inbox]
  G -- "TLS client certificate" --> D[dind, privileged]
  A -- "published ports, dind:port" --> D
  R[(Shared repositories)] --- A
  R --- D
```

Only `docker-gate` holds the client certificate for `dind`'s API. The agents reach the ports
of the containers they started (`dind:<port>`), not the daemon.

# How do I switch it on?

1. In `.env`, set `DOCKER_FOR_AGENTS=on` (stackctl's Env tab or the web UI's **Settings** page
   edit it too).
2. Run `make up`.

`make up` runs `scripts/agents-config.py`, which adds `compose.docker.yaml` to `COMPOSE_FILE`,
writes `DOCKER_GATE_TOKEN` into `.env`, gives every `claude-N` the network `docker-net` and
`DOCKER_HOST=tcp://docker-gate:2375`, and starts `dind` and `docker-gate`. The local-model
agents (`claude-local-N`) get no Docker.

The agents' Bash tool may then wait up to 15 minutes, since an approval can take up to
`DOCKER_GATE_WAIT` seconds (default 600). Their instructions tell Claude to give Docker commands
a long timeout or run them in the background.

# What asks, what passes, what is refused?

| Request | What happens |
|---|---|
| Reads: `ps`, `inspect`, `logs`, `images`, events | Passes |
| Stop, kill, restart, remove a container; create or remove a network or volume; remove or tag an image; prune | Passes |
| `docker pull` | Asks: image, tag, agent |
| `docker build` (BuildKit, the default) | Asks. One approval covers the agent's BuildKit connections while one is open and for 10 s after the last closes; builds the agent starts in that time are not asked again. The base-image pulls inside are covered. The question shows no image tag or `FROM` lines: the gate cannot see inside BuildKit's traffic |
| `docker build` (classic builder) | Asks per build: tag, the Dockerfile's `FROM` lines when readable |
| `docker run`, `docker create` | Checks the refuse list, then asks: image, command, mounts, published ports, user, agent |
| Starting a container the gate approved | Passes; any other start asks |
| `docker exec`, `docker cp` into a container the gate approved | Passes; into any other asks |
| `docker update`, plugins, swarm, secrets, configs, services, anything not listed | Refused |

Refused at once, without asking you:

- `--privileged`, `--cap-add`, `--device`, GPUs, a `--security-opt` that loosens confinement
  (such as `seccomp=unconfined`; `no-new-privileges` is fine), changed masked or read-only paths;
- `--network host`, `--pid host`, `--ipc host`, `--uts host`, `--userns host`, `--cgroupns host`;
  `docker build --network host`; `docker exec --privileged`;
- a bind mount from outside the repositories and the folders of `agent-mounts.yaml`, also after
  following symlinks; a path that does not exist;
- a volume that is a bind mount under another name (`local` driver with `o=bind` or `device=`),
  at `docker volume create` and in `docker run --mount`;
- a restart policy (`--restart`) on a container that bind-mounts a repository or uses
  `--volumes-from`: such a container could restart later, past the gate's check.

A container that bind-mounts a repository and names no `--user` runs as your host user
(`HOST_UID:HOST_GID`), so the files it writes are yours. An explicit `--user`, root too, is kept
and shown in the question.

## What does the agent see?

Each refusal is a `403` in Docker's error format, so the CLI prints it:

| Message | Meaning |
|---|---|
| `denied` or `denied: <your reason>` | You chose Deny |
| `… is not allowed`, `… is not allowed through docker-gate`, `… outside the allowed roots` | The refuse list, without asking |
| `not approved in time` | Nobody answered within `DOCKER_GATE_WAIT` seconds; the inbox item is gone |
| `could not ask the user` | The broker was not reachable |

While the gate waits for you, the CLI waits too, as on a slow registry. "Allow always" is not
offered for Docker items.

# Does testcontainers work?

Yes. Every agent has `TESTCONTAINERS_RYUK_DISABLED=true` (Ryuk needs the raw Docker socket,
which the refuse list blocks) and `TESTCONTAINERS_HOST_OVERRIDE=dind`, so tests reach their
containers' ports on `dind`. Each container a test creates is asked once; the execs and file
copies into it are not. Without Ryuk, nothing removes the containers after a test run: clean up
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
- **No direct way to the daemon.** `dind` listens on TCP with TLS only and no unix socket; the
  client certificate is mounted into `docker-gate` alone.
- **Who asks.** The gate tells the agents apart by their address on `docker-net`, which Docker's
  DNS turns into the container name. An agent cannot claim to be another one; any other caller
  is refused.
- **Bind sources.** The gate resolves symlinks in every bind source and refuses one that leads
  outside the allowed folders, at create and again right before it forwards the start.

**The remaining risk, accepted for now:** an agent that swaps a symlink in a repository between
the gate's last check and the moment `dind` mounts it can still win that race and bind-mount
another path of `dind` into a container. `dind` is privileged and sees the host's devices, so
such a container can reach the host. You still approved that container in the inbox, but the
question showed the harmless path. Only switch Docker on for agents whose work you would trust
with that. Closing the gap is a follow-up (a rootless `dind`).

The agents share one daemon: they see, and can stop or remove, each other's containers and
images.

# How do I switch it off?

Set `DOCKER_FOR_AGENTS=off` in `.env` and run `make up`. `agents-config.py` takes
`compose.docker.yaml` out of `COMPOSE_FILE` and the Docker settings out of the agents;
`dind` and `docker-gate` are removed. The pulled images and build cache stay in the volume
`dind_data` (and the certificates in `dind_certs`) until you remove them:

```bash
docker volume rm marathon_dind_data marathon_dind_certs
```

The volumes carry the compose project's name; `docker volume ls` shows them.

# What if it does not work?

| Symptom | What to do |
|---|---|
| `Cannot connect to the Docker daemon` | The switch is off, or the agent was not recreated: run `make up`. `docker compose ps` should show `dind` and `docker-gate`. |
| A command hangs | It waits for your answer in the inbox. |
| `not approved in time` | Answer within `DOCKER_GATE_WAIT` seconds, or raise it in `.env` and run `make up`. |
| `… outside the allowed roots` | The path is not in the repositories or a folder of `agent-mounts.yaml`, or a symlink leads out of them. |
| `docker-gate only serves the numbered agents` | The request came from somewhere other than a `claude-N` on `docker-net`. |
| Pulls fail with certificate errors | Mount your CA at `/stack-ca.d/`, see above. |

The logs: `docker compose logs docker-gate` (every question, answer and refusal) and
`docker compose logs dind`.

# Citations

* `compose.docker.yaml`: the `dind` and `docker-gate` services.
* `docker-gate/route.go`: which requests pass, ask or are refused.
* `docker-gate/policy.go`: the refuse list and the bind checks.
* `docker-gate/gate.go`: asking, the timeout and the refusals.
* `broker/docker.go`: the inbox item for a Docker question.
* `scripts/agents-config.py`: the switch, the agents' settings and the folders.
* [Design](../superpowers/specs/2026-12-02-docker-in-docker-design.md).
