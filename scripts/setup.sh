#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

# Safe to rerun: preserve existing secrets and credentials, migrate missing keys.
python3 - <<'PYSETUP'
from pathlib import Path
import os
import re
import secrets

p = Path('.env')
created = not p.exists()
if created:
    data = Path('.env.example').read_text()
    data = data.replace('CHANGE_ME_TO_A_RANDOM_64_HEX_STRING', secrets.token_hex(32))
    data = data.replace('${HOME}/src/gitlab.company.org', str(Path.home() / 'src/gitlab.company.org'))
    data = re.sub(r'(?m)^HOST_UID=1000$', 'HOST_UID=' + str(os.getuid()), data)
    data = re.sub(r'(?m)^HOST_GID=1000$', 'HOST_GID=' + str(os.getgid()), data)
    print('Created .env, populated host paths/UID/GID and a random MCP gateway key.')
else:
    data = p.read_text()
    # Existing installations keep their values. Only introduce the new knobs.
    defaults = {
      'COMPOSE_PROFILES': 'instances-2',
      'SHARED_REPOS_DIR': str(Path.home() / 'src/gitlab.company.org'),
      'CLAUDE_CODE_VERSION': 'latest',
      'MEGALINTER_CLIENT_TIMEOUT': '1300',
      'BROWSER_SHM_SIZE': '1gb',
      'SHARED_SKILLS_DIR': './skills',
      'AGENT_DISPLAY_MODE': 'email',
      **{f'AGENT_{i}_LABEL': f'claude-{i}' for i in range(1, 6)},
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
printf 'Set real service credentials in .env and verify SHARED_REPOS_DIR exists before starting.\n'
