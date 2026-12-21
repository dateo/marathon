#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/common.sh
# The keys scripts/agents-config.py (below) writes into .env. They are read
# again after it ran, unless they came from the shell, which wins as in Compose:
# otherwise Compose would run with the COMPOSE_FILE from before, without the
# file that defines a network the new compose.agents.yaml already uses.
generated_keys=(AGENT_COUNT LOCAL_AGENT_COUNT COMPOSE_PROFILES COMPOSE_FILE DOCKER_GATE_TOKEN BROKER_HOOK_SECRET BROKER_WEBPUSH_PRIVATE_KEY)
from_shell=()
for key in "${generated_keys[@]}"; do
  [[ -n "${!key+x}" ]] && from_shell+=("$key")
done
# The settings as Compose will see them (read, never sourced: see common.sh),
# so a path like /home/${USER_NAME}/src resolves here as it does in Compose.
export_env_file .env

if [[ ! -d "$(python3 - <<'PY'
from pathlib import Path
import os
import re
p=Path('.env')
lines=p.read_text().splitlines()
value=os.environ.get('SHARED_REPOS_DIR') or next((line.split('=',1)[1] for line in reversed(lines) if line.startswith('SHARED_REPOS_DIR=')), '')
value=os.path.expanduser(os.path.expandvars(value.strip().strip('"').strip("'")))
print(value)
PY
)" ]]; then
  echo 'SHARED_REPOS_DIR does not exist on the host. Create it or update .env before starting.' >&2
  exit 2
fi

# Both host-side bind mounts must exist; don't implicitly create wrong paths.
python3 - <<'PY_SKILLS'
import os
from pathlib import Path
lines = Path('.env').read_text().splitlines()
value = os.environ.get('SHARED_SKILLS_DIR') or next((line.split('=', 1)[1] for line in reversed(lines) if line.startswith('SHARED_SKILLS_DIR=')), './skills')
resolved = Path(os.path.expandvars(os.path.expanduser(value.strip().strip('"').strip("'")))).resolve()
if not resolved.is_dir():
    raise SystemExit(f'SHARED_SKILLS_DIR does not exist: {resolved}. Update .env or create the folder.')
PY_SKILLS

# The agent services (compose.agents.yaml) from AGENT_COUNT and
# LOCAL_AGENT_COUNT, the local agents' gateway tokens and their workspace.
# Agents above the count are orphans now: --remove-orphans removes their
# containers; their volumes (login, sessions) stay for when they come back.
python3 scripts/agents-config.py
for key in "${generated_keys[@]}"; do
  [[ " ${from_shell[*]} " == *" $key "* ]] || unset "$key"
done
export_env_file .env
export_claude_version
check_phei_src
# phei's config: a token per agent, so it changes with the number of agents.
phei_out="$(python3 scripts/phei-config.py)"
[[ -n "$phei_out" ]] && printf '%s\n' "$phei_out"
# Build first while everything runs, restart once no team session is in a
# turn (a restart cuts a turn off), then resume the sessions it stopped
# (scripts/agent-restart.py, UP_WAIT, UP_RESUME).
docker compose build
python3 scripts/agent-restart.py wait
sessions="$(mktemp)"
trap 'rm -f "$sessions"' EXIT
python3 scripts/agent-restart.py save "$sessions"
docker compose up -d --remove-orphans
# phei reads its config at start; a running phei must see new agents' tokens.
if [[ "$phei_out" == *Wrote* ]]; then
  docker compose restart phei
fi
# The sessions the restart stopped, once their relays report them.
python3 scripts/agent-restart.py resume "$sessions" || true
