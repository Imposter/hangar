#!/bin/sh
# Creates the demo user in Gatehouse and sets their password, through the admin API and the
# invite link. Safe to run again. Demo only.
set -eu

GATEHOUSE_URL=${GATEHOUSE_URL:-http://localhost:8081}
ADMIN_TOKEN=${ADMIN_TOKEN:-hangar-demo-admin-token}
DEMO_EMAIL=${DEMO_EMAIL:-demo@example.com}
DEMO_PASSWORD=${DEMO_PASSWORD:-correct-horse-hangar-demo}

body=$(mktemp)
trap 'rm -f "$body"' EXIT

status=$(curl -sS -o "$body" -w '%{http_code}' \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d "{\"email\":\"$DEMO_EMAIL\",\"name\":\"Demo User\"}" \
  "$GATEHOUSE_URL/admin/api/v1/users")

case $status in
  409) echo "demo user $DEMO_EMAIL already exists"; exit 0 ;;
  201) ;;
  *) echo "invite failed: HTTP $status: $(cat "$body")" >&2; exit 1 ;;
esac

token=$(sed -n 's/.*"link":"[^"]*#token=\([^"]*\)".*/\1/p' "$body")
[ -n "$token" ] || { echo "no invite link in: $(cat "$body")" >&2; exit 1; }

curl -sSf -o /dev/null -H 'X-Gatehouse: 1' -H 'Content-Type: application/json' \
  -d "{\"token\":\"$token\",\"password\":\"$DEMO_PASSWORD\"}" \
  "$GATEHOUSE_URL/api/v1/password/reset"

echo "demo user ready: $DEMO_EMAIL / $DEMO_PASSWORD"
