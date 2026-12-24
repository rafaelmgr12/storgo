#!/usr/bin/env bash
set -euo pipefail
source scripts/docker-e2e-common.sh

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
