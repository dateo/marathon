#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

# Safe to rerun: preserve existing secrets and credentials, migrate missing keys.
python3 - <<'PYSETUP'
from pathlib import Path
import os
import re
import secrets
import shutil
import subprocess

home = Path.home()

def go_env(name, fallback):
    go = shutil.which('go')
    if go:
        try:
            value = subprocess.run([go, 'env', name], capture_output=True, text=True, check=True).stdout.strip()
            if value:
                return value
        except (OSError, subprocess.CalledProcessError):
            pass
    return str(fallback)

# Host paths bind-mounted into the agent containers (see x-agent-volumes in compose.yaml).
host_paths = {
    'HOST_GOROOT': go_env('GOROOT', '/usr/local/go'),
    'HOST_GOPATH': go_env('GOPATH', home / 'go'),
    'HOST_GOCACHE': go_env('GOCACHE', home / '.cache/go-build'),
    'HOST_SSH_PATH': str(home / '.ssh'),
    'HOST_KUBE_PATH': str(home / '.kube'),
    'HOST_GIT_CONFIG': str(home / '.gitconfig'),
}

p = Path('.env')
created = not p.exists()
if created:
    data = Path('.env.example').read_text()
    data = re.sub('CHANGE_ME_TO_A_RANDOM_64_HEX_STRING', lambda _m: secrets.token_hex(32), data)
    data = data.replace('${HOME}/src/gitlab.company.org', str(Path.home() / 'src/gitlab.company.org'))
    data = re.sub(r'(?m)^HOST_UID=1000$', 'HOST_UID=' + str(os.getuid()), data)
    data = re.sub(r'(?m)^HOST_GID=1000$', 'HOST_GID=' + str(os.getgid()), data)
    for key, value in host_paths.items():
        data = re.sub(rf'(?m)^{key}=.*$', lambda _m, k=key, v=value: f'{k}={v}', data)
    print('Created .env, populated host paths/UID/GID and a random MCP gateway key.')
else:
    data = p.read_text()
    # Existing installations keep their values. Only introduce the new knobs.
    defaults = {
      'DOCKER_REGISTRY': 'docker.io',
      'SHARED_REPOS_DIR': str(Path.home() / 'src/gitlab.company.org'),
      'CLAUDE_CODE_VERSION': 'latest',
      'MEGALINTER_CLIENT_TIMEOUT': '1300',
      'BROWSER_SHM_SIZE': '1gb',
      'SHARED_SKILLS_DIR': './skills',
      'AGENT_DISPLAY_MODE': 'email',
      'BROKER_TOKEN': secrets.token_hex(32),
      'BROKER_BIND': '127.0.0.1',
      'BROKER_PORT': '8791',
      'BROKER_ALLOW': '',
      'BROKER_QUESTION_WAIT': '300',
      'GITHUB_PERSONAL_ACCESS_TOKEN': '',
      'GITHUB_TOOLSETS': 'default',
      'GITHUB_HOST': '',
      **{f'AGENT_{i}_LABEL': f'claude-{i}' for i in range(1, 6)},
      **host_paths,
    }
    keys = set(re.findall(r'(?m)^([A-Za-z_][A-Za-z0-9_]*)=', data))
    added = [f'{key}={value}' for key, value in defaults.items() if key not in keys]
    if added:
        data = data.rstrip('\n') + '\n\n# Added by setup.sh (shared workspace + scaling)\n' + '\n'.join(added) + '\n'
        print('Added missing settings to existing .env: ' + ', '.join(x.split('=',1)[0] for x in added))
    else:
        print('.env already includes all required shared workspace and scaling settings.')
p.write_text(data)
p.chmod(0o600)
PYSETUP
# The agent services from AGENT_COUNT and LOCAL_AGENT_COUNT (compose.agents.yaml),
# then phei's link secret and a token per agent into .env, and its config.
python3 scripts/agents-config.py
python3 scripts/phei-config.py
printf 'Set real service credentials in .env and verify SHARED_REPOS_DIR exists before starting.\n'

# The settings as Compose will see them (read, never sourced: see common.sh).
source scripts/common.sh
export_env_file .env

# Warn about bind-mount sources that do not exist on this host.
for var in SHARED_REPOS_DIR HOST_GOROOT HOST_GOPATH HOST_GOCACHE HOST_SSH_PATH HOST_KUBE_PATH HOST_GIT_CONFIG; do
  path="${!var:-}"
  if [ -z "$path" ] || [ ! -e "$path" ]; then
    printf 'WARNING: %s=%s does not exist on this host.\n' "$var" "${path:-<unset>}" >&2
  fi
done
