# Tech Spec 0007 — SQLite migration compatibility

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0007](../rfcs/0007-sqlite-migrations.md) |
| Baseline | [Storgo at 29913d8](https://github.com/rafaelmgr12/storgo/tree/29913d87c1d8b4883a94ca50360817bfaabccc0c) |
| Candidate | [golang-migrate v4.20.1](https://github.com/golang-migrate/migrate/tree/v4.20.1), library mode |

An operator must be able to reopen a catalog with the previous binary
whenever both binaries support the stored schema. A runner change alone
must leave the schema, selections and version unchanged.

## 1. Ownership and boundaries

| Owner | Responsibility |
| --- | --- |
| Catalog | Own `catalog.db`, [its SQL](../../internal/catalog/migrations) and [sqlc configuration](../../sqlc.yaml). Refresh object availability only after migration succeeds. |
| Folder sync | Own the [planned folder state](0006-one-way-folder-sync.md#3-folder-binding-and-stored-state), its SQL and its generated queries. Never open `folder.db` solely to migrate a disabled feature. |
| Shared SQLite package | Own connection settings, migration validation, transaction and schema comparison. Use the boundary proposed by [#124](https://github.com/rafaelmgr12/storgo/pull/124) after extraction. |
| Library | Read the supplied source and sequence forward steps through a private [database driver](https://github.com/golang-migrate/migrate/blob/v4.20.1/database/driver.go#L45-L80). |

Run once per enabled database during exclusive startup, before serving
requests or starting workers. Keep one pooled connection per file, owner-only
permissions, DELETE journaling, FULL synchronization and the two-second busy
timeout from the [catalog contract](0003-pull-based-object-replication.md#3-sqlite-catalog).
A transaction covers one file. The two databases have independent versions
and no cross-file commit guarantee.

## 2. Embedded SQL and sqlc

Keep the [authoring workflow](../commands.md#catalog-migrations-and-sqlc).
Validate the complete embedded directory before opening the library source.
Require a nonempty sequence from 0001 with one file per number. Reject gaps,
duplicates, invalid names and unreadable files. Keep transaction control
and version writes out of migration SQL.

The [upstream parser](https://github.com/golang-migrate/migrate/blob/v4.20.1/source/parse.go)
expects a direction. [iofs](https://github.com/golang-migrate/migrate/blob/v4.20.1/source/iofs/iofs.go#L49-L82)
skips names it cannot parse. Present a read-only virtual directory mapping
`0001_shared_objects.sql` to `0001_shared_objects.up.sql` for the library.
Map directory entries and reads consistently. Verify that every input
appears exactly once with the same version and bytes. Keep the original
files as the sole input to sqlc and replay. Never rename or duplicate SQL
on disk. Provide no down files.

## 3. One upgrade transaction

Use [NewWithInstance](https://github.com/golang-migrate/migrate/blob/v4.20.1/migrate.go#L171-L191)
with the virtual source and a transaction-bound driver. The stock SQLite
driver would create metadata on attachment and close the supplied pool on
shutdown. Never attach it to the application database.

1. Begin a context-bound transaction. Read `PRAGMA user_version` as V and
   take N from the validated file count. Reject V outside 0 through N.
2. Replay files 1 through V into a private in-memory database. Compare the
   ordered SQL definitions of every non-internal table, index, trigger and
   view with the live transaction. Exclude only SQLite names matching `sqlite_*`.
   At V = 0 require an empty application schema. At V = N end the transaction
   after this check without rewriting the version.
3. Replay the remainder on the reference database. Invoke `Up()` for the
   pending suffix on the live transaction. The driver uses only that
   transaction for SQL. A second pool checkout would block on the single
   connection. Pass cancellation through to SQL execution. Bind the transaction
   and execution function to one invocation. Keep no shared version state.
4. Require a clean, contiguous sequence ending at N. Treat early termination
   or `ErrNoChange` with pending steps as failure. Call `Migrate.Close`
   once and check both returned errors before commit. Verify the final
   schema against the reference.
5. Set `PRAGMA user_version` to N inside the same transaction, read it
   back and commit once. Only the caller owns the live pool.

### Driver contract

| Callback | Required behavior |
| --- | --- |
| `Version` | Map SQLite zero to `database.NilVersion` (−1). Return positive versions unchanged. |
| `SetVersion` | Track the [dirty and clean callbacks](https://github.com/golang-migrate/migrate/blob/v4.20.1/migrate.go#L723-L753) in memory for this attempt. Require the next version, exactly one successful run and a matching clean callback. |
| `Run` | Execute the expected embedded SQL in order through the current transaction. Propagate read and execution errors with the database role and original filename. |
| `Lock`, `Unlock` | Enforce one attempt per database under the startup owner's lifetime. Keep the outer transaction open through final validation. |
| `Close` | Release only adapter resources. Leave the caller's transaction and pool under caller control. |
| `Open`, `Drop` | Reject these operations. No URL-based open, forced version, automatic repair or downgrade. |

## 4. Failure and restart

On cancellation, replay mismatch, failed step or cleanup error before commit,
abort startup and roll back the whole batch. Preserve the primary error
and any cleanup failure. Close all readers and the reference database.
No pending reader or worker may continue to use resources after return.

Report the database role and failed step without logging rows or SQL bodies.
A process exit or ambiguous commit error requires reopening under the same
checks. Only a complete old or complete new state is valid. Reject unexpected
metadata, including `schema_migrations`, even if it claims a clean version.
Never delete, stamp or recreate the database to bypass a mismatch. A newer
schema still requires the matching binary or a pre-upgrade backup.
