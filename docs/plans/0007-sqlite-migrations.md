# Implementation Plan 0007 — Verify SQLite upgrades across both databases

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0007](../rfcs/0007-sqlite-migrations.md) |
| Contract | [Tech Spec 0007](../tech-specs/0007-sqlite-migrations.md) |
| Baseline | [Storgo at b7adeab](https://github.com/rafaelmgr12/storgo/tree/b7adeab5c85035b4c61b55aa701526b2e859606d) |

After a folder upgrade, the source must wait for new receipts when it
cannot identify who sent the old ones. Use the
shipped [folder migration](../../internal/folder/migrations/0002_receipt_node.sql)
to verify that `folder.db` reaches version 2 while `catalog.db` stays at 1.

## Existing coverage

| Evidence | What it checks |
| --- | --- |
| [Runner tests](../../internal/sqlitedb/migrate_test.go) | A failed third step rolls back the second step's index. Retrying succeeds. A newer version is rejected. |
| [Catalog tests](../../internal/catalog/migrate_test.go) | The original version 1 catalog opens with its selection. A gap and a modified index fail. |
| [Folder tests](../../internal/folder/state_test.go) | Binding survives restart. A foreign role, unreadable file and newer version are rejected. |
| [Source tests](../../internal/folder/source_test.go) | `TestUpgradeForgetsReceiptsOfUnknownNode` keeps the folder ID and revision while marking the file waiting. `TestNewDestinationStartsWithoutReceipts` checks both unchanged and changed destinations. |
| [Recovery tests](../../internal/folder/recover_test.go) | After database loss, B keeps the only copy of a local edit across retries and removes disposable files. |
| [Cycle tests](../../internal/folder/cycle_test.go) | B repeats matching receipts across pages and retries after a failed confirmation. |
| [Process tests](../../cmd/storgod/folder_test.go) | `TestRestoredSourceGetsItsReceiptsAgain` and `TestNewDestinationMustConfirmEveryFile` cover backup restoration and changing receivers. |

## Implementation steps

Use one test PR per step and disposable directories. Keep both shipped
histories and generated packages unchanged. Use test-only SQL for failures.

### 1. Verify the migration boundary

[Upgrade tests](../../internal/sqlitedb/upgrade_test.go)

- [x] Start with a populated version 1 catalog and separate source and
  destination fixtures built from [folder version 1](../../internal/folder/migrations/0001_folder.sql).
  Run `sqlitedb.Migrate` alone. Compare ordered definitions and rows.
  Only the folder schema and its version advance. The new column is empty.
  Existing source outcomes remain until the source opens.
- [x] Swap the histories on version 1 copies. Reject each foreign schema
  without changing rows or versions.
- [x] Append a failing test step after 0002. Verify rollback removes the
  new column and preserves version 1 and its rows. Repeat with cancellation
  and a subprocess exit before commit. Retry the shipped upgrade.

### 2. Test the gap between migration and role startup

[Role recovery tests](../../internal/folder/upgrade_test.go)

- [x] Stop after migration commits, before A records `sync_to_id`. Restart
  with the same configuration. No old receipt can make `all_saved` true.
  Preserve folder ID, paths, objects and revisions. Check that cleared
  outcomes have no reason or confirmation time.
- [x] Inject a failure between clearing outcomes and saving the receiver.
  Verify both changes roll back together while the schema remains at 2.
  Retry, receive a new confirmation and reopen with that same receiver.
  Its confirmation time must survive.
- [x] Upgrade B with a pending receipt, a pending delivery and matching
  staged bytes. Preserve these until [normal recovery](../../internal/folder/recover.go).
  After two cycles verify the delivered file, local edit and receipts.

### 3. Cover mixed versions and rollback with real nodes

Use [ff56765](https://github.com/rafaelmgr12/storgo/tree/ff56765ddab4f414ce8f7df97960f210470af850)
as the folder schema 1 binary. For the first three cases, start with a
stopped pair, a confirmed file and a separate catalog selection on A.

| Case | Required result |
| --- | --- |
| Upgrade B first | B can finish a cycle against the older A. After upgrading A, the next matching receipt restores `saved` without rewriting the delivered file. |
| Upgrade A first | A waits while the older B skips the acknowledged revision. Upgrade B and verify it confirms that revision again. |
| Reopen either upgraded role with the old binary | Reject folder version 2. With sync disabled the old publisher can open the catalog and leaves `folder.db` untouched. |
| Start with a fresh catalog and an unsupported folder schema | The node never serves. The catalog remains at version 1. Retry with a supported folder copy and verify startup. |

- [x] [Automate the matrix](../../cmd/storgod/folder_upgrade_test.go).
  Check versions on each restart and verify that existing selections and
  folder IDs survive. A disabled role must leave its database absent or
  untouched.

## Verification and rollback

Run from the repository root on Linux and macOS. Supply independently
built binaries for the last two commands. Use the [pre-folder baseline](https://github.com/rafaelmgr12/storgo/tree/29913d87c1d8b4883a94ca50360817bfaabccc0c)
as `$old` for v0.5 compatibility, the schema 1 binary above as `$folder_v1`
for the upgrade matrix and the revision under test as `$new`. The unsupported
schema and retry test runs during `make check` without external binaries.

```sh
go test -race -count=1 ./internal/sqlitedb/... ./internal/catalog/... ./internal/folder/... ./internal/node/...
make check
STORGO_BASELINE_BIN="$old" STORGO_CANDIDATE_BIN="$new" \
  go test -count=1 -v ./cmd/storgod -run '^Test(Binary|Pull|Folder)Compatibility$'
STORGO_FOLDER_V1_BIN="$folder_v1" STORGO_CANDIDATE_BIN="$new" \
  go test -count=1 -v ./cmd/storgod -run '^TestFolderUpgradeCompatibility$'
```

Follow the [verification rules](../../.agents/skills/verify-change/SKILL.md)
for each touched package. Run `make sqlc-check` for SQL or generation
changes. Record actual results and skipped checks.

These test PRs require no data rollback. Before upgrading a node, stop it
and [back up both directories](../v0.6.md#back-up), including `.storgo`.
Preserve the failed files and check each schema version. To run folder
sync on a version 1 binary, restore a compatible pre-upgrade backup as a
set. If B reports `staged_edit`, [recover the local edit](../v0.6.md#recover)
before retrying. Never stamp a version or clear staging to force startup.
