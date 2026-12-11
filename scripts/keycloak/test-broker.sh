#!/usr/bin/env bash
# Build the session-broker and start it as a test broker that signs in through
# the Keycloak of scripts/keycloak/compose.yaml. Local ports and test values
# only; it does not touch a running stack. Ctrl-C stops it.
#
#   BROKER_OIDC_ONLY=true scripts/keycloak/test-broker.sh   # without token sign-in
#
# Then open http://127.0.0.1:18791/ and choose "Sign in with SSO":
#   ada / ada   allowed by e-mail          bob / bob    allowed by group
#   rita / rita allowed by client role     otto / otto  allowed by client role via group
#   ray / ray   allowed by realm role
#   eve / eve   refused (other group)      mal / mal    refused (e-mail not verified)
# The broker embeds broker/web/: run `make web` first if the web UI changed.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/marathon-oidc.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

issuer=http://127.0.0.1:18180/realms/marathon
# Keycloak needs a while after `up -d` to start and import the realm: wait for
# it (KEYCLOAK_WAIT seconds, default 120) instead of failing at once.
wait_s=${KEYCLOAK_WAIT:-120}
deadline=$((SECONDS + wait_s))
until curl -fs -o /dev/null "$issuer/.well-known/openid-configuration" 2>/dev/null; do
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "Keycloak did not answer at $issuer within ${wait_s}s. Is it running?" >&2
    echo "  docker compose -f scripts/keycloak/compose.yaml up -d" >&2
    echo "  docker compose -f scripts/keycloak/compose.yaml logs keycloak" >&2
    exit 1
  fi
  [ "$SECONDS" -eq 0 ] || printf '.' >&2
  sleep 2
done
[ "$SECONDS" -lt 2 ] || echo " Keycloak is up." >&2

(cd "$root/broker" && go build -o "$tmp/test-broker" .)
echo "Test broker: http://127.0.0.1:18791/ (token sign-in: uitest-0123456789abcdef). Ctrl-C stops."
cd "$tmp"
HOME="$tmp" \
BROKER_HOOK_SECRET=hooktest BROKER_UI_TOKEN=uitest-0123456789abcdef \
BROKER_HOOK_ADDR=127.0.0.1:18790 BROKER_UI_ADDR=127.0.0.1:18791 \
BROKER_ALLOW= BROKER_BIND= PHEI_URL= PHEI_TOKEN= \
BROKER_OIDC_ISSUER=$issuer \
BROKER_OIDC_CLIENT_ID=marathon BROKER_OIDC_CLIENT_SECRET=marathon-local-keycloak-test \
BROKER_OIDC_REDIRECT_URL=http://127.0.0.1:18791/api/oidc/callback \
BROKER_OIDC_ALLOW_EMAILS=ada@example.org BROKER_OIDC_ALLOW_GROUPS=marathon-users \
BROKER_OIDC_ALLOW_ROLES="inbox-user realm:marathon-admin" \
BROKER_OIDC_ONLY=${BROKER_OIDC_ONLY:-false} \
"$tmp/test-broker"
