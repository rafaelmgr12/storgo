# RFC 0008 — Adopt golang-migrate for SQLite upgrades

| Field | Value |
| --- | --- |
| Status | Proposed |
| Baseline | [Storgo with the upgrade tests in #163](https://github.com/rafaelmgr12/storgo/tree/b131d3a266aa844a30447f521dbe6e83d94bf1cb) |
| Decision requested | Adopt golang-migrate for forward migrations inside `internal/sqlitedb`. Supersede the deferral in [RFC 0007](0007-sqlite-migrations.md). |

## What changes for the user

Start the daemon as usual. A publisher keeps its selections in
`catalog.db` at version 1. A folder role still upgrades `folder.db` from
1 to 2 on first open. Disabled features leave their files alone. The
binary contains the SQL and the library. Operators need no migration
command, network access or new configuration.

A failed step must leave the entire pending batch safe to retry. A catalog
upgrade that already committed survives a later failure opening the
folder. The [rolling upgrade guidance](0007-sqlite-migrations.md#what-changes-for-the-user)
still applies. Upgrade the destination first when possible.

## Why revisit the decision?

We want one standard Go engine to discover the next version and run
forward steps for both histories. [Plan 0007](../plans/0007-sqlite-migrations.md)
now provides tests for the compatibility costs identified in the earlier
review. They cover a killed process, a failed receipt reset, staged edits
and mixed binaries. The requirement is to adopt the engine while keeping
those guarantees. There is no new schema requirement.

| Option | Tradeoff |
| --- | --- |
| Keep the existing loop | Least local code. Storgo continues to own the entire migration engine. |
| Use the [stock SQLite driver](https://github.com/golang-migrate/migrate/blob/v4.20.1/database/sqlite/sqlite.go) | Adds `schema_migrations` and `version_unique`. Earlier binaries reject these objects. The default per-step commits also change recovery. |
| Use the engine with a transaction-bound driver | Reuse version traversal and step execution. Keep file validation, schema replay and atomic publication in Storgo. This adds adapter code and a dependency to maintain. |

## Decision and limits

Choose the third option. Keep the existing
[entry point](../../internal/sqlitedb/migrate.go) shared by
[the catalog](../../internal/catalog/catalog.go) and
[folder state](../../internal/folder/state.go). Use
[golang-migrate v4.20.1](https://github.com/golang-migrate/migrate/tree/v4.20.1)
with a forward-only source over the original files. Keep the library
private to that package. Remove the previous execution path when switching
over. Measure the adapter cost in the implementation review.

Keep the [published SQL and sqlc inputs](../../sqlc.yaml) intact. No
metadata conversion, down migrations, version overrides, standalone CLI
or change to the peer protocol is part of this decision. A version 1
folder binary still needs a compatible backup to resume sync after the
schema 2 upgrade.
