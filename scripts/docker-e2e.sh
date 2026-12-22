#!/usr/bin/env bash
set -euo pipefail

for tool in docker curl jq cmp; do
    command -v "$tool" >/dev/null || { echo "Missing command: $tool" >&2; exit 1; }
done
if command -v sha256sum >/dev/null; then
    hash=(sha256sum)
else
    command -v shasum >/dev/null || { echo "Install sha256sum or shasum" >&2; exit 1; }
    hash=(shasum -a 256)
fi

project="storgo-e2e-$$-$RANDOM-$RANDOM"
work=$(mktemp -d)
body="$work/response"
export STORGO_NODE_A_PORT=0 STORGO_NODE_B_PORT=0

compose() {
    docker compose -f compose.yaml -p "$project" "$@"
}

cleanup() {
    local status=$?
    if (( status != 0 )); then
        echo "FAILED: $step" >&2
        compose logs --tail 20 >&2 || echo "Could not read Compose logs" >&2
    fi
    compose down --volumes --rmi local || status=1
    rm -f "$body" "$work/input"
    rmdir "$work"
    exit "$status"
}

request() {
    local expected=$1 url=$2 actual
    shift 2
    actual=$(curl -sS --max-time 15 -o "$body" -w '%{http_code}' "$@" "$url")
    if [[ $actual != "$expected" ]]; then
        echo "$url: expected HTTP $expected, got $actual" >&2
        return 1
    fi
    echo "  HTTP $actual $url"
}

ready() {
    request 200 "$1/ready" --fail --retry 15 --retry-delay 1 --retry-all-errors --retry-max-time 30
    jq -e '.status == "ready"' "$body" >/dev/null
    request 200 "$1/health"
    jq -e '.status == "ok" and (.node_id | test("^[0-9a-f]{64}$"))' "$body" >/dev/null
}

upload() {
    printf 'storgo\0%s\n' "$2" > "$work/input"
    request 201 "$1/objects" --data-binary "@$work/input"
    id=$(jq -er '.id' "$body")
    local digest
    digest=$("${hash[@]}" "$work/input")
    [[ $id == "${digest%% *}" ]] || { echo "Upload ID does not match SHA-256" >&2; return 1; }
}

download() {
    request 200 "$1/objects/$id"
    cmp "$work/input" "$body"
}

step="start isolated Compose project $project"
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
echo "$step"
compose up --build -d
addr_a=$(compose port node-a 8080)
addr_b=$(compose port node-b 8080)
a="http://$addr_a"
b="http://$addr_b"

step="check readiness and distinct node identities"
ready "$a"
node_a=$(jq -er '.node_id' "$body")
ready "$b"
node_b=$(jq -er '.node_id' "$body")
[[ $node_a != "$node_b" ]]

step="upload to A, replicate to B and compare bytes"
upload "$a" push
download "$a"
request 404 "$b/objects/$id"
request 200 "$a/replicate/$id?peer=node-b:7000" -X POST
download "$b"

step="recreate B and verify its identity and stored bytes"
compose up -d --no-deps --force-recreate node-b
addr_b=$(compose port node-b 8080)
b="http://$addr_b"
ready "$b"
jq -e --arg previous "$node_b" '.node_id == $previous' "$body" >/dev/null
download "$b"

step="fetch a different object from B into A"
upload "$b" pull
request 404 "$a/objects/$id"
request 200 "$a/fetch/$id?peer=node-b:7000" -X POST
download "$a"

step="reconcile after an unavailable peer, then retry successfully"
upload "$a" reconcile
request 404 "$b/objects/$id"
request 502 "$a/reconcile/$id" -H 'Content-Type: application/json' \
    -d '{"peers":["127.0.0.1:1","node-b:7000"]}'
download "$b"
request 200 "$a/reconcile/$id" -H 'Content-Type: application/json' \
    -d '{"peers":["node-b:7000"]}'

step="verify HTTP and replication counters on A"
request 200 "$a/metrics"
grep -Fx 'storgo_http_requests_total{method="POST",route="/reconcile/{id}",status="5xx"} 1' "$body"
grep -Fx 'storgo_replication_attempts_total{outcome="success"} 3' "$body"
grep -Fx 'storgo_replication_attempts_total{outcome="failure"} 1' "$body"
