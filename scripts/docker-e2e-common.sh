#!/usr/bin/env bash
# Shared setup and cleanup for the isolated Docker test scripts.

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
# Keep the developer's config.yaml out of the tests.
export STORGO_BUILD_CONFIG=config.yaml.example

test_files=(-f compose.yaml -f compose.e2e.yaml)

compose() {
    docker compose "${test_files[@]}" -p "$project" "$@"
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
