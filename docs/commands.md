# Development commands

For a two-node test without a local Go installation, use
[`make docker-e2e` or the manual Docker walkthrough](docker.md).

Run local commands from the repository root with GNU Make and Go 1.26 or later.
Install curl for health checks, metrics and reconciliation. Docker with Compose
is optional. Run `make help` to see all targets.

## Copy a file between two local nodes

Start node A in one terminal.

```sh
make serve
```

Start node B in a second terminal. Each node needs its own data directory,
HTTP address and P2P address.

```sh
make serve DATA=./storgo-data-b HTTP=127.0.0.1:8081 P2P=127.0.0.1:7001
```

In a third terminal, check node A and upload this repository's README.

```sh
make health
make ready
make put FILE=README.md
```

Replace the placeholder below with the 64-character `id` from the JSON
response. The HTTP client talks to `API`. The node connects to `PEER` over TCP.

```sh
ID='paste-the-returned-digest-here'
make replicate ID="$ID" PEER=127.0.0.1:7001
make get API=http://127.0.0.1:8081 ID="$ID" > copy.txt
cmp README.md copy.txt
```

A successful comparison prints nothing. To pull from B into A or repeat the
push from A to a list of peers, run the following commands.

```sh
make fetch ID="$ID" PEER=127.0.0.1:7001
make reconcile ID="$ID" BODY='{"peers":["127.0.0.1:7001"]}'
make metrics
```

Stop each server with Ctrl+C. Data persists across restarts. The examples
assume the [default environment](v0.3.md#configuration). Make variables
`DATA`, `HTTP`, `P2P` and `API` override their corresponding `STORGO_*` settings.

## Build and test

| Command | Purpose |
| --- | --- |
| `make deps` | Download dependencies. |
| `make daemon` | Build `bin/storgod` for serving and client operations. |
| `make build` | Same as `make daemon`. |
| `make fmt` | Format Go source files in place. |
| `make vet` | Run Go static checks. |
| `make lint` | Run golangci-lint. Install the version named in the Makefile first. |
| `make vuln` | Check for known vulnerabilities in code the project calls. Needs internet access. |
| `make test`, `make race` | Run the suite normally or with race detection. |
| `make check` | Run vet, both test modes and the build. |
| `make coverage` | Print function coverage and save `coverage.out`. |
| `make bench` | Run both benchmark suites with memory statistics. |
| `make bench-store`, `make bench-node` | Measure storage or reconciliation. Use `BENCHTIME=1x` for a smoke test. |
| `make clean` | Remove the binary and coverage report. Node data stays on disk. |

## Catalog migrations and sqlc

The catalog uses [numbered SQLite migrations](../internal/catalog/migrations)
as the schema for both the publisher and [sqlc](../sqlc.yaml). The daemon
embeds the SQL files and applies pending versions at publisher startup.
`internal/folder` keeps `folder.db` and `internal/pairing` keeps `pairing.db` in
the same way, each with its own `migrations`, `queries.sql` and generated
package. Generated Go files are committed so normal builds, Docker and tests need
only the existing Go dependencies.

[golang-migrate](tech-specs/0008-golang-migrate.md) runs forward steps
inside a single SQLite transaction per database. The daemon supplies
virtual `.up.sql` names. Keep the original filenames below. Use the daemon
for upgrades. Running the standalone SQLite driver on these files would
add metadata that the schema check rejects.

For catalog changes, install [sqlc v1.31.1](https://github.com/sqlc-dev/sqlc/releases/tag/v1.31.1)
on your PATH or pass `SQLC=/path/to/sqlc` to Make.

1. For a schema change, append the next file, for example
   `internal/catalog/migrations/0002_add_index.sql`. Use four consecutive
   digits starting at `0001`. Keep previous files unchanged. Write forward
   SQL that works on both an empty database and existing data. The runner
   owns transaction boundaries and `PRAGMA user_version`.
2. Edit [queries.sql](../internal/catalog/queries.sql) for query changes.
   A query-only change needs no migration.
3. Regenerate, check for stale output and test the catalog.

   ```sh
   make sqlc-generate
   make sqlc-check
   go test ./internal/catalog/...
   ```

4. Commit the changed SQL and [generated Go files](../internal/catalog/catalogdb)
   together. Include an upgrade test that preserves existing selections.
   Run `make sqlc-check` alone to verify a checkout without rewriting files.

Stop the publisher and back up its data directory before upgrading.
A failed migration rolls back all pending changes. An older binary rejects
newer schemas. Restore the pre-upgrade backup if a downgrade requires it.

## Docker Compose

| Command | Mode |
| --- | --- |
| `make up` | Run manual transfers with both automatic roles disabled. |
| `make up-replication` | Start a publisher on A and a puller on B. Follow [replication.http](replication.http). |
| `make docker-e2e` | Test explicit transfers with temporary ports and volumes. |
| `make docker-e2e-replication` | Test automatic recovery and unsharing in an isolated project. |
| `make docker-e2e-folder` | Test [one-way folder sync](v0.6.md) in an isolated project. |

The two startup modes share the local data directories under `.local-data/`.
See [switching modes and troubleshooting](docker.md#automatic-replication-with-rest-client).
Use Bash for the replication setup. For the automated tests, install the
[Docker test prerequisites](docker.md#automated-test).

Stop local servers using ports 8080 and 8081 first. Use `make docker-build`
for a standalone image tagged `storgo:local`. To run the [two-node Compose
setup](v0.3.md#docker-compose), use `make up`, inspect it with `make ps` and
follow logs with `make logs`. Use `PEER=node-b:7000` when replicating from A.
Run `make down` to stop the nodes and retain `.local-data/`.
