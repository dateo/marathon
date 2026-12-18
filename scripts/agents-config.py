#!/usr/bin/env python3
"""Writes the agent services (compose.agents.yaml) from .env.

AGENT_COUNT agents claude-1 … claude-N (on Anthropic, each with its own login)
and LOCAL_AGENT_COUNT local-model agents claude-local-1 … claude-local-M (on
your own model server through the broker's /llm gateway). Each extends a
template in compose.yaml (agent-base, local-agent-base) and adds only what is
its own: its name, its tokens and its home and state volumes. Volumes are named
as before (claude_1_home, …), so removing an agent and adding it back keeps its
login and its sessions.

It also keeps .env in step, without touching anything else in it:
- an install from before (COMPOSE_PROFILES=instances-N) gets AGENT_COUNT=N;
- COMPOSE_PROFILES=agents (the profile of the generated services);
- COMPOSE_FILE names compose.agents.yaml (and compose.override.yaml when there
  is one), so that every `docker compose` in this folder reads the agents;
- LLM_TOKEN_LOCAL_<n>, each local agent's token for the /llm gateway, when
  missing or empty (an empty KEY= line is filled in where it is);
- BROKER_HOOK_SECRET, when missing or empty: the broker's alone. Each agent
  gets its own token for the broker's hook listener, derived from it
  (hook_token, broker/hookauth.go), as BROKER_HOOK_TOKEN in compose.agents.yaml,
  which is therefore readable by its owner only.
- BROKER_WEBPUSH_PRIVATE_KEY, when missing or empty: the broker's VAPID key for
  Web Push to the web UI's browsers (broker/webpush.go), a P-256 private key
  as 32 bytes in base64url; the broker derives the public key from it.
It creates LOCAL_REPOS_DIR, the local agents' only workspace, when there is
one. phei's tokens are scripts/phei-config.py's.

Mounts that every claude-N needs on this machine only (a second folder of
repositories, a kubeconfig, …) go in agent-mounts.yaml next to compose.yaml
(ignored by Git): a YAML list of volume entries, as in a service's volumes:.
They are copied into each claude-N, never into a local agent. The folders
among them go into qemu-mcp too, so a VM image has the same path there as in
the agent; with /dev/kvm on this machine, qemu-mcp also gets the device and its
group (KVM; without it the VMs are emulated).

DOCKER_FOR_AGENTS=on gives every claude-N Docker, through docker-gate, which
asks before downloads and starts, on a Docker-in-Docker daemon (dind):
COMPOSE_FILE gets compose.docker.yaml, .env DOCKER_GATE_TOKEN (the gate's token
for the broker, when missing or empty), each claude-N docker-net, DOCKER_HOST
and DOCKER_BIND_ROOTS (where its docker may write files), and dind and
docker-gate the folders of agent-mounts.yaml (on the gate read-only, to
resolve symlinks), DOCKER_BIND_ROOTS and, with a DOCKER_REGISTRY other than
docker.io, dind's registry mirror. Off,
compose.docker.yaml leaves COMPOSE_FILE and none of it is written.

SPEECH_TO_TEXT=on adds compose.speech.yaml to COMPOSE_FILE: whisper.cpp for
the web UI's microphone button, reachable by the broker only. Off, it leaves.

IOS_DEVICE=on adds compose.ios.yaml to COMPOSE_FILE: xtools-mcp, which builds,
installs, launches and reads the logs of xtool (SwiftPM) iOS apps on the
iPhone attached to this machine, through the host's usbmuxd socket. It gets
the folders of agent-mounts.yaml like qemu-mcp, and the entry xtools of the
MCP list is switched on in config/mcp-servers.json (written from the default
list if this install has none yet). Off, the file leaves and an xtools entry
still as marathon ships it is switched off again. It warns when
config/xtools-mcp.json (the projects) or /run/usbmuxd-socket (usbmuxd's
socket folder, scripts/usbmuxd-folder.sh) is missing.

AGENT_PORTS (default 5, 0 is off) forwarded ports per agent, from AGENT_PORT_BASE
(default 8800): every agent gets STACK_PORTS and STACK_PORT_URLS (the host of
BROKER_PUBLIC_URL), and session-broker publishes the range on BROKER_BIND and gets
AGENT_PORT_MAP, what it proxies.

Idempotent: nothing is written when nothing changes.

usage: agents-config.py [path/to/.env]
"""
import base64
import hashlib
import hmac
import json
import os
import re
import secrets
import sys
from pathlib import Path
from urllib.parse import urlsplit

AGENTS_FILE = 'compose.agents.yaml'
DOCKER_FILE = 'compose.docker.yaml'
SPEECH_FILE = 'compose.speech.yaml'
IOS_FILE = 'compose.ios.yaml'
IOS_CONFIG = Path('config') / 'xtools-mcp.json'
USBMUXD_FOLDER = Path('/run/usbmuxd-socket')  # scripts/usbmuxd-folder.sh
MOUNTS_FILE = 'agent-mounts.yaml'
OVERRIDE_FILE = 'compose.override.yaml'
PROFILE = 'agents'
MAX_AGENTS = 64
DEFAULT_AGENTS = 2
DEFAULT_LOCAL_AGENTS = 1
HOME = '/home/${USER_NAME:-developer}'
REPOS_TARGET = '${REPOS_TARGET:-/home/${USER_NAME:-developer}/src/repos}'
KVM_DEVICE = Path('/dev/kvm')
# Forwarded ports: every agent has ports 3000 … 3000+AGENT_PORTS-1; the broker
# proxies them on the host. A kind of agent gets 10 host ports per agent, the
# local agents start PORT_LOCAL_OFFSET above the others, so a number never moves
# when the agent count changes. The rest of an agent's ten are spare slots: the
# broker lends one to any other port a link in the web UI names (broker/portlink.go).
DEFAULT_PORTS = 5
DEFAULT_PORT_BASE = 8800
MAX_PORTS = 10
PORT_FIRST = 3000
PORT_STRIDE = 10
PORT_LOCAL_OFFSET = 500
MAX_PORT_AGENTS = PORT_LOCAL_OFFSET // PORT_STRIDE
# What each claude-N gets with DOCKER_FOR_AGENTS=on. The Bash tool's limits are
# raised: an approval in the inbox may take up to DOCKER_GATE_WAIT (600 s).
DOCKER_AGENT_ENV = [('DOCKER_HOST', 'tcp://docker-gate:2375'),
                    ('TESTCONTAINERS_HOST_OVERRIDE', 'dind'),
                    ('TESTCONTAINERS_RYUK_DISABLED', '"true"'),
                    ('BASH_DEFAULT_TIMEOUT_MS', '"120000"'),
                    ('BASH_MAX_TIMEOUT_MS', '"900000"')]


# The order of P-256: a private key is a number from 1 to P256_ORDER - 1.
P256_ORDER = 0xFFFFFFFF00000000FFFFFFFFFFFFFFFFBCE6FAADA7179E84F3B9CAC2FC632551


def vapid_private_key():
    """A P-256 private key for Web Push (VAPID), 32 bytes in base64url without
    padding, as broker/webpush.go reads it."""
    while True:
        raw = secrets.token_bytes(32)
        if 0 < int.from_bytes(raw, 'big') < P256_ORDER:
            return base64.urlsafe_b64encode(raw).rstrip(b'=').decode()


def env_values(data):
    values = {}
    for key, value in re.findall(r'(?m)^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)=(.*)$', data):
        value = value.split(' #', 1)[0].strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in '"\'':
            value = value[1:-1]
        values[key] = value
    return values


def agent_counts(values):
    """(agents, local agents) from .env values; COMPOSE_PROFILES=instances-N of an
    older install counts as AGENT_COUNT=N. Raises ValueError on a bad number."""
    def number(key, fallback):
        raw = values.get(key, '').strip()
        if raw == '':
            return fallback
        if not re.fullmatch(r'\d+', raw) or int(raw) > MAX_AGENTS:
            raise ValueError(f'{key} must be a number from 0 to {MAX_AGENTS}, not "{raw}"')
        return int(raw)
    old = re.fullmatch(r'instances-(\d+)', values.get('COMPOSE_PROFILES', '').strip())
    return number('AGENT_COUNT', int(old.group(1)) if old else DEFAULT_AGENTS), number('LOCAL_AGENT_COUNT', DEFAULT_LOCAL_AGENTS)


def set_key(data, key, value, comment=None):
    """Sets KEY=value in place (the last line with the key), else appends it."""
    lines = data.split('\n')
    for i in range(len(lines) - 1, -1, -1):
        if re.match(rf'^\s*(?:export\s+)?{key}=', lines[i]):
            lines[i] = f'{key}={value}'
            return '\n'.join(lines)
    data = data.rstrip('\n') + '\n'
    if comment:
        data += '\n' + ''.join(f'# {c}\n' for c in comment)
    return data + f'{key}={value}\n'


def extra_mounts(root):
    """The entries of agent-mounts.yaml, re-indented as items of a volumes: list."""
    path = root / MOUNTS_FILE
    if not path.exists():
        return ''
    lines = [l.rstrip() for l in path.read_text(encoding='utf-8-sig').splitlines()]
    body = [l for l in lines if l.strip() and not l.lstrip().startswith('#')]
    if not body:
        return ''
    indent = min(len(l) - len(l.lstrip()) for l in body)
    if not body[0].lstrip().startswith('- ') or len(body[0]) - len(body[0].lstrip()) != indent:
        sys.exit(f'{path}: expected a YAML list of volume entries ("- type: bind" …), as under a service\'s volumes:')
    if '\t' in ''.join(l[:len(l) - len(l.lstrip())] for l in body):
        sys.exit(f'{path}: indent with spaces, not tabs')
    return ''.join('      ' + l[indent:] + '\n' for l in body)


def expand(text, values):
    """${VAR} and ${VAR:-default} as Compose expands them, from .env and the
    environment; None if a variable is unknown and has no default."""
    def one(m):
        name, default = m.group(1), m.group(3)
        value = values.get(name) or os.environ.get(name)
        if value:
            return value
        if default is not None:
            return expand(default, values) or ''
        raise KeyError(name)
    try:
        return re.sub(r'\$\{([A-Za-z_][A-Za-z0-9_]*)(:?-((?:[^{}]|\{[^{}]*\})*))?\}', one, text)
    except KeyError:
        return None


def folder_mounts(mounts, values):
    """The entries of the re-indented agent-mounts whose source is a folder
    here, with their sources and targets: [(entry text, source, target)]."""
    out = []
    for entry in re.split(r'(?m)^(?=      - )', mounts):
        if not entry.strip():
            continue
        src = re.search(r'(?m)^\s+(?:- )?source:\s*(.+?)\s*$', entry)
        dst = re.search(r'(?m)^\s+(?:- )?target:\s*(.+?)\s*$', entry)
        if src and dst:
            source, target = src.group(1).strip('\'"'), dst.group(1).strip('\'"')
        else:
            short = re.match(r'\s+- ["\']?([^:"\']+):([^:"\']+)', entry)
            if not short:
                continue
            source, target = short.group(1), short.group(2)
        path = expand(source, values)
        if path and Path(os.path.expanduser(path)).is_dir():
            out.append((entry, source, target))
    return out


def qemu_text(mounts, values, kvm=None):
    """qemu-mcp's additions: the agents' folder mounts (the same paths for VM
    images) and, with KVM, /dev/kvm and the group that may open it."""
    folders = folder_mounts(mounts, values) if mounts else []
    if not folders and kvm is None:
        return []
    out = ['  qemu-mcp:']
    if folders:
        roots = ':'.join([REPOS_TARGET] + [t for _, _, t in folders])
        out += ['    environment:', f'      QEMU_ROOTS: {json.dumps(roots)}', '    volumes:']
        out += [e.rstrip('\n') for e, _, _ in folders]
    if kvm is not None:
        out += ['    devices:', '      - /dev/kvm:/dev/kvm', '    group_add:', f'      - "{kvm}"']
    return out


def ios_text(mounts, values):
    """xtools-mcp's additions (IOS_DEVICE=on): the agents' folder mounts, so a
    project has the same path there as in the agent."""
    folders = folder_mounts(mounts, values) if mounts else []
    if not folders:
        return []
    return ['  xtools-mcp:', '    volumes:'] + [e.rstrip('\n') for e, _, _ in folders]


def bind_roots(mounts, values):
    """DOCKER_BIND_ROOTS: the repos folder and the agents' folder mounts, the
    roots docker-gate lets containers bind-mount from and the agents' docker
    command lets the CLI write local files in."""
    folders = folder_mounts(mounts, values) if mounts else []
    return ':'.join([REPOS_TARGET] + [t for _, _, t in folders])


def docker_text(mounts, values):
    """dind's and docker-gate's additions (DOCKER_FOR_AGENTS=on): the agents'
    folder mounts at the same paths, on dind as they are and on the gate
    read-only (it resolves symlinks in bind sources there); DOCKER_BIND_ROOTS,
    the roots the gate lets containers bind-mount from; and dind's registry
    mirror when DOCKER_REGISTRY is not docker.io."""
    folders = folder_mounts(mounts, values) if mounts else []
    registry = expand('${DOCKER_REGISTRY:-docker.io}', values) or 'docker.io'
    out = []
    if folders or registry != 'docker.io':
        out.append('  dind:')
        if folders:
            out.append('    volumes:')
            out += [e.rstrip('\n') for e, _, _ in folders]
        if registry != 'docker.io':
            out.append(f'    command: ["--registry-mirror=https://{registry}"]')
    out += ['  docker-gate:', '    environment:', f'      DOCKER_BIND_ROOTS: {json.dumps(bind_roots(mounts, values))}']
    if folders:
        out.append('    volumes:')
        for _, source, target in folders:
            out += ['      - type: bind',
                    f'        source: {json.dumps(source)}',
                    f'        target: {json.dumps(target)}',
                    '        read_only: true',
                    '        bind:',
                    '          create_host_path: false']
    return out


def kvm_group():
    """The group of /dev/kvm here, or None without KVM."""
    try:
        return KVM_DEVICE.stat().st_gid if KVM_DEVICE.exists() else None
    except OSError:
        return None


LOCAL_ACCESS = ('isolated', 'shared')


def local_access(values):
    """LOCAL_AGENT_ACCESS: isolated (default, only LOCAL_REPOS_DIR) or shared
    (the Claude agents' folders: shared repositories, SSH, kube, Go)."""
    v = values.get('LOCAL_AGENT_ACCESS', '').strip().lower() or 'isolated'
    if v not in LOCAL_ACCESS:
        raise ValueError(f'LOCAL_AGENT_ACCESS must be isolated or shared, not {v!r}')
    return v


def port_map(agents, local, count, base):
    """(agent service, container port, host port) for every forwarded port, in agent order."""
    out = []
    for n in range(agents):
        out += [(f'claude-{n + 1}', PORT_FIRST + k, base + PORT_STRIDE * n + k) for k in range(count)]
    for n in range(local):
        out += [(f'claude-local-{n + 1}', PORT_FIRST + k, base + PORT_LOCAL_OFFSET + PORT_STRIDE * n + k) for k in range(count)]
    return out


def spare_slots(agents, local, count, base):
    """(agent service, host port) for every spare slot: the host ports of an
    agent's block that AGENT_PORTS leaves free. None with the ports off."""
    if count == 0:
        return []
    out = []
    for n in range(agents):
        out += [(f'claude-{n + 1}', base + PORT_STRIDE * n + k) for k in range(count, MAX_PORTS)]
    for n in range(local):
        out += [(f'claude-local-{n + 1}', base + PORT_LOCAL_OFFSET + PORT_STRIDE * n + k) for k in range(count, MAX_PORTS)]
    return out


BROKER_INNER_PORTS = (8790, 8791)


def port_problems(agents, local, count, base, broker_port):
    """Why AGENT_PORTS / AGENT_PORT_BASE cannot work with these agents (none when
    the ports are off)."""
    if count == 0:
        return []
    problems = []
    if count > MAX_PORTS:
        problems.append(f'AGENT_PORTS must be a number from 0 to {MAX_PORTS}, not {count}')
    for what, n in (('agents', agents), ('local agents', local)):
        if n > MAX_PORT_AGENTS:
            problems.append(f'AGENT_PORTS forwards ports for at most {MAX_PORT_AGENTS} {what}, there are {n}; '
                            'set AGENT_PORTS=0 or lower the count')
    if problems:
        return problems
    hosts = [h for _, _, h in port_map(agents, local, count, base)] + [h for _, h in spare_slots(agents, local, count, base)]
    if base < 1 or (hosts and max(hosts) > 65535):
        problems.append(f'AGENT_PORT_BASE={base} leaves the port range 1 to 65535; choose another AGENT_PORT_BASE')
    if broker_port in hosts:
        problems.append(f'AGENT_PORT_BASE={base} gives agents the port of the broker (BROKER_PORT={broker_port}); '
                        'choose another AGENT_PORT_BASE')
    # The broker listens on the host port number inside its container too, next to
    # its hook (8790) and UI (8791) ports there.
    for inner in BROKER_INNER_PORTS:
        if inner in hosts and inner != broker_port:
            problems.append(f'AGENT_PORT_BASE={base} gives agents port {inner}, which the broker uses inside its '
                            'container; choose another AGENT_PORT_BASE')
    return problems


def port_settings(values):
    """(AGENT_PORTS, AGENT_PORT_BASE, BROKER_PORT, problems) from .env values; a bad
    number is a problem and its default stands in."""
    problems = []

    def number(key, fallback, strict=True):
        raw = values.get(key, '').strip()
        if raw == '':
            return fallback
        if not re.fullmatch(r'\d+', raw):
            if strict:
                problems.append(f'{key} must be a number, not "{raw}"')
            return fallback
        return int(raw)
    count = number('AGENT_PORTS', DEFAULT_PORTS)
    base = number('AGENT_PORT_BASE', DEFAULT_PORT_BASE)
    # With the ports off nothing here uses BROKER_PORT; leave it to Compose.
    broker = number('BROKER_PORT', 8791, strict=count != 0)
    return count, base, broker, problems


def port_urls(ports, public_url):
    """Per agent, the STACK_PORT_URLS value ("3000=http://host:8800 …"): the scheme
    and host of BROKER_PUBLIC_URL with the host port. Empty without a usable URL."""
    parts = urlsplit(public_url.strip())
    host = parts.hostname if parts.scheme and parts.hostname else ''
    if ':' in host:
        host = f'[{host}]'
    out = {}
    for agent, container, hostport in ports:
        out.setdefault(agent, [])
        if host:
            out[agent].append(f'{container}={parts.scheme}://{host}:{hostport}')
    return {agent: ' '.join(urls) for agent, urls in out.items()}


def hook_token(secret, agent):
    """agent's token for the broker's hook listener (broker/hookauth.go): its
    name and the proof, so no agent can make another agent's token."""
    mac = hmac.new(secret.encode(), ('marathon-hook:' + agent).encode(), hashlib.sha256).hexdigest()
    return f'{agent}.{mac}'


def compose_text(agents, local, mounts, qemu=(), docker=(), roots='', access='isolated', ports=(), public_url='', ios=(),
                 spares=(), hook_secret=''):
    out = ['# Written by scripts/agents-config.py from AGENT_COUNT and LOCAL_AGENT_COUNT in .env.',
           '# Do not edit: change the numbers (stackctl, the web UI or .env) and run make up.',
           'services:']
    urls = port_urls(ports, public_url)

    def hook_env(agent):
        return [f'      BROKER_HOOK_TOKEN: {hook_token(hook_secret, agent)}'] if hook_secret else []

    def port_env(agent):
        if not ports:
            return []
        numbers = ' '.join(str(c) for a, c, _ in ports if a == agent)
        url_list = urls[agent] or "''"
        return [f'      STACK_PORTS: {numbers}', f'      STACK_PORT_URLS: {url_list}']
    for i in range(1, agents + 1):
        out += [f'  claude-{i}:',
                '    extends:',
                '      file: compose.yaml',
                '      service: agent-base',
                f'    hostname: claude-{i}',
                f'    profiles: [{PROFILE}]']
        if docker:
            out.append('    networks: [mcp-net, docker-net]')
        out += ['    environment:',
                f'      AGENT_ID: agent-{i}',
                f'      AGENT_FALLBACK_LABEL: ${{AGENT_{i}_LABEL:-claude-{i}}}',
                f'      PHEI_AGENT: claude-{i}',
                f'      PHEI_TOKEN: ${{PHEI_TOKEN_{i}:-}}']
        out += hook_env(f'claude-{i}')
        out += port_env(f'claude-{i}')
        if docker:
            out += [f'      {k}: {v}' for k, v in DOCKER_AGENT_ENV]
            out.append(f'      DOCKER_BIND_ROOTS: {json.dumps(roots)}')
        out += ['    volumes:',
                f'      - claude_{i}_home:{HOME}',
                f'      - claude_{i}_state:{HOME}/.claude']
        if mounts:
            out.append(mounts.rstrip('\n'))
    for i in range(1, local + 1):
        out += [f'  claude-local-{i}:',
                '    extends:',
                '      file: compose.yaml',
                f'      service: {"local-agent-shared-base" if access == "shared" else "local-agent-base"}',
                f'    hostname: claude-local-{i}',
                f'    profiles: [{PROFILE}]',
                '    environment:',
                f'      AGENT_ID: agent-local-{i}',
                f'      AGENT_FALLBACK_LABEL: claude-local-{i}',
                f'      ANTHROPIC_AUTH_TOKEN: ${{LLM_TOKEN_LOCAL_{i}:-}}',
                f'      PHEI_AGENT: claude-local-{i}',
                f'      PHEI_TOKEN: ${{PHEI_TOKEN_LOCAL_{i}:-}}']
        out += hook_env(f'claude-local-{i}')
        out += port_env(f'claude-local-{i}')
        out += ['    volumes:',
                f'      - claude_local_{i}_home:{HOME}',
                f'      - claude_local_{i}_state:{HOME}/.claude']
        if mounts and access == 'shared':
            out.append(mounts.rstrip('\n'))
    if local or ports:
        out += ['  session-broker:', '    environment:']
        # The broker checks each local agent's gateway token (broker/llm.go).
        out += [f'      LLM_TOKEN_LOCAL_{i}: ${{LLM_TOKEN_LOCAL_{i}:-}}' for i in range(1, local + 1)]
        if local and access == 'shared':
            # The local agents may use the browsers through the broker too.
            out.append('      LOCAL_AGENT_ACCESS: shared')
        if ports:
            # What the broker proxies, and the same range published on the web UI's interface.
            out.append('      AGENT_PORT_MAP: ' + ','.join([f'{a}:{c}={h}' for a, c, h in ports]
                                                         + [f'{a}:*={h}' for a, h in spares]))
            out.append('    ports:')
            out += [f'      - "${{BROKER_BIND:-127.0.0.1}}:{h}:{h}"'
                    for h in sorted([h for _, _, h in ports] + [h for _, h in spares])]
    out += list(qemu)
    out += list(docker)
    out += list(ios)
    if agents == 0 and local == 0 and not qemu and not docker and not ios:
        out[-1] = 'services: {}'
    names = [f'claude_{i}_{v}' for i in range(1, agents + 1) for v in ('home', 'state')]
    names += [f'claude_local_{i}_{v}' for i in range(1, local + 1) for v in ('home', 'state')]
    if names:
        out += ['volumes:'] + [f'  {n}:' for n in names]
    return '\n'.join(out) + '\n'


def compose_files(current, root, docker=False, speech=False, ios=False):
    parts = [p for p in current.split(os.pathsep) if p] or ['compose.yaml']
    if AGENTS_FILE not in parts:
        parts.insert(1 if parts[0] == 'compose.yaml' else len(parts), AGENTS_FILE)
    # The switched files come right after the agents, in this order, before the override.
    order = (DOCKER_FILE, SPEECH_FILE, IOS_FILE)
    for name, on in zip(order, (docker, speech, ios)):
        if on and name not in parts:
            before = [n for n in order[:order.index(name)] if n in parts]
            after = before[-1] if before else AGENTS_FILE
            parts.insert(parts.index(after) + 1, name)
        elif not on:
            parts = [p for p in parts if p != name]
    if (root / OVERRIDE_FILE).exists() and OVERRIDE_FILE not in parts:
        parts.append(OVERRIDE_FILE)  # COMPOSE_FILE switches off its automatic merge
    return os.pathsep.join(parts)


# The xtools entry of the MCP list as marathon ships it (config/mcp-servers.default.json).
IOS_MCP = 'xtools'


def switch_ios_mcp(root, on):
    """IOS_DEVICE: switch the xtools entry of config/mcp-servers.json on (adding
    it, and writing the file from the default list if there is none yet) or,
    when off, switch an entry still as marathon ships it off again. Returns
    what changed ('', 'on', 'off', 'written')."""
    path = root / 'config' / 'mcp-servers.json'
    default_path = root / 'config' / 'mcp-servers.default.json'
    try:
        shipped = json.loads(default_path.read_text())
        entry = next(s for s in shipped['servers'] if s.get('name') == IOS_MCP)
    except (OSError, ValueError, KeyError, StopIteration):
        return ''
    if not path.exists():
        if not on:
            return ''
        data, written = shipped, True
    else:
        try:
            data = json.loads(path.read_text())
        except (OSError, ValueError):
            return ''
        written = False
    servers = data.setdefault('servers', [])
    mine = next((s for s in servers if isinstance(s, dict) and s.get('name') == IOS_MCP), None)
    if on:
        if mine is None:
            mine = dict(entry)
            servers.append(mine)
        if mine.get('enabled', True) and not written:
            return ''
        mine['enabled'] = True
    else:
        if mine is None or not mine.get('enabled', True) or mine.get('config') != entry.get('config'):
            return ''
        mine['enabled'] = False
    tmp = path.with_suffix('.json.tmp')
    tmp.write_text(json.dumps(data, indent=2, ensure_ascii=False) + '\n')
    tmp.replace(path)
    return 'written' if written else ('on' if on else 'off')


def ios_problems(root):
    """What IOS_DEVICE=on still needs on this machine."""
    out = []
    if not (root / IOS_CONFIG).exists():
        out.append(f'{IOS_CONFIG} is missing: copy config/xtools-mcp.example.json and name your projects '
                   '(docs/how-to/build-ios-apps-on-an-iphone.md); xtools-mcp does not start without it')
    if not USBMUXD_FOLDER.is_dir():
        out.append(f'{USBMUXD_FOLDER} is missing: install usbmuxd on this machine and run '
                   'sudo scripts/usbmuxd-folder.sh; Compose cannot start xtools-mcp without the folder')
    return out


def override_problems(root, agents, local):
    """Agents that compose.override.yaml names but that do not run: Compose
    stops on them (a service with neither an image nor a build)."""
    path = root / OVERRIDE_FILE
    if not path.exists():
        return []
    running = {f'claude-{i}' for i in range(1, agents + 1)} | {f'claude-local-{i}' for i in range(1, local + 1)}
    named = re.findall(r'(?m)^  (claude-(?:local-)?\d+):', path.read_text())
    return [n for n in named if n not in running]


# The browser MCP servers go through the broker, which shows a session's browser
# live in the web UI (broker/live.go). An install's own MCP list from before has
# them straight to their containers: entries left as marathon shipped them move.
# The broker takes each agent's own hook token (BROKER_HOOK_TOKEN), not the
# gateway key: entries for the broker that send the key get the token.
GATEWAY_AUTH = 'Bearer ${MCP_GATEWAY_KEY}'
HOOK_AUTH = 'Bearer ${BROKER_HOOK_TOKEN}'
BROKER_HOOK_URL = 'http://session-broker:8790/'
BROWSER_MCPS = {
    'playwright': ('http://playwright-mcp:8931/mcp', 'http://session-broker:8790/browser/playwright/mcp'),
    'chrome-devtools': ('http://chrome-devtools-mcp:8000/mcp', 'http://session-broker:8790/browser/chrome-devtools/mcp'),
}


def move_browser_mcps(root):
    """Point the unchanged browser entries of config/mcp-servers.json at the
    broker. Returns the names moved."""
    path = root / 'config' / 'mcp-servers.json'
    try:
        data = json.loads(path.read_text())
    except (OSError, ValueError):
        return []
    moved = []
    for s in data.get('servers') or []:
        old_new = BROWSER_MCPS.get(s.get('name'))
        cfg = s.get('config') or {}
        headers = cfg.get('headers') or {}
        if str(cfg.get('url', '')).startswith(BROKER_HOOK_URL) and headers.get('Authorization') == GATEWAY_AUTH:
            headers['Authorization'] = HOOK_AUTH
            moved.append(s['name'])
            continue
        if not old_new or cfg.get('url') != old_new[0] or set(cfg) - {'type', 'url', 'headers'}:
            continue
        if set(headers) - {'Authorization'} or headers.get('Authorization', GATEWAY_AUTH) != GATEWAY_AUTH:
            continue
        s['config'] = {'headers': {'Authorization': HOOK_AUTH}, 'headersHelper': 'exec phei mcp-headers',
                       'type': 'http', 'url': old_new[1]}
        moved.append(s['name'])
    if moved:
        tmp = path.with_suffix('.json.tmp')
        tmp.write_text(json.dumps(data, indent=2, ensure_ascii=False) + '\n')
        tmp.replace(path)
    return moved


def exec_header_helpers(root):
    """Put exec before phei mcp-headers in config/mcp-servers.json: Claude Code
    runs the helper through sh -c, and without exec it names that sh instead of
    the Claude process, so phei's team tools never find the session's team.
    Returns the names changed."""
    path = root / 'config' / 'mcp-servers.json'
    try:
        data = json.loads(path.read_text())
    except (OSError, ValueError):
        return []
    changed = []
    for s in data.get('servers') or []:
        cfg = s.get('config') or {}
        if cfg.get('headersHelper') == 'phei mcp-headers':
            cfg['headersHelper'] = 'exec phei mcp-headers'
            changed.append(s.get('name'))
    if changed:
        tmp = path.with_suffix('.json.tmp')
        tmp.write_text(json.dumps(data, indent=2, ensure_ascii=False) + '\n')
        tmp.replace(path)
    return changed


def main(env_path):
    root = env_path.resolve().parent
    data = env_path.read_text() if env_path.exists() else ''
    before = data
    values = env_values(data)
    try:
        agents, local = agent_counts(values)
        access = local_access(values)
    except ValueError as e:
        sys.exit(str(e))
    port_count, port_base, broker_port, trouble = port_settings(values)
    public_url = values.get('BROKER_PUBLIC_URL', '').strip()
    if public_url and not urlsplit(public_url).hostname:
        trouble.append(f'BROKER_PUBLIC_URL must be an address like http://10.0.0.4:{broker_port}, not "{public_url}"')
    trouble += port_problems(agents, local, port_count, port_base, broker_port)
    if trouble:
        sys.exit('\n'.join(f'error: {t}' for t in trouble))

    if values.get('AGENT_COUNT', '').strip() == '':
        if re.search(r'(?m)^\s*COMPOSE_PROFILES=instances-\d+', data):
            data = re.sub(r'(?m)^# Number of Claude instances \(1\.\.5\)\..*\n(# Docker Compose understands COMPOSE_PROFILES.*\n)?', '', data)
            data = re.sub(r'(?m)^\s*COMPOSE_PROFILES=instances-\d+.*$',
                          f'# Number of agents (claude-1 … claude-N); scripts/agents-config.py writes them.\nAGENT_COUNT={agents}', data, count=1)
        else:
            data = set_key(data, 'AGENT_COUNT', str(agents), ['Number of agents (claude-1 … claude-N); scripts/agents-config.py writes them.'])
    if values.get('LOCAL_AGENT_COUNT', '').strip() == '':
        data = set_key(data, 'LOCAL_AGENT_COUNT', str(local), ['Number of local-model agents (claude-local-1 … claude-local-M).'])
    if values.get('COMPOSE_PROFILES', '').strip() != PROFILE:
        data = set_key(data, 'COMPOSE_PROFILES', PROFILE, ['The profile of the generated agent services (scripts/agents-config.py).'])
    switch = values.get('DOCKER_FOR_AGENTS', '').strip().lower()
    docker = switch == 'on'
    if switch not in ('', 'on', 'off'):
        print(f'warning: DOCKER_FOR_AGENTS={values["DOCKER_FOR_AGENTS"].strip()} is neither on nor off; '
              'Docker for the agents stays off.', file=sys.stderr)
    speech_switch = values.get('SPEECH_TO_TEXT', '').strip().lower()
    if speech_switch not in ('', 'on', 'off'):
        print(f'warning: SPEECH_TO_TEXT={values["SPEECH_TO_TEXT"].strip()} is neither on nor off; '
              'speech to text stays off.', file=sys.stderr)
    ios_switch = values.get('IOS_DEVICE', '').strip().lower()
    if ios_switch not in ('', 'on', 'off'):
        print(f'warning: IOS_DEVICE={values["IOS_DEVICE"].strip()} is neither on nor off; '
              'the iPhone tools stay off.', file=sys.stderr)
    ios = ios_switch == 'on'
    files = compose_files(values.get('COMPOSE_FILE', ''), root, docker, speech_switch == 'on', ios)
    if values.get('COMPOSE_FILE', '') != files:
        data = set_key(data, 'COMPOSE_FILE', files, ['Compose reads the generated agents too (scripts/agents-config.py).'])

    added = []
    for i in range(1, local + 1):
        key = f'LLM_TOKEN_LOCAL_{i}'
        if values.get(key):
            continue
        token = 'llm_' + secrets.token_urlsafe(32)
        data, n = re.subn(rf'(?m)^{key}=[ \t]*$', f'{key}={token}', data, count=1)
        if not n:
            data = set_key(data, key, token, ['Local-model agents (scripts/agents-config.py): /llm gateway tokens'] if not added else None)
        added.append(key)
    if docker and not values.get('DOCKER_GATE_TOKEN'):
        # docker-gate's token for the broker's /hook/docker.
        token = secrets.token_hex(32)
        data, n = re.subn(r'(?m)^DOCKER_GATE_TOKEN=[ \t]*$', f'DOCKER_GATE_TOKEN={token}', data, count=1)
        if not n:
            data = set_key(data, 'DOCKER_GATE_TOKEN', token, ['docker-gate (DOCKER_FOR_AGENTS, scripts/agents-config.py): its token for the broker'])
        added.append('DOCKER_GATE_TOKEN')

    if not env_values(data).get('BROKER_HOOK_SECRET'):
        # The broker's alone: each agent's hook token is derived from it.
        token = secrets.token_hex(32)
        data, n = re.subn(r'(?m)^BROKER_HOOK_SECRET=[ \t]*$', f'BROKER_HOOK_SECRET={token}', data, count=1)
        if not n:
            data = set_key(data, 'BROKER_HOOK_SECRET', token, ['The broker\'s secret for the agents\' hook tokens (scripts/agents-config.py)'])
        added.append('BROKER_HOOK_SECRET')

    if not env_values(data).get('BROKER_WEBPUSH_PRIVATE_KEY'):
        token = vapid_private_key()
        data, n = re.subn(r'(?m)^BROKER_WEBPUSH_PRIVATE_KEY=[ \t]*$', f'BROKER_WEBPUSH_PRIVATE_KEY={token}', data, count=1)
        if not n:
            data = set_key(data, 'BROKER_WEBPUSH_PRIVATE_KEY', token, ['The broker\'s VAPID key for Web Push to browsers (scripts/agents-config.py)'])
        added.append('BROKER_WEBPUSH_PRIVATE_KEY')

    if data != before:
        env_path.write_text(data)
        changed = [k for k in ('AGENT_COUNT', 'LOCAL_AGENT_COUNT', 'COMPOSE_PROFILES', 'COMPOSE_FILE')
                   if env_values(data).get(k) != values.get(k)] + added
        print('Updated .env: ' + ', '.join(changed))
    if env_path.exists():
        env_path.chmod(0o600)

    mounts = extra_mounts(root)
    docker_lines = docker_text(mounts, env_values(data)) if docker else []
    roots = bind_roots(mounts, env_values(data)) if docker else ''
    ports = port_map(agents, local, port_count, port_base)
    ios_lines = ios_text(mounts, env_values(data)) if ios else []
    text = compose_text(agents, local, mounts, qemu_text(mounts, env_values(data), kvm_group()), docker_lines, roots, access,
                        ports, public_url, ios_lines, spare_slots(agents, local, port_count, port_base),
                        env_values(data)['BROKER_HOOK_SECRET'])
    out = root / AGENTS_FILE
    if out.exists():
        out.chmod(0o600)  # the agents' hook tokens
    if not out.exists() or out.read_text() != text:
        out.touch(0o600)
        out.write_text(text)
        print(f'Wrote {AGENTS_FILE}: {agents} agent(s), {local} local-model agent(s)'
              + (', local agents with the shared folders' if local and access == 'shared' else ''))

    moved = move_browser_mcps(root)
    if moved:
        print('Moved ' + ', '.join(moved) + ' in config/mcp-servers.json to the broker with the agents\' hook token')
    switched = switch_ios_mcp(root, ios)
    if switched == 'written':
        print('Wrote config/mcp-servers.json from the default list, with xtools on (IOS_DEVICE=on)')
    elif switched:
        print(f'Switched xtools {switched} in config/mcp-servers.json (IOS_DEVICE)')
    if ios:
        for problem in ios_problems(root):
            print(f'warning: IOS_DEVICE=on: {problem}', file=sys.stderr)
    fixed = exec_header_helpers(root)
    if fixed:
        print('Put exec before phei mcp-headers for ' + ', '.join(fixed) + ' in config/mcp-servers.json')

    stale = override_problems(root, agents, local)
    if stale:
        print(f'warning: {OVERRIDE_FILE} names {", ".join(stale)}, which do not run; Compose will stop on '
              f'{"them" if len(stale) > 1 else "it"}. Move mounts that every agent needs to {MOUNTS_FILE} '
              '(docs/how-to/manage-agents-and-accounts.md) and remove the agents from the override.', file=sys.stderr)

    if local:
        repos = values.get('LOCAL_REPOS_DIR', '').strip() or '${HOME}/src/local'
        repos = Path(os.path.expanduser(os.path.expandvars(repos)))
        if not repos.is_dir():
            repos.mkdir(parents=True)
            print(f'Created {repos}')


if __name__ == '__main__':
    main(Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).resolve().parents[1] / '.env')
