# Tech Spec 0007 — SQLite upgrades for catalog and folder state

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0007](../rfcs/0007-sqlite-migrations.md) |
| Baseline | [Storgo at b7adeab](https://github.com/rafaelmgr12/storgo/tree/b7adeab5c85035b4c61b55aa701526b2e859606d) |

A node must open every enabled database before serving peers or starting
replication. The catalog and folder state have independent versions.
A schema upgrade and the subsequent check of the configured destination
commit separately.

## 1. Startup and ownership

[Node startup](../../internal/node/node.go) validates the options, opens the
publisher when enabled, then [opens the folder role](../../internal/node/folder.go).
A puller alone needs neither database. Leave disabled databases untouched,
including files left by a previous configuration.

| Owner | File and version at the baseline | Work after migration |
| --- | --- | --- |
| [Catalog](../../internal/catalog/catalog.go) | `catalog.db` at [version 1](../../internal/catalog/migrations/0001_shared_objects.sql) | Preserve membership in `shared_objects`. Recheck availability against local objects before publishing. |
| [Folder](../../internal/folder/state.go) | `folder.db` at [version 2](../../internal/folder/migrations/0002_receipt_node.sql) | Load or create the binding. Reject a different role. The source checks the receipt sender. Both roles check `.storgo/id` when opening the root for each scan or cycle. |

The caller embeds its own `migrations/*.sql`, calls `sqlitedb.Open(path)`
and `sqlitedb.Migrate(ctx, db, files)`, and owns the returned pool.
[Open](../../internal/sqlitedb/sqlitedb.go) sets mode 0600, one pooled
connection per file, a 2,000 ms busy timeout, DELETE journaling and FULL
synchronization. Keep those settings on replacement connections.

## 2. One transaction per database

The [runner](../../internal/sqlitedb/migrate.go) uses the following contract
for a history of N files and an installed version V.

1. Read `PRAGMA user_version` in the transaction. Reject an empty history,
   V below zero or V greater than N. Require consecutive four-digit prefixes
   from `0001_` in filename order. Abort on a gap, duplicate or read error.
2. Replay the SQL on a separate in-memory SQLite connection. At V compare
   the stored schema with the replay before executing pending SQL on disk.
   Version zero requires an empty application schema.
3. For each pending file, run it on the reference first, then on the live
   transaction. Compare the final schemas before advancing the version.
   Compare ordered SQL definitions of tables, indexes, views and triggers,
   excluding SQLite's `sqlite_*` names. Extra migration metadata fails this check.
4. When V is less than N, set `user_version` to N once. Commit the entire
   batch. At V equal to N, verify the schema without reapplying SQL or
   rewriting the version.

Schema replay checks definitions. Only tests with populated databases can
verify data transformations. A constraint may pass on the empty reference
and fail on a saved row.

## 3. Folder schema 1 to 2

[Migration 0002](../../internal/folder/migrations/0002_receipt_node.sql)
adds `binding.receipts_from` to the [original schema](../../internal/folder/migrations/0001_folder.sql).
The value is empty or a 64-character lowercase hexadecimal node ID. Both
roles upgrade. SQL supplies an empty default and leaves all existing
revisions, outcomes and pending work intact. It has no access to the
configured peer.

After migration and role validation, [OpenSource](../../internal/folder/scan.go)
calls [acceptReceiptsFrom](../../internal/folder/state.go) before the peer
listener starts. It compares `receipts_from` with `sync_to_id`.

| Stored value on A | Action before serving |
| --- | --- |
| Empty, including an upgrade from version 1 | Discard outcomes with no known sender and record the configured ID. |
| Same ID | Keep all receipts and their timestamps. |
| Different ID | Discard the previous node's outcomes and record the new ID. |

For either change, [clear the outcome, reason and confirmation time](../../internal/folder/queries.sql)
on every revision with an outcome and update the binding in one transaction.
Keep root and folder IDs, object IDs and revision numbers. If this transaction
fails, startup stops. Schema 2 remains committed. Retry the check on the next
open before trusting any receipts.

On B, `receipts_from` stays empty. Preserve accepted and observed folder IDs,
delivered IDs, pending receipts and the `dest_pending` row with its staged
filename. The [catalog](0003-pull-based-object-replication.md#3-sqlite-catalog)
retains its selections even if an availability check fails for an object.

## 4. Recovery belongs to folder sync

- [B's recovery](../../internal/folder/recover.go) runs before transfers.
  Migration leaves staging untouched. Without a matching pending row, B
  may remove a regular file ending in `.part`, one with another hard link
  or one with verified bytes in the object store. Otherwise it keeps the
  file and stops with `staged_edit`. See [operator recovery](../v0.6.md#recover).
- After normal pages, [B checks for missing receipts](../../internal/folder/cycle.go)
  if the initial resend completed. A lists current revisions with no outcome
  or a blocked outcome via [`folder_unconfirmed`](0006-one-way-folder-sync.md#6-tcp-v1-extension).
  B checks the folder ID and resends a recorded outcome only for the same
  path, revision and object with no receipt pending. This can restore a
  confirmation after A rolls back to an older backup.
- If an older A reports the request unavailable, B finishes the cycle
  without the extra list. An older B cannot request the list. A must wait
  for a receipt from the configured destination before reporting a save.

## 5. Failures and evolution

On cancellation or failure before commit, roll back the file's pending
batch and fail startup. A later role check or failure to open another
database cannot undo a committed upgrade. Close opened pools on startup
failure. After an interrupted commit, reopen and verify the file before
retrying. Never force a version or replace an unreadable database.

Follow the [migration workflow](../commands.md#catalog-migrations-and-sqlc).
Append forward SQL only to the owning history. Keep transaction control
and version writes in the runner. Leave shipped files unchanged. Both
[sqlc configurations](../../sqlc.yaml) read the same SQL as their callers
and generate separate packages. Query-only changes need no new version.
A binary limited to folder schema 1 rejects version 2 in either role.
[Disabling folder sync](../v0.6.md#turn-it-off) leaves that file unopened
and allows an older publisher to use a compatible catalog. Restoring folder
sync on that binary requires a compatible pre-upgrade backup.
