# Tech Spec 0008 — Run golang-migrate in one SQLite transaction

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0008](../rfcs/0008-golang-migrate.md) |
| Compatibility | [Tech Spec 0007](0007-sqlite-migrations.md) |

A daemon must reopen files from the previous release and leave files
readable by any binary that supports their schema versions. A failed
attempt must be safe to retry by restarting the daemon.

## 1. Ownership

Keep `sqlitedb.Migrate(ctx, db, files) error`. Its callers supply independent
embedded histories and retain ownership of their [SQLite pools](../../internal/sqlitedb/sqlitedb.go).
Each call owns one transaction on the live database and one isolated
in-memory reference. Preserve the current connection settings and startup
order. Do not acquire another connection from the single-connection pool
during the transaction.

The [catalog](../../internal/catalog/catalog.go) still reconciles object
availability. [Folder startup](../../internal/folder/state.go) still checks
the role and binds the receiver after migration commits. A later role
failure cannot roll back a committed upgrade. The
[receipt and recovery rules](0007-sqlite-migrations.md#3-folder-schema-1-to-2)
remain in force.

## 2. Embedded source

Enumerate `migrations/*.sql` in lexical order. Require a nonempty history
with consecutive four-digit prefixes starting at `0001_`. Reject gaps,
duplicate numbers and malformed names before applying any SQL. Preserve
the original path in errors.

Expose virtual `.up.sql` names through the library's
[bindata source](https://github.com/golang-migrate/migrate/blob/v4.20.1/source/go_bindata/go-bindata.go).
Resolve each alias with `fs.ReadFile` against the original embedded file.
No generator or renamed file is required. Only trusted, embedded SQL is
executable. Each file must work against both an empty reference and live
rows. Transaction control and version writes belong to the adapter.

## 3. Transaction and version mapping

Let V be the installed `PRAGMA user_version` and N the history length.
Reject V outside 0 through N. Rebuild the reference up to V and compare
the [ordered schema definitions](0007-sqlite-migrations.md#2-one-transaction-per-database)
before any pending change. When V equals N, validate and commit without
writing a version.

For V below N, create a private [golang-migrate instance](https://github.com/golang-migrate/migrate/blob/v4.20.1/migrate.go)
with the embedded source and a driver bound to this call. Map zero to
`database.NilVersion`. Other versions retain their numbers.

1. Request one forward step at a time with `Steps(1)`. A single call to
   `Up` can start buffering later files before the current step finishes.
   A failed step must leave no pending reader blocked on its pipe.
2. Keep dirty and clean transitions in memory. Read the entire step before
   executing it. Run the SQL on the reference first, then on the live
   transaction with the caller's context. Only a successful execution
   may advance the driver. Reject a skipped or missing body even if the
   library treats it as an empty migration.
3. Close the instance and surface errors from both drivers. Require the
   clean target N and compare the final schema. Write `user_version` once
   and commit once. SQLite supplies locking and rollback. The driver
   cannot open another database, drop data or commit an individual step.

The stock SQLite driver, `schema_migrations` table and `version_unique`
index are excluded. A missing version, invalid SQL, constraint error,
schema mismatch or cancellation aborts the batch. Never mark a failed
step clean on disk. After process loss, reopen and let SQLite recover
the transaction before checking V again.

## 4. Verification boundaries

Use disposable databases. Compare populated rows and ordered schema
definitions before and after failures. Exercise both histories, a second
open at N, cancellation, process death and a retry. Run the
[mixed-version tests](../../cmd/storgod/folder_upgrade_test.go) with a
schema 1 binary. Also reopen candidate files with the last schema 2
binary and check the catalog selection and receipt identity.
