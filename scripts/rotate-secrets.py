#!/usr/bin/env python3
"""Give the stack's own secrets in .env new random values.

Usage: scripts/rotate-secrets.py [path/to/.env]     (default: .env here)

For a .env that someone else may have read, for example an agent. Run it on
the host, then `make up`: phei-config.py and agents-config.py write phei's
config, the agents' tokens and compose.agents.yaml from the new values, and
make up recreates the services.

It changes only secrets the stack makes itself, keeps the old file as
.env.bak-<time> (0600), and prints key names, never values. Tokens other
services issued are listed at the end: revoke and replace those there.
"""
import base64
import os
import re
import secrets
import sys
import time
from pathlib import Path


def hex64():
    return secrets.token_hex(32)


def vapid():
    # A P-256 private key, as scripts/agents-config.py makes it.
    order = 0xFFFFFFFF00000000FFFFFFFFFFFFFFFFBCE6FAADA7179E84F3B9CAC2FC632551
    while True:
        raw = secrets.token_bytes(32)
        if 0 < int.from_bytes(raw, 'big') < order:
            return base64.urlsafe_b64encode(raw).rstrip(b'=').decode()


def phei():
    return 'phei_' + secrets.token_urlsafe(32)


def llm():
    return 'llm_' + secrets.token_urlsafe(32)


# The stack's own secrets and how setup.sh, agents-config.py and
# phei-config.py make them.
OWN = [
    (re.compile(r'^(BROKER_TOKEN|MCP_GATEWAY_KEY|DOCKER_GATE_TOKEN|BROKER_HOOK_SECRET|PHEI_SECRET)$'), hex64),
    (re.compile(r'^(PHEI_BROKER_TOKEN|PHEI_SPAWN_TOKEN|PHEI_TOKEN_(LOCAL_)?\d+)$'), phei),
    (re.compile(r'^LLM_TOKEN_LOCAL_\d+$'), llm),
    # A new Web Push key ends every browser's subscription: they subscribe again.
    (re.compile(r'^BROKER_WEBPUSH_PRIVATE_KEY$'), vapid),
]

# Secrets other services issued: rotate them where they were issued.
ISSUED = {
    'GITHUB_PERSONAL_ACCESS_TOKEN': 'GitHub: Settings > Developer settings > Personal access tokens',
    'GITLAB_PERSONAL_ACCESS_TOKEN': 'GitLab: Preferences > Access tokens',
    'SENTRY_AUTH_TOKEN': 'Sentry: User settings > Auth tokens',
    'SONARQUBE_TOKEN': 'SonarQube: My account > Security',
    'BROKER_OIDC_CLIENT_SECRET': 'your OIDC provider: the client\'s credentials',
    'VLLM_API_KEY': 'your model server',
}
ISSUED_FILES = {
    'BROKER_APNS_KEY_FILE': 'Apple Developer: Keys (APNs)',
    'ASC_KEY_PATH': 'App Store Connect: Users and Access > Integrations',
}


def main(path):
    text = path.read_text()
    out, rotated, issued = [], [], []
    for line in text.splitlines(keepends=True):
        m = re.match(r'^([A-Za-z_][A-Za-z0-9_]*)=(.*?)(\r?\n)?$', line)
        if m and m.group(2).strip():
            key, nl = m.group(1), m.group(3) or ''
            make = next((f for r, f in OWN if r.match(key)), None)
            if make:
                line = f'{key}={make()}{nl}'
                rotated.append(key)
            elif key in ISSUED or key in ISSUED_FILES:
                issued.append(key)
        out.append(line)
    if not rotated:
        sys.exit(f'{path}: none of the stack\'s own secrets are set; nothing changed')
    backup = path.with_name(f'{path.name}.bak-{time.strftime("%Y%m%d-%H%M%S")}')
    fd = os.open(backup, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as f:
        f.write(text)
    tmp = path.with_name(path.name + '.rotate-tmp')
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, 'w') as f:
        f.write(''.join(out))
    os.replace(tmp, path)
    print(f'New values in {path} for: {", ".join(rotated)}')
    print(f'The old file is {backup} (0600). Delete it once the stack runs.')
    print('Next: make up (rewrites phei/phei.yaml and compose.agents.yaml, recreates the services).')
    print('Then sign in to the web UI again with the new BROKER_TOKEN, revoke the tokens you made in')
    print('phei\'s inbox (Tokens page), and update any phone or script that uses a token above.')
    if issued:
        print('\nIssued elsewhere, rotate them there and put the new values in .env:')
        for key in issued:
            print(f'  {key}: {ISSUED.get(key) or ISSUED_FILES[key]}')


if __name__ == '__main__':
    main(Path(sys.argv[1] if len(sys.argv) > 1 else '.env'))
