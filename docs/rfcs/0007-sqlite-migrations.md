# RFC 0007 — Keep the shared SQLite migration runner

| Field | Value |
| --- | --- |
| Status | Proposed |
| Baseline | [Storgo v0.6 folder sync at ff56765](https://github.com/rafaelmgr12/storgo/tree/ff56765ddab4f414ce8f7df97960f210470af850) |
| Decision requested | Keep `internal/sqlitedb` for both databases. Defer adopting golang-migrate. |

## What changes for the user

Upgrades still run when the node starts. A publisher keeps its selections.
A node syncing a folder keeps its binding, revisions and pending work.
Operators need no migration command, network access or manual version stamp.

Each database upgrades independently. If a folder upgrade fails after the
catalog has committed, startup stops. The catalog keeps its new version and
the folder database keeps its previous one. Retrying must be safe.

## Why keep the current runner?

[PR #124](https://github.com/rafaelmgr12/storgo/pull/124) extracted the
[shared SQLite package](../../internal/sqlitedb/). [Folder sync](../v0.6.md)
now uses it alongside the catalog. Both databases start at version 1, but
each has its own [SQL history and generated queries](../../sqlc.yaml).
Adding a folder migration leaves the catalog compatible with a publisher
that understands its existing schema.

The runner already applies a batch in one transaction, checks the schema
against a replay of the embedded SQL and stores the version in
`PRAGMA user_version`. We would still need those guarantees with a library.

## Alternatives

| Option | Consequences |
| --- | --- |
| Keep the shared runner | One implementation to maintain. Storgo owns ordering, validation and transaction handling. Both callers use the same tests for the common rules. |
| Use the stock golang-migrate SQLite driver | Standard tooling, but it creates persistent metadata and normally commits each migration separately. Existing binaries reject the extra schema objects. |
| Adapt golang-migrate to the existing files | Requires a source for directional filenames and a transaction-bound driver. Storgo would still own schema replay, version translation and rollback. |

The [v4.20.1 driver](https://github.com/golang-migrate/migrate/blob/v4.20.1/database/sqlite/sqlite.go)
creates `schema_migrations` and `version_unique`. The
[Storgo schema check](../../internal/sqlitedb/migrate.go) includes both
tables and indexes. Disabling the driver's transaction wrapper alone would
leave the metadata conflict. Its [source parser](https://github.com/golang-migrate/migrate/blob/v4.20.1/source/parse.go)
also expects a direction such as `.up.sql` on each filename.

## Scope and reconsideration

Approval keeps the current format and prioritizes upgrade tests for both
databases. It introduces no dependency, schema change, downgrade path or
second runner. Folder recovery and receipt handling remain separate
[folder sync responsibilities](../tech-specs/0006-one-way-folder-sync.md#2-ownership-and-lifecycle).

Revisit the choice if a concrete upgrade requirement or recurring defect
justifies a library. Compare it on disposable copies of both databases.
Show which code can be removed after counting adapters and operating
steps. Require compatibility with existing files, whole-batch rollback
and a separate adoption decision before changing production.
