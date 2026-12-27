#!/usr/bin/env bash
set -euo pipefail
source scripts/docker-e2e-common.sh

# Inspect complete JSON events. A ready destination can have an offline source.
wait_for_cycle() {
    local condition=$1 deadline=$((SECONDS + 75))
    while (( SECONDS < deadline )); do
        if compose logs --no-log-prefix --no-color node-b |
            jq -R 'fromjson? | select(.msg == "pull_cycle")' |
            jq -se "any(.[]; $condition)" >/dev/null; then
            return 0
        fi
        sleep 2
    done
    echo "No matching pull cycle within 75 seconds: $condition" >&2
    return 1
}

step="enable publication and automatic pull on fresh volumes"
COMPOSE_PROJECT_NAME="$project" bash scripts/up-replication.sh -f compose.e2e.yaml
a="http://$(compose port node-a 8080)"
b="http://$(compose port node-b 8080)"
ready "$a"
node_a=$(jq -er '.node_id' "$body")
ready "$b"
node_b=$(jq -er '.node_id' "$body")
[[ $node_a != "$node_b" ]]

step="select only one of two uploads while B is offline"
compose stop node-b
upload "$a" local-only
local_id=$id
upload "$a" selected
request 200 "$a/catalog/$id" -X PUT
jq -e '.shared == true' "$body" >/dev/null

step="start B with A offline and verify the failed scan"
compose stop node-a
compose start node-b
b="http://$(compose port node-b 8080)"
ready "$b"
wait_for_cycle '.outcome == "unavailable" and .received == 0'
request 404 "$b/objects/$id"
request 404 "$b/objects/$local_id"

step="restore A and let the running B catch up without a manual transfer"
compose start node-a
a="http://$(compose port node-a 8080)"
ready "$a"
jq -e --arg previous "$node_a" '.node_id == $previous' "$body" >/dev/null
wait_for_cycle '.outcome == "complete" and .advertised == 1 and .received == 1'
download "$b"
request 404 "$b/objects/$local_id"

step="unshare, recreate B and confirm an empty scan with the copy intact"
request 200 "$a/catalog/$id" -X DELETE
jq -e '.shared == false' "$body" >/dev/null
download "$a"
# The new container starts with fresh logs and the existing volume.
STORGO_PULL_ID="$node_a" docker compose -p "$project" "${test_files[@]}" -f compose.pull.yaml \
    up -d --force-recreate --no-deps node-b
b="http://$(compose port node-b 8080)"
ready "$b"
jq -e --arg previous "$node_b" '.node_id == $previous' "$body" >/dev/null
wait_for_cycle '.outcome == "complete" and .advertised == 0 and .received == 0'
download "$b"
request 404 "$b/objects/$local_id"
