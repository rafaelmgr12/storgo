#!/usr/bin/env bash
set -euo pipefail

# The end-to-end test supplies its disposable data mounts here.
compose=(docker compose -f compose.yaml "$@" -f compose.pull.yaml)

start_node() {
    local node=$1 deadline
    "${compose[@]}" up --build -d "$node"
    # Probe inside the Alpine container. Host ports can be customized or ephemeral.
    deadline=$((SECONDS + 120))
    until "${compose[@]}" exec -T "$node" wget -Y off -q -T 2 -O /dev/null http://127.0.0.1:8080/ready; do
        if (( SECONDS >= deadline )); then
            echo "$node did not become ready. Check docker compose logs $node." >&2
            return 1
        fi
        sleep 1
    done
}

start_node node-a
source_id=$("${compose[@]}" exec -T node-a cat /data/node-id)
if [[ ! $source_id =~ ^[0-9a-f]{64}$ ]]; then
    echo "Invalid node-a identity in /data/node-id. Check the publisher data directory." >&2
    exit 1
fi

export STORGO_PULL_ID="$source_id"
start_node node-b
echo "B polls node-a:7000. Select uploads on A with PUT /catalog/{id}."
echo "Open docs/replication.http and follow the requests in order."
