#!/usr/bin/env python3
"""Writes phei's config (phei/phei.yaml) from .env, for the phei service.

Missing secrets are added to .env first: PHEI_SECRET (signs answer links),
PHEI_TOKEN_<n> and PHEI_TOKEN_LOCAL_<n> (one per agent, AGENT_COUNT and
LOCAL_AGENT_COUNT as scripts/agents-config.py counts them), PHEI_BROKER_TOKEN (the session-broker's) and
PHEI_SPAWN_TOKEN (phei's for the broker's /hook/spawn).
Existing values are kept. The config holds only the tokens' SHA-256, as phei
expects. The user's channels come from phei/channels.yaml next to the config
(drivers:, addresses:, routes:); their secrets go in phei/phei.env. Safe to
rerun: nothing changes when nothing is missing.

PHEI_SECRET stays out of the file when phei can read it from its environment
(secret_env; compose passes PHEI_SECRET to the phei container only). phei/phei.yaml
must be readable by phei's uid 65532, so it is world-readable; with an inline
secret anyone on the host could forge answer links. PHEI_SECRET_ENV in .env:
on, off, or auto (default: on when PHEI_SRC is a local checkout whose config
knows secret_env, else off, because an older phei ignores secret_env and would
sign with a new random secret on every start).

usage: phei-config.py [.env] [phei/phei.yaml]
"""
import getpass
import hashlib
import importlib.util
import os
import re
import secrets
import sys
from pathlib import Path

_spec = importlib.util.spec_from_file_location('agents_config', Path(__file__).resolve().with_name('agents-config.py'))
agents_config = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(agents_config)
AGENT_TOKEN_RE = re.compile(r'^PHEI_TOKEN_(LOCAL_)?\d+$')


def agent_tokens(values):
    """The agents' token keys for the counts in .env."""
    try:
        agents, local = agents_config.agent_counts(values)
    except ValueError as e:
        sys.exit(str(e))
    return [f'PHEI_TOKEN_{i}' for i in range(1, agents + 1)] + [f'PHEI_TOKEN_LOCAL_{i}' for i in range(1, local + 1)]

# phei's token for the broker's /hook/spawn (team leaders starting sessions);
# only phei and the broker get it, never an agent.
SPAWN_TOKEN = 'PHEI_SPAWN_TOKEN'
CHANNEL_KEYS = ('drivers', 'addresses', 'routes')


def channels_blocks(path):
    """The top-level blocks of phei/channels.yaml (the user's channels, in phei's
    own format): key -> its lines below the key. Copied as text, no YAML parser,
    so each section must start with a bare "drivers:", "addresses:" or "routes:"
    line, once. Anything else at the left margin stops the script before it
    writes, rather than dropping or misplacing the user's channels."""
    blocks, key = {}, None
    if not path.exists():
        return blocks
    for n, line in enumerate(path.read_text(encoding='utf-8-sig').splitlines(), 1):
        if not line.strip() or line.lstrip().startswith('#'):
            if key and line.strip():
                blocks[key].append(line)
            continue
        if line[0] in ' \t':
            if key is None:
                sys.exit(f'{path}:{n}: indented line before any section')
            blocks[key].append(line)
            continue
        top = re.match(r'^([a-z]+):\s*(#.*)?$', line)
        if not top or top.group(1) not in CHANNEL_KEYS:
            sys.exit(f'{path}:{n}: "{line.strip()}" cannot be merged: each section is a line of its own, '
                     f'one of {", ".join(k + ":" for k in CHANNEL_KEYS)}, with its entries indented below')
        key = top.group(1)
        if key in blocks:
            sys.exit(f'{path}:{n}: "{key}:" appears twice; put all entries in one {key}: section')
        blocks[key] = []
    return blocks


def indented(lines, by):
    return ''.join(' ' * by + line + '\n' for line in lines)


def setting(values, key):
    """A setting as scripts/common.sh reads it: the environment first, then .env."""
    value = os.environ[key] if key in os.environ else values.get(key, '')
    return value.strip().strip('"\'').replace('${HOME}', os.path.expanduser('~'))


def phei_reads_secret_env(values, base):
    """Whether the phei that PHEI_SRC builds takes its secret from secret_env."""
    mode = setting(values, 'PHEI_SECRET_ENV').lower() or 'auto'
    if mode in ('on', 'off'):
        return mode == 'on'
    if mode != 'auto':
        sys.exit(f'PHEI_SECRET_ENV={mode}: choose on, off or auto')
    src = setting(values, 'PHEI_SRC')
    if not src or re.match(r'^(https?|ssh|git)://|^git@', src):
        return False
    config = (base / src).resolve() / 'internal' / 'config' / 'config.go'
    try:
        return 'yaml:"secret_env"' in config.read_text()
    except OSError:
        return False


def main(env_path, out_path):
    data = env_path.read_text() if env_path.exists() else ''
    values = dict(re.findall(r'(?m)^([A-Za-z_][A-Za-z0-9_]*)=(.*)$', data))
    wanted = {'PHEI_SECRET': lambda: secrets.token_hex(32)}
    wanted.update({key: lambda: 'phei_' + secrets.token_urlsafe(32)
                   for key in ['PHEI_BROKER_TOKEN'] + agent_tokens(values) + [SPAWN_TOKEN]})
    added = {key: make() for key, make in wanted.items() if not values.get(key)}
    if added:
        data = data.rstrip('\n') + '\n\n# phei (scripts/phei-config.py): link secret and access tokens\n'
        data += ''.join(f'{key}={value}\n' for key, value in added.items())
        env_path.write_text(data)
        env_path.chmod(0o600)
        values.update(added)
        print('Added to .env: ' + ', '.join(added))

    channels = channels_blocks(out_path.parent / 'channels.yaml')
    user = values.get('USER_NAME') or getpass.getuser()
    sha = lambda key: hashlib.sha256(values[key].encode()).hexdigest()
    # Every agent token in .env, also of agents removed since: adding one back
    # finds its token still valid.
    agent_keys = sorted((k for k in values if AGENT_TOKEN_RE.match(k) and values[k]),
                        key=lambda k: (k.startswith('PHEI_TOKEN_LOCAL_'), int(k.rsplit('_', 1)[1])))
    hashes = ''.join(f'      - {sha(key)}\n' for key in agent_keys)
    if phei_reads_secret_env(values, env_path.resolve().parent):
        secret = '# From phei\'s environment (compose.yaml), not from this world-readable file.\nsecret_env: PHEI_SECRET'
    else:
        secret = 'secret: "%s"' % values['PHEI_SECRET']
    config = f'''# Written by scripts/phei-config.py from .env; rerun it after changing tokens.
listen: 0.0.0.0:7777
public_url: {values.get('PHEI_PUBLIC_URL') or 'http://phei:7777'}
{secret}
plugin_dir: /usr/lib/phei/plugins
state_file: /var/lib/phei/phei.db

# Team leaders start sessions on their team's agents through the broker.
spawner:
  url: http://session-broker:8790/hook/spawn
  token_env: {SPAWN_TOKEN}

users:
  - id: "{user}"
    # One token per agent (PHEI_TOKEN_<n>, PHEI_TOKEN_LOCAL_<n>): they may read teams.
    token_sha256:
{hashes}    # The session-broker's token: the web UI acting for the user, the only
    # one that may make and change teams.
    admin_sha256:
      - {sha("PHEI_BROKER_TOKEN")}
'''
    if 'addresses' in channels:
        config += '    addresses:\n' + indented(channels['addresses'], 4)
    config += '    routes:\n' + (indented(channels['routes'], 4) if 'routes' in channels else '      - driver: inbox\n')
    if 'drivers' in channels:
        config += '\n# From phei/channels.yaml.\ndrivers:\n' + indented(channels['drivers'], 0)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    if not out_path.exists() or out_path.read_text() != config:
        out_path.write_text(config)
        print(f'Wrote {out_path}')
    # phei runs as uid 65532 and must read the bind-mounted file.
    os.chmod(out_path, 0o644)


if __name__ == '__main__':
    root = Path(__file__).resolve().parents[1]
    env = Path(sys.argv[1]) if len(sys.argv) > 1 else root / '.env'
    out = Path(sys.argv[2]) if len(sys.argv) > 2 else root / 'phei/phei.yaml'
    main(env, out)
