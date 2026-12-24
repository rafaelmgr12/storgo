---
name: catalog-migration
description: Change the Storgo SQLite catalog safely. Use when adding or altering a table, column, index or query in internal/catalog, or when sqlc output is stale.
---

# Change the catalog

The reference is the "Catalog migrations and sqlc" section of
`docs/commands.md`. Read it first. It names the required sqlc version.

1. Decide which kind of change this is. A query-only change edits
   `internal/catalog/queries.sql` and needs no migration.
2. For a schema change, add the next numbered file in
   `internal/catalog/migrations/`, such as `0002_add_index.sql`.
   - Numbers are four digits and consecutive.
   - Never edit, rename or delete an existing migration. The daemon compares
     the stored schema with a replay of these files and refuses to start if
     they differ.
   - Leave out `BEGIN`, `COMMIT` and `PRAGMA user_version`. The runner owns them.
   - The SQL must work on an empty database and on one with saved selections.
3. Run `make sqlc-generate`. Never edit `internal/catalog/catalogdb` by hand.
4. For a schema change, add an upgrade test in
   `internal/catalog/migrate_test.go` that starts from the previous version
   and keeps existing selections.
5. Run `make sqlc-check` and `go test -race ./internal/catalog/...`.
6. Commit the SQL and the generated Go files together.
7. In the PR, say that older binaries reject the new schema and that operators
   should stop the publisher and back up its data directory before upgrading.

If sqlc is missing or has the wrong version, stop after writing the SQL and say
that the generated code is still pending. Do not imitate its output.
