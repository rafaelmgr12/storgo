# RFC 0007 — Evaluate golang-migrate for SQLite upgrades

| Field | Value |
| --- | --- |
| Status | Proposed |
| Baseline | [Storgo at 29913d8](https://github.com/rafaelmgr12/storgo/tree/29913d87c1d8b4883a94ca50360817bfaabccc0c) |
| Decision requested | Evaluate golang-migrate v4 behind the shared SQLite runner. Adopt it only if it preserves the file format and reduces maintenance. |

## What changes for the user

A publisher with saved selections should still upgrade by starting the new
binary. It should need no migration CLI, network connection or manual version
stamp. If the third migration fails after the second creates an index, a
catalog that started at version 1 must reopen at version 1 without that index.
The saved selections must still be there.

This RFC proposes a compatibility trial on disposable databases. Production
keeps the current runner until maintainers review the results.

## Why consider a library now?

[Folder sync](../tech-specs/0006-one-way-folder-sync.md#3-folder-binding-and-stored-state)
introduces a second database with its own migration history. [Plan 0006,
step 2](../plans/0006-one-way-folder-sync.md#2-share-the-migration-runner)
calls for sharing the migration code. [PR #124](https://github.com/rafaelmgr12/storgo/pull/124)
proposes that extraction. It can proceed independently of this decision.

The remaining question is whether a maintained library can take over
migration discovery, ordering and execution with less Storgo-specific code.
Use the shared runner as the baseline. Count its maintenance cost once
even when two databases use it.

## Options

| Approach | Benefit | Cost or incompatibility |
| --- | --- | --- |
| Keep the shared runner | Already meets the [catalog guarantees](../tech-specs/0003-pull-based-object-replication.md#3-sqlite-catalog). | Storgo owns discovery and execution. This is the fallback. |
| Use the stock golang-migrate SQLite driver | Supports pure Go SQLite and standard migration tooling. | Adds persistent metadata and commits each migration separately. An older binary would reject the extra schema objects. |
| Use golang-migrate with a transaction-bound adapter | Can delegate sequencing while preserving existing files and one commit per upgrade. | Storgo still owns validation, the transaction and a compatibility layer. Test whether the library earns that cost. |

### Why a direct swap would fail

The [v4.20.1 SQLite driver](https://github.com/golang-migrate/migrate/blob/v4.20.1/database/sqlite/sqlite.go#L42-L88)
creates `schema_migrations` and `version_unique` when attached. The
[current schema check](https://github.com/rafaelmgr12/storgo/blob/29913d87c1d8b4883a94ca50360817bfaabccc0c/internal/catalog/migrate.go)
compares all application objects, including indexes. Ignoring those two
objects in a new binary would still leave existing binaries unable to open
the same version.

The [driver's transaction policy](https://github.com/golang-migrate/migrate/blob/v4.20.1/database/sqlite/README.md)
also permits an earlier migration to commit before a later one fails.
Turning off transaction wrapping alone cannot make SQL, version updates
and schema verification atomic.

## Adoption criteria

- Preserve automatic startup, the original version 1 catalog, independent
  database histories and all existing migration assertions.
- Keep the [numbered SQL files](../../internal/catalog/migrations) immutable
  and usable directly by [sqlc](../../sqlc.yaml). Keep CGO-disabled builds.
- Demonstrate what production logic can be retired. Count new adapters,
  maintenance of dependencies and recovery steps. If the candidate duplicates
  the runner or weakens a guarantee, retain the shared implementation.

Approval authorizes evaluation only. A switch needs a separate decision
based on reproducible results. No new schema, down migrations, database
engine, configuration or wire protocol change is proposed.
