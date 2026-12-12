#!/usr/bin/env bash
# Build the session-broker, start it as a test broker on local ports with test
# tokens, and feed it demo data (demo.py) until Ctrl-C. Needs Go and Python 3;
# no Docker, and it does not touch a running stack (other ports, other tokens).
#
#   scripts/demo/start.sh
#   open http://127.0.0.1:18791/#token=uitest-0123456789abcdef
#
# The broker embeds broker/web/: run `make web` first if the web UI changed.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/marathon-demo.XXXXXX")

hook_addr=127.0.0.1:18790
ui_addr=127.0.0.1:18791
fake_addr=127.0.0.1:18792  # demo.py answers here as phei and as vLLM
hook_secret=hooktest
ui_token=uitest-0123456789abcdef

broker_pid=""
demo_pid=""
cleanup() {
  trap - EXIT INT TERM
  [ -n "$demo_pid" ] && kill "$demo_pid" 2>/dev/null || true
  [ -n "$broker_pid" ] && kill "$broker_pid" 2>/dev/null || true
  wait 2>/dev/null || true
  rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

echo "Building the broker into $tmp"
(cd "$root/broker" && go build -o "$tmp/test-broker" .)

# The broker keeps everything in memory; HOME and the working folder point into
# the temp folder anyway, so nothing of the real stack is read or written.
(cd "$tmp" && HOME="$tmp" \
  BROKER_HOOK_SECRET=$hook_secret BROKER_UI_TOKEN=$ui_token \
  BROKER_HOOK_ADDR=$hook_addr BROKER_UI_ADDR=$ui_addr \
  BROKER_ALLOW= BROKER_BIND= PHEI_URL=http://$fake_addr PHEI_TOKEN=pheitest \
  VLLM_URL=http://$fake_addr VLLM_API_KEY=vllmtest LLM_TOKEN_LOCAL_1=localtest \
  exec "$tmp/test-broker") >"$tmp/broker.log" 2>&1 &
broker_pid=$!

python3 "$here/demo.py" --hook "http://$hook_addr" --ui "http://$ui_addr" \
  --hook-secret "$hook_secret" --ui-token "$ui_token" --fake "$fake_addr" &
demo_pid=$!

echo "Test broker: http://$ui_addr/#token=$ui_token (log: $tmp/broker.log). Ctrl-C stops."
wait -n "$broker_pid" "$demo_pid" || true
