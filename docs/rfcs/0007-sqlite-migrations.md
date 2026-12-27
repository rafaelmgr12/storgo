# RFC 0007 — Keep the shared SQLite migration runner

| Field | Value |
| --- | --- |
| Status | Proposed |
| Baseline | [Storgo v0.6 folder sync at b7adeab](https://github.com/rafaelmgr12/storgo/tree/b7adeab5c85035b4c61b55aa701526b2e859606d) |
| Decision requested | Keep `internal/sqlitedb` for both databases. Defer adopting golang-migrate. |

## What changes for the user

Each enabled database upgrades automatically at startup. A publisher keeps
its selections in [`catalog.db` at version 1](../../internal/catalog/migrations/0001_shared_objects.sql).
Both folder roles now use [`folder.db` at version 2](../../internal/folder/migrations/0002_receipt_node.sql).
The two histories advance independently.

On the first upgrade from folder schema 1, files that the source A showed
as saved can return to `waiting`. Version 1 never recorded which destination
confirmed them. A keeps its folder ID and revisions and waits for a new
receipt from the configured destination B. Changing `sync_to_id` has the
same effect. Restarting with the same recorded destination keeps its receipts.

For a rolling upgrade, update B first when possible. A new B can work with
an older A. If A upgrades first, an older B may skip a revision it already
saved, leaving A waiting. Once both support
[receipt reconciliation](../tech-specs/0006-one-way-folder-sync.md#7-bs-cycle-and-diagnostics),
B can confirm a matching delivery again without rewriting the file.

## Why keep the current runner?

The [shared runner](../../internal/sqlitedb/migrate.go) already applies each
file's pending migrations in one transaction, compares the schema with a
replay of the embedded SQL and records `PRAGMA user_version`. The two
[sqlc definitions](../../sqlc.yaml) use those same histories.

[PR #159](https://github.com/rafaelmgr12/storgo/pull/159) illustrates the
boundary. SQL adds `binding.receipts_from` with an empty default.
[Source startup](../../internal/folder/state.go) then decides which receipts
are valid for the configured node. A migration library would still need
Storgo to make that decision. The same applies to
[recovering staged edits](../v0.6.md#recover) and
[repeating missing receipts](../v0.6.md#back-up).

## Alternatives

| Option | Consequences |
| --- | --- |
| Keep the shared runner | One implementation to maintain. Storgo owns ordering, validation and transaction handling. |
| Use the stock golang-migrate SQLite driver | Standard tooling, but it creates persistent metadata and normally commits each migration separately. Existing binaries reject the extra schema objects. |
| Adapt golang-migrate to the existing files | Requires a source for directional filenames and a transaction-bound driver. Storgo would still own schema replay, version translation and rollback. |

The [v4.20.1 driver](https://github.com/golang-migrate/migrate/blob/v4.20.1/database/sqlite/sqlite.go)
creates `schema_migrations` and `version_unique`. The
[Storgo schema check](../../internal/sqlitedb/migrate.go) includes both
tables and indexes. Disabling the driver's transaction wrapper alone would
leave the metadata conflict. Its [source parser](https://github.com/golang-migrate/migrate/blob/v4.20.1/source/parse.go)
also expects a direction such as `.up.sql` on each filename.

## Scope and reconsideration

Approval keeps the shipped SQL and prioritizes tests of the upgrade from
folder schema 1 to 2. This proposal adds no dependency, schema change or
second runner. A failure before a migration commits rolls back that file's
batch. A later startup failure cannot undo a committed upgrade.

[Back up the data directory and synced folder](../v0.6.md#back-up) before
upgrading. A binary supporting only folder schema 1 rejects schema 2 in
either role. To run it with sync enabled, restore a compatible backup.
With sync disabled, it can still open a supported catalog.

Revisit the choice if a concrete upgrade requirement or recurring defect
justifies a library. Compare it on disposable copies of both databases.
Show which code can be removed after counting adapters and operating
steps. Require compatibility with existing files, whole-batch rollback
and a separate adoption decision before changing production.
