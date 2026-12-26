# Implementation Plan 0007 — Verify SQLite upgrades across both databases

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0007](../rfcs/0007-sqlite-migrations.md) |
| Contract | [Tech Spec 0007](../tech-specs/0007-sqlite-migrations.md) |
| Baseline | [Storgo at ff56765](https://github.com/rafaelmgr12/storgo/tree/ff56765ddab4f414ce8f7df97960f210470af850) |

A restart after an upgrade must preserve catalog selections and the state
needed to resume folder sync. Verify this with the existing runner before
the next schema change. The [extraction](https://github.com/rafaelmgr12/storgo/pull/124)
and [folder database](https://github.com/rafaelmgr12/storgo/pull/130) are
already in place.

## Existing coverage

| Evidence | What it checks |
| --- | --- |
| [Runner tests](../../internal/sqlitedb/migrate_test.go) | A failed third step rolls back the second step's index. Retrying succeeds. A newer version is rejected. |
| [Catalog tests](../../internal/catalog/migrate_test.go) | The original version 1 catalog opens with its selection. A gap and a modified index fail. |
| [Folder tests](../../internal/folder/state_test.go) | Binding survives restart. A foreign role, unreadable file and newer version are rejected. |
| [Recovery tests](../../internal/folder/recover_test.go) | An interrupted delivery can resume with the original database and staged file. |

## Proposed work after approval

Use one reviewable test PR per step. Work in temporary directories. Keep
version 1 fixtures independent of later SQL. Use test-only migration files
for hypothetical versions. Leave both shipped histories and generated
packages unchanged.

### 1. Exercise the shared runner

- [ ] Use two SQLite files with different schemas and independent histories.
  Upgrade one to version 2. Reopen both and compare versions, ordered schema
  definitions and rows. The other file must still be at version 1.
- [ ] Pass each version 1 file the other history. Require schema rejection
  without changing either file's rows or version.
- [ ] Interrupt a subprocess after the first pending step and before commit.
  Reopen, verify the previous schema and rows, then retry the whole batch.
  Cover context cancellation separately.

### 2. Verify folder upgrades with pending work

- [ ] Exercise source and destination in separate fixtures. On A seed a
  binding, multiple revisions and a confirmation. On B seed a delivered ID,
  a pending receipt and an interrupted delivery with matching staged bytes.
- [ ] Run migration alone, before any scan or destination cycle. Compare the
  binding, history, receipts, pending row and staged bytes before and after
  a successful upgrade and a failed batch. Verify the installed version in
  each case.
- [ ] Reopen with the matching test history. Resume the interrupted delivery
  through [normal recovery](../../internal/folder/recover.go). Check the
  destination bytes, local edit and receipt after two cycles.

### 3. Verify node startup and retry

- [ ] Test publisher only, each folder role alone, both features together
  and neither. A disabled feature must leave its file absent or untouched.
- [ ] Enable both with a fresh catalog and an unsupported folder schema.
  Require startup to fail before serving. Reopen the catalog at version 1.
  Check the rejected folder file is unchanged. Retry with a supported copy
  and confirm successful startup without reapplying the catalog migration.
- [ ] Keep the [v0.5 compatibility check](../../cmd/storgod/folder_test.go).
  With folder settings removed, the older node must open the supported
  catalog and leave the folder state alone.

## Verification and rollback

Run from the repository root on Linux and macOS. Supply independently
built binaries for the last command, using the [pre-folder baseline](https://github.com/rafaelmgr12/storgo/tree/29913d87c1d8b4883a94ca50360817bfaabccc0c)
and the revision under test.

```sh
go test -race -count=1 ./internal/sqlitedb/... ./internal/catalog/... ./internal/folder/... ./internal/node/...
make check
STORGO_BASELINE_BIN="$old" STORGO_CANDIDATE_BIN="$new" \
  go test -count=1 -v ./cmd/storgod -run '^Test(Binary|Pull|Folder)Compatibility$'
```

Follow the [verification rules](../../.agents/skills/verify-change/SKILL.md)
for each touched package. Run `make sqlc-check` for SQL or generation
changes. Record actual results and skipped checks. Migration tests do not
certify recovery after database loss, receiver changes or a restored backup.
Those cases belong to folder sync and remain outside this plan.

These test PRs require no data rollback. For a later schema upgrade, stop
the node and [back up both directories](../v0.6.md#back-up), including
`.storgo`. On failure preserve the affected files. Check each committed
version before reverting a binary. For an unsupported version restore a
compatible pre-upgrade backup as a set. Never force a version, clear staging
or discard a database to make startup succeed.
