---
name: verify-change
description: Choose and run the right checks for a Storgo change. Use after editing Go, SQL, Docker, Makefile or agent files, and before opening a pull request.
---

# Verify a change

1. List what changed with `git status --short` and `git diff --stat master`.
2. While iterating, test only the affected packages with
   `go test -race ./path/to/package`.
3. Before finishing, run each row that applies:

   | Changed | Run |
   | --- | --- |
   | Any Go file | `gofmt -l .` (must print nothing), `make lint`, then `make check` |
   | `go.mod`, `go.sum` or the Go version | `make vuln` |
   | `internal/catalog` or `internal/folder` SQL, or `sqlc.yaml` | `make sqlc-check` |
   | Replication, Compose, Dockerfile or `scripts/docker-*` | `make docker-e2e` and `make docker-e2e-replication` |
   | `internal/folder`, Compose, Dockerfile or `scripts/docker-*` | `make docker-e2e-folder` |
   | `internal/node/peer`, `internal/peerconn` or `pkg/p2p` | The binary compatibility test below |
   | `internal/store` or transfer performance | `make bench-store` and `make bench-node`, before and after |
   | `AGENTS.md`, `.agents` or `.claude` | `make agents-check` |

4. Read the diff once more. Look for unrelated edits, missing tests and guides
   in `docs/` that no longer match the code.
5. Report each command as passed, failed or not run, with the reason. A missing
   tool or a blocked download means "not run", not "passed".

## Binary compatibility test

This test is skipped unless both binaries are supplied. Build the baseline
from `master` in a separate worktree so your changes stay untouched:

```sh
tmp=$(mktemp -d)
git worktree add --detach "$tmp/base" master
(cd "$tmp/base" && go build -o "$tmp/storgod-base" ./cmd/storgod)
go build -o "$tmp/storgod-new" ./cmd/storgod
STORGO_BASELINE_BIN="$tmp/storgod-base" STORGO_CANDIDATE_BIN="$tmp/storgod-new" \
  go test ./cmd/storgod -run 'TestBinaryCompatibility|TestFolderCompatibility' -count=1 -v
git worktree remove "$tmp/base"
```

Do not weaken or skip a failing test to get a clean run. Fix the cause or
report the failure.
