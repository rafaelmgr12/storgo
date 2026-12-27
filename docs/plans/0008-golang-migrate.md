# Implementation Plan 0008 — Replace the SQLite migration loop

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0008](../rfcs/0008-golang-migrate.md) |
| Contract | [Tech Spec 0008](../tech-specs/0008-golang-migrate.md) |
| Baseline | [Previous runner with the 0007 tests](https://github.com/rafaelmgr12/storgo/tree/b131d3a266aa844a30447f521dbe6e83d94bf1cb) |

An operator should be able to restart a node with either schema 2 binary
and see the same catalog selection and confirmed revision. Keep the
[0007 upgrade tests](0007-sqlite-migrations.md) in the base of this stack.

## Implementation steps

Review the RFC, specification and plan in three separate PRs. Follow them
with two code PRs. Keep the test cases for each change in its own PR.

### 1. Load the original SQL through golang-migrate

- [x] Pin v4.20.1, review module selection and run the vulnerability check.
- [x] Adapt the embedded histories in `internal/sqlitedb` to the library's
  forward source. Keep original paths in diagnostics and reject invalid
  numbering. Exercise discovery, exact bytes, absent files and the
  absence of down migrations. Leave published files and sqlc untouched.

### 2. Replace the execution loop

- [x] Run pending steps through one library instance per upgrade. Keep
  schema replay, a single transaction, context cancellation and one
  version write. Remove the previous pending-step loop.
- [x] Verify a missing body cannot silently advance a version. Check
  rollback after earlier successful steps, retry, no-op reopen and
  compatibility with the prior schema 2 binary. Record the production
  line delta including the driver. Update the developer guide.

The [entry point](../../internal/sqlitedb/migrate.go), [source](../../internal/sqlitedb/source.go)
and [driver](../../internal/sqlitedb/batch.go) total 231 lines against 90
in the original runner. The net cost is 141 lines including comments
and blank lines. The SQLite pool and the two callers are unchanged.

## Acceptance checks

Run the [repository checks](../../.agents/skills/verify-change/SKILL.md)
on each code PR and the [binary matrix](0007-sqlite-migrations.md#verification-and-rollback)
on the candidate. Set `$previous` to the absolute path of a daemon built
from the baseline above. Use disposable roots for every case.

```sh
tmp=$(mktemp -d)
gofmt -l .
go mod verify
go mod tidy -diff
make lint
make check
make vuln
go test -race -count=3 ./internal/sqlitedb/...
CGO_ENABLED=0 go build -o "$tmp/storgod" ./cmd/storgod
STORGO_PREVIOUS_RUNNER_BIN="$previous" STORGO_CANDIDATE_BIN="$tmp/storgod" \
  go test -count=1 -v ./cmd/storgod -run '^TestMigrationRunnerCompatibility$'
```

- Fresh databases reach catalog 1 and folder 2. The ordered definitions
  match the shipped histories. Reject exchanged schemas, drift, a gap,
  an unsupported version and an unreadable migration.
- A SQL error, cancellation or process loss between steps preserves the
  old version and rows. Retry successfully with the original files.
- On a separate pair, use the baseline to confirm a file and publish a
  different object. Stop both processes. Reopen with the candidate and
  then the baseline. Verify the selection, folder IDs, saved revision and
  receipt timestamp after each restart. Repeat with fresh candidate files
  opened by the baseline.

## Rollback

Stop the node and preserve both directories as described in the
[backup guide](../v0.6.md#back-up). The previous schema 2 binary can
resume against the same files. Revert the execution change before the
source and module change. A folder binary limited to schema 1 still
requires a matching pre-upgrade backup. Never force a version, drop
metadata or discard a staged edit to make startup succeed.
