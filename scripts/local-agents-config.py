#!/usr/bin/env python3
"""Sets up the local-model agents (claude-local-N, see compose.yaml).

Adds LLM_TOKEN_LOCAL_1 (the agent's token for the broker's /llm gateway) to .env
when missing or empty, and creates LOCAL_REPOS_DIR, the agents' only workspace.
An empty line for the token (as in .env.example) is filled in where it is, so the
key is never in .env twice. Idempotent.
The vLLM settings (VLLM_URL, VLLM_API_KEY) are yours to put in .env.

Usage: scripts/local-agents-config.py [path/to/.env]
"""
import os
import re
import secrets
import sys
from pathlib import Path

TOKENS = ['LLM_TOKEN_LOCAL_1']


def main(env_path):
    data = env_path.read_text() if env_path.exists() else ''
    values = dict(re.findall(r'(?m)^([A-Za-z_][A-Za-z0-9_]*)=(.*)$', data))
    added = {key: 'llm_' + secrets.token_urlsafe(32) for key in TOKENS if not values.get(key)}
    missing = {}
    for key, value in added.items():
        # An empty KEY= line gets the value in place; only a missing key is appended.
        data, n = re.subn(rf'(?m)^{key}=[ \t]*$', f'{key}={value}', data, count=1)
        if not n:
            missing[key] = value
    if missing:
        data = data.rstrip('\n') + '\n\n# Local-model agents (scripts/local-agents-config.py): /llm gateway tokens\n'
        data += ''.join(f'{key}={value}\n' for key, value in missing.items())
    if added:
        env_path.write_text(data)
        print('Added to .env: ' + ', '.join(added))
    env_path.chmod(0o600)
    repos = values.get('LOCAL_REPOS_DIR', '').strip().strip('"').strip("'") or '${HOME}/src/local'
    repos = Path(os.path.expanduser(os.path.expandvars(repos)))
    if not repos.is_dir():
        repos.mkdir(parents=True)
        print(f'Created {repos}')


if __name__ == '__main__':
    root = Path(__file__).resolve().parents[1]
    main(Path(sys.argv[1]) if len(sys.argv) > 1 else root / '.env')
