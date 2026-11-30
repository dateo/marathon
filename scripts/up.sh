#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/common.sh
count="$(config_agent_count)"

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

# When downsizing (e.g. from 5 to 2), remove inactive services explicitly.
# `up --remove-orphans` alone is not always sufficient for profile changes.
extra=()
for ((i=count+1; i<=5; i++)); do extra+=("claude-$i"); done
if (( ${#extra[@]} )); then
  docker compose --profile instances-5 rm --stop --force "${extra[@]}"
fi
# The local agent's gateway token and workspace (its bind mount needs the folder).
python3 scripts/local-agents-config.py
export_claude_version
check_phei_src
# phei's config (also written by setup.sh); the compose file needs it to exist.
[[ -f phei/phei.yaml ]] || python3 scripts/phei-config.py
exec docker compose up -d --build --remove-orphans
