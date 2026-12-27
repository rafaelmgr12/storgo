#!/usr/bin/env bash
set -euo pipefail
source scripts/docker-e2e-common.sh

# Replace the shared helper so that cleanup also removes the folder volumes.
compose() {
    docker compose "${test_files[@]}" -f compose.folder.yaml -p "$project" "$@"
}

# A one-page PDF. Every version must have the same length to keep its offsets.
pdf() {
    [[ ${#1} == 6 ]] || { echo "PDF text must have 6 characters" >&2; return 1; }
    cat <<PDF
%PDF-1.4
1 0 obj
<< /Type /Catalog /Pages 2 0 R >>
endobj
2 0 obj
<< /Type /Pages /Kids [3 0 R] /Count 1 >>
endobj
3 0 obj
<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>
endobj
4 0 obj
<< /Length 37 >>
stream
BT /F1 24 Tf 72 720 Td ($1) Tj ET
endstream
endobj
5 0 obj
<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>
endobj
xref
0 6
0000000000 65535 f 
0000000009 00000 n 
0000000058 00000 n 
0000000115 00000 n 
0000000241 00000 n 
0000000328 00000 n 
trailer
<< /Size 6 /Root 1 0 R >>
startxref
398
%%EOF
PDF
}

put_file() { pdf "$3" | compose exec -T "$1" sh -c "cat > /sync/$2"; }

# expect_file NODE NAME TEXT compares digests inside and outside the container.
expect_file() {
    local want got
    want=$(pdf "$3" | "${hash[@]}")
    got=$(compose exec -T "$1" sha256sum "/sync/$2")
    [[ ${want%% *} == "${got%% *}" ]] || { echo "$1: unexpected content in $2" >&2; return 1; }
}

# The timers run every 30 seconds, one after the other on A and B.
wait_for_status() {
    local condition=$1 deadline=$((SECONDS + 100))
    until curl -fsS --max-time 5 -o "$body" "$a/sync/status" && jq -e "$condition" "$body" >/dev/null; do
        if (( SECONDS >= deadline )); then
            echo "A never reported: $condition" >&2
            cat "$body" >&2
            return 1
        fi
        sleep 1
    done
}

url() { echo "http://$(compose port "$1" 8080)"; }

step="read both node IDs before any role is on"
docker compose "${test_files[@]}" -p "$project" up --build -d
a=$(url node-a)
b=$(url node-b)
ready "$a"
STORGO_SYNC_FROM_ID=$(jq -er '.node_id' "$body")
ready "$b"
STORGO_SYNC_TO_ID=$(jq -er '.node_id' "$body")
export STORGO_SYNC_FROM_ID STORGO_SYNC_TO_ID
request 404 "$a/sync/status"
compose stop

step="save a PDF on A while B is off, then restart A"
compose up -d node-a
put_file node-a report.pdf first.
compose restart node-a
a=$(url node-a)
ready "$a"
wait_for_status '.scanned_at != null and .counts.waiting == 1 and .all_saved == false'

step="start B and wait for its receipt"
compose up -d node-b
wait_for_status '.all_saved and .files[0].state == "saved" and .files[0].revision == 1'
expect_file node-b report.pdf first.

step="edit the PDF on both nodes and keep both versions"
put_file node-b report.pdf local.
put_file node-a report.pdf second
wait_for_status '.all_saved and .files[0].state == "conflict" and .files[0].revision == 2'
expect_file node-b report.pdf local.
expect_file node-b report.storgo-conflict-r2.pdf second

step="report a folder that B cannot write"
compose exec -T node-b chmod 0500 /sync
put_file node-a other.pdf other.
compose restart node-a
a=$(url node-a)
ready "$a"
wait_for_status '.scanned_at != null and .counts.waiting + .counts.blocked == 1'
compose restart node-b
wait_for_status '.files[0].state == "blocked" and .files[0].reason == "permission" and .all_saved == false'

step="save the file once the folder is writable again"
compose exec -T node-b chmod 0700 /sync
compose restart node-b
wait_for_status '.all_saved and .files[0].state == "saved"'
expect_file node-b other.pdf other.
[[ $(compose exec -T node-b ls /sync | wc -l) -eq 3 ]] || { echo "B has unexpected files" >&2; exit 1; }
