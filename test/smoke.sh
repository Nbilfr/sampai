#!/bin/sh
# Walks through a running service from the outside: a guest gets a team, sends
# through the public API, and the message reaches the built-in receiver.
set -eu
base=${1:-http://localhost:8080}
jar=$(mktemp)
json() { curl -fsS -b "$jar" -c "$jar" -H 'Content-Type: application/json' "$@"; }

app=$(json -X POST "$base/api/guest" -d '{}' | jq -er .app)
json -X POST "$base/api/apps/$app/endpoints" -d '{"receiver":"terima","description":"Penerima","event_types":[],"max_concurrency":5}' >/dev/null
token=$(json -X POST "$base/api/apps/$app/keys" -d '{"name":"smoke"}' | jq -er .token)
id=$(curl -fsS -X POST "$base/v1/messages" -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -d '{"type":"deploy.selesai","data":{"versi":"1"}}' | jq -er .id)
i=0
until json "$base/api/apps/$app/messages/$id" | jq -e 'any(.deliveries[]; .status == "sampai")' >/dev/null; do
  i=$((i + 1))
  [ "$i" -lt 30 ] || { echo "message $id was not delivered" >&2; json "$base/api/apps/$app/messages/$id" >&2; exit 1; }
  sleep 1
done
curl -fsS "$base/" | grep -q '<div id="app">'
echo "ok: $id delivered"
