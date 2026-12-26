# Tech Spec 0007 — SQLite upgrades for catalog and folder state

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0007](../rfcs/0007-sqlite-migrations.md) |
| Baseline | [Storgo at ff56765](https://github.com/rafaelmgr12/storgo/tree/ff56765ddab4f414ce8f7df97960f210470af850) |

A node must open every enabled database successfully before serving peers
or starting replication. Each file has a separate schema history. The same
version number in two files says nothing about their compatibility.

## 1. Startup and ownership

[Node startup](../../internal/node/node.go) validates the options, opens the
publisher when enabled, then [opens the folder role](../../internal/node/folder.go).
A puller alone needs neither database. Leave disabled databases untouched,
including files left by a previous configuration.

| Owner | File and version at the baseline | Work after migration |
| --- | --- | --- |
| [Catalog](../../internal/catalog/catalog.go) | `catalog.db` at [version 1](../../internal/catalog/migrations/0001_shared_objects.sql) | Preserve membership in `shared_objects`. Recheck availability against local objects before publishing. |
| [Folder](../../internal/folder/state.go) | `folder.db` at [version 1](../../internal/folder/migrations/0001_folder.sql) | Load or create the binding. Reject a different role. Check `.storgo/id` when opening the root for each scan or cycle. |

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

## 3. State that must survive

- Keep the [catalog contract](0003-pull-based-object-replication.md#3-sqlite-catalog).
  A missing object can change availability while its selection survives.
  Folder objects stay outside the shared catalog unless explicitly selected.
- Preserve [folder state](0006-one-way-folder-sync.md#3-folder-binding-and-stored-state)
  on both roles. On A preserve the binding, file revisions and confirmations.
  On B preserve the accepted and observed IDs, delivered object IDs, pending
  receipts and any `dest_pending` row, including the staged filename.
- The runner has no filesystem recovery or peer responsibilities. Only the
  [destination cycle](../../internal/folder/cycle.go) may resume a pending
  delivery. Migration alone must leave the synced folder and staging intact.

## 4. Failures and evolution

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
An older binary can reopen only the enabled schemas it supports.
