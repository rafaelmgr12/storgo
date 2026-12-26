# Implementation Plan 0007 — Evaluate golang-migrate

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0007](../rfcs/0007-sqlite-migrations.md) |
| Contracts | [Tech Spec 0007](../tech-specs/0007-sqlite-migrations.md) |
| Starting point | [29913d8](https://github.com/rafaelmgr12/storgo/tree/29913d87c1d8b4883a94ca50360817bfaabccc0c) |
| Exit condition | Maintainers can reproduce the compatibility results and decide whether to replace the shared runner. |

The publisher keeps its current startup behavior throughout the trial.
Wait for design approval and the [shared runner extraction](../plans/0006-one-way-folder-sync.md#2-share-the-migration-runner)
before implementing the candidate. [PR #124](https://github.com/rafaelmgr12/storgo/pull/124)
can land independently. Folder sync can continue using the shared runner.

## Delivery sequence

Use disposable directories only. Keep each step in its own reviewable PR
with its tests. Follow the [size and stacking rules](../CONTRIBUTING.md#scope-and-size).
Keep experimental changes on a review branch until the adoption decision.

### 1. Establish the baseline

- [ ] Record the extraction commit, Go version, SQLite module version and
  platform. Build the baseline binary from that commit.
- [ ] Keep the [existing migration tests](https://github.com/rafaelmgr12/storgo/blob/29913d87c1d8b4883a94ca50360817bfaabccc0c/internal/catalog/migrate_test.go)
  and their assertions. Reuse the independent original catalog fixture.
- [ ] Run the same cases against separate copies of the same input. Capture
  version, ordered schema definitions, index definitions and saved rows
  before and after reopening. Keep object files with their catalog.

### 2. Prove source compatibility

- [ ] Pin the candidate named in the specification in the trial branch.
  Inspect the module diff, including any changes to the selected SQLite
  driver or Go requirement. Report unrelated upgrades separately.
- [ ] Map embedded names for `iofs` and compare every version and SQL byte
  with the original files. Test an empty directory, a malformed filename,
  a duplicate version, a gap and an unreadable file. Each must fail before
  writing to disk.
- [ ] Verify the [sqlc workflow](../commands.md#catalog-migrations-and-sqlc)
  still consumes the original files and produces no diff.

### 3. Exercise the transaction adapter

- [ ] Connect the library to the shared runner's transaction in a test
  harness. Run the matrix below against both runners. Use test-only SQL
  for additional versions. Keep shipped history untouched.
- [ ] Exercise cancellation during SQL and a failure early in a batch
  longer than the library's prefetch window. Bound the test with a deadline.
  Verify all readers close, workers exit and the caller can reuse its pool.
- [ ] Interrupt a subprocess after a successful step and before commit.
  Reopen the file with the baseline and verify the original state.

| Case | Required result |
| --- | --- |
| Fresh file, then two restarts | Reach the latest version once. No extra metadata or repeated data changes. |
| Original version 1 catalog with saved selections | Preserve membership. The old binary can still open the file at the same schema version. |
| Test version 2 creates an index, version 3 violates an existing row constraint | Return an error. Reopen at version 1 with the original row and no new index. Remove the failing test step and retry successfully. |
| Altered index, unexpected table, foreign dirty metadata, unsupported version or unreadable file | Reject each input without repair or replacement. |
| Competing writer | Fail within the configured busy policy and leave the database usable after the writer releases it. |
| Two databases with different histories | Upgrading one leaves the other untouched. Use an independent fixture until the real folder schema exists. |

### 4. Publish the decision

- [ ] Compare production code removed and added, adapter responsibilities,
  module changes and operator recovery steps. Publish exact commands,
  failures and skipped checks alongside the results.
- [ ] Keep the shared runner if any guarantee fails, if the library needs
  a parallel migration engine or if no maintenance benefit is demonstrated.
  Close the experimental changes and retain the evidence.
- [ ] Only after explicit adoption approval, propose a separate production
  PR replacing the old execution path. Recheck against the latest shared
  runner and every enabled database. Update the operator guide and migration
  instructions. Avoid a runtime toggle or two writers.

## Verification

Run from the repository root on Linux and macOS after extraction. Use the
actual shared package path if it changes during review.

```sh
go test -race -count=1 ./internal/catalog/... ./internal/sqlitedb/...
make sqlc-check
make lint
make check
make vuln
CGO_ENABLED=0 go build -o "$(mktemp -d)/storgod" ./cmd/storgod
```

Also run the folder tests once that database exists. Compare baseline and
candidate binaries on a stopped copy of the publisher directory in both
directions at the same schema version. A successful startup alone is
insufficient. Verify saved selections after each restart.

## Rollback

During the trial, discard only the disposable copies. Before deployment,
stop the node and back up its complete data directory. A runner-only change
must allow the previous binary to reopen a supported version. If a separate
schema upgrade has advanced beyond that binary, preserve the failed copy
and restore a compatible pre-upgrade backup before restarting. Never force
a version, delete the database or run down migrations to bypass validation.
