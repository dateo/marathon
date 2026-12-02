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
  missing or empty (an empty KEY= line is filled in where it is).
It creates LOCAL_REPOS_DIR, the local agents' only workspace, when there is
one. phei's tokens are scripts/phei-config.py's.

Mounts that every claude-N needs on this machine only (a second folder of
repositories, a kubeconfig, …) go in agent-mounts.yaml next to compose.yaml
(ignored by Git): a YAML list of volume entries, as in a service's volumes:.
They are copied into each claude-N, never into a local agent.

Idempotent: nothing is written when nothing changes.

usage: agents-config.py [path/to/.env]
"""
import os
import re
import secrets
import sys
from pathlib import Path

AGENTS_FILE = 'compose.agents.yaml'
MOUNTS_FILE = 'agent-mounts.yaml'
OVERRIDE_FILE = 'compose.override.yaml'
PROFILE = 'agents'
MAX_AGENTS = 64
DEFAULT_AGENTS = 2
DEFAULT_LOCAL_AGENTS = 1
HOME = '/home/${USER_NAME:-developer}'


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


def compose_text(agents, local, mounts):
    out = ['# Written by scripts/agents-config.py from AGENT_COUNT and LOCAL_AGENT_COUNT in .env.',
           '# Do not edit: change the numbers (stackctl, the web UI or .env) and run make up.',
           'services:']
    for i in range(1, agents + 1):
        out += [f'  claude-{i}:',
                '    extends:',
                '      file: compose.yaml',
                '      service: agent-base',
                f'    hostname: claude-{i}',
                f'    profiles: [{PROFILE}]',
                '    environment:',
                f'      AGENT_ID: agent-{i}',
                f'      AGENT_FALLBACK_LABEL: ${{AGENT_{i}_LABEL:-claude-{i}}}',
                f'      PHEI_AGENT: claude-{i}',
                f'      PHEI_TOKEN: ${{PHEI_TOKEN_{i}:-}}',
                '    volumes:',
                f'      - claude_{i}_home:{HOME}',
                f'      - claude_{i}_state:{HOME}/.claude']
        if mounts:
            out.append(mounts.rstrip('\n'))
    for i in range(1, local + 1):
        out += [f'  claude-local-{i}:',
                '    extends:',
                '      file: compose.yaml',
                '      service: local-agent-base',
                f'    hostname: claude-local-{i}',
                f'    profiles: [{PROFILE}]',
                '    environment:',
                f'      AGENT_ID: agent-local-{i}',
                f'      AGENT_FALLBACK_LABEL: claude-local-{i}',
                f'      ANTHROPIC_AUTH_TOKEN: ${{LLM_TOKEN_LOCAL_{i}:-}}',
                f'      PHEI_AGENT: claude-local-{i}',
                f'      PHEI_TOKEN: ${{PHEI_TOKEN_LOCAL_{i}:-}}',
                '    volumes:',
                f'      - claude_local_{i}_home:{HOME}',
                f'      - claude_local_{i}_state:{HOME}/.claude']
    if local:
        # The broker checks each local agent's gateway token (broker/llm.go).
        out += ['  session-broker:', '    environment:']
        out += [f'      LLM_TOKEN_LOCAL_{i}: ${{LLM_TOKEN_LOCAL_{i}:-}}' for i in range(1, local + 1)]
    if agents == 0 and local == 0:
        out[-1] = 'services: {}'
    names = [f'claude_{i}_{v}' for i in range(1, agents + 1) for v in ('home', 'state')]
    names += [f'claude_local_{i}_{v}' for i in range(1, local + 1) for v in ('home', 'state')]
    if names:
        out += ['volumes:'] + [f'  {n}:' for n in names]
    return '\n'.join(out) + '\n'


def compose_files(current, root):
    parts = [p for p in current.split(os.pathsep) if p] or ['compose.yaml']
    if AGENTS_FILE not in parts:
        parts.insert(1 if parts[0] == 'compose.yaml' else len(parts), AGENTS_FILE)
    if (root / OVERRIDE_FILE).exists() and OVERRIDE_FILE not in parts:
        parts.append(OVERRIDE_FILE)  # COMPOSE_FILE switches off its automatic merge
    return os.pathsep.join(parts)


def override_problems(root, agents, local):
    """Agents that compose.override.yaml names but that do not run: Compose
    stops on them (a service with neither an image nor a build)."""
    path = root / OVERRIDE_FILE
    if not path.exists():
        return []
    running = {f'claude-{i}' for i in range(1, agents + 1)} | {f'claude-local-{i}' for i in range(1, local + 1)}
    named = re.findall(r'(?m)^  (claude-(?:local-)?\d+):', path.read_text())
    return [n for n in named if n not in running]


def main(env_path):
    root = env_path.resolve().parent
    data = env_path.read_text() if env_path.exists() else ''
    before = data
    values = env_values(data)
    try:
        agents, local = agent_counts(values)
    except ValueError as e:
        sys.exit(str(e))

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
    files = compose_files(values.get('COMPOSE_FILE', ''), root)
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

    if data != before:
        env_path.write_text(data)
        changed = [k for k in ('AGENT_COUNT', 'LOCAL_AGENT_COUNT', 'COMPOSE_PROFILES', 'COMPOSE_FILE')
                   if env_values(data).get(k) != values.get(k)] + added
        print('Updated .env: ' + ', '.join(changed))
    if env_path.exists():
        env_path.chmod(0o600)

    text = compose_text(agents, local, extra_mounts(root))
    out = root / AGENTS_FILE
    if not out.exists() or out.read_text() != text:
        out.write_text(text)
        print(f'Wrote {AGENTS_FILE}: {agents} agent(s), {local} local-model agent(s)')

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
