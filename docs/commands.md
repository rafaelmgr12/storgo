# Development commands

For a two-node test without a local Go installation, use
[`make docker-e2e` or the manual Docker walkthrough](docker.md).

Run local commands from the repository root with GNU Make and Go (CI uses Go 1.26).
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
| `make build` | Build both binaries. |
| `make run` | Run the legacy experiment in `cmd/storgo`. |
| `make fmt` | Format Go source files in place. |
| `make vet` | Run Go static checks. |
| `make test`, `make race` | Run the suite normally or with race detection. |
| `make check` | Run vet, both test modes and the build. |
| `make coverage` | Print function coverage and save `coverage.out`. |
| `make bench` | Run both benchmark suites with memory statistics. |
| `make bench-store`, `make bench-node` | Measure storage or reconciliation. Use `BENCHTIME=1x` for a smoke test. |
| `make clean` | Remove the two binaries and coverage report. Node data stays on disk. |

## Docker Compose

Stop local servers using ports 8080 and 8081 first. Use `make docker-build`
for a standalone image tagged `storgo:local`. To run the [two-node Compose
setup](v0.3.md#docker-compose), use `make up`, inspect it with `make ps` and
follow logs with `make logs`. Use `PEER=node-b:7000` when replicating from A.
Run `make down` to stop the nodes and retain their volumes.
