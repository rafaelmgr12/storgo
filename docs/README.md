# Storgo documentation

System overview · [English](OVERVIEW.en.md) · [Português](OVERVIEW.md)

For [automatic replication in Compose](docker.md#automatic-replication-with-rest-client),
run `make up-replication` and open [replication.http](replication.http).
Use `make docker-e2e-replication` to check recovery after an outage and
`make docker-e2e-folder` to check [one-way folder sync](v0.6.md).

Start with the [Docker Compose walkthrough](docker.md) to test two nodes
with VS Code REST Client, curl or `make docker-e2e`. To run the nodes
directly with Go, see [development commands](commands.md). Run `make help`
for the command list.

| Guide | What it covers |
| --- | --- |
| [Local storage](v0.1.md) | Content IDs, publication, integrity and crash recovery |
| [Storage nodes](v0.2.md) | Identity, peer protocol and transfer limits |
| [Exchange messages between Go peers](peer-messaging.md) | Experimental `p2p.Listen` and `p2p.Call`, two-way echo and Storgo hello |
| [CLI and HTTP API](v0.3.md) | Configuration, routes and Docker Compose |
| [Observability and reconciliation](v0.4-observability.md) | Logs, health, readiness, metrics and partial failures |
| [Automatic replication](v0.5.md) | Two-node pilot, selection, recovery and [verification results](benchmarks/0003-pull-based-object-replication.md) |
| [One-way folder sync](v0.6.md) | Setup, status, conflicts, backup and recovery, with [verification results](benchmarks/0004-one-way-folder-sync.md) |
| [Development commands](commands.md) | Building, running, testing and benchmarking |

## Project planning

- Product vision — [English](product/vision.md) · [Português](product/vision.pt-BR.md)
- [Current roadmap](ROADMAP.md) — v0.6 complete, v0.7 in design
- [RFC 0009 — Secure pairing](rfcs/0009-secure-pairing.md) — accepted
<<<<<<< HEAD
- [Tech Spec 0009 — Secure pairing](tech-specs/0009-secure-pairing.md) — accepted
- [Implementation Plan 0009 — Secure pairing](plans/0009-secure-pairing.md) — accepted
=======
>>>>>>> origin/master
- [RFC 0008 — Adopt golang-migrate for SQLite upgrades](rfcs/0008-golang-migrate.md) — proposed
- [Tech Spec 0008 — Run golang-migrate in one SQLite transaction](tech-specs/0008-golang-migrate.md) — proposed
- [Implementation Plan 0008 — Replace the SQLite migration loop](plans/0008-golang-migrate.md) — proposed
- [RFC 0007 — Keep the shared SQLite migration runner](rfcs/0007-sqlite-migrations.md) — proposed
- [Tech Spec 0007 — SQLite upgrades for catalog and folder state](tech-specs/0007-sqlite-migrations.md) — proposed
- [Implementation Plan 0007 — Verify SQLite upgrades across both databases](plans/0007-sqlite-migrations.md) — proposed
- [RFC 0006 — One-way folder sync](rfcs/0006-one-way-folder-sync.md) — accepted
- [Tech Spec 0006 — One-way folder sync](tech-specs/0006-one-way-folder-sync.md) — accepted
- [Implementation Plan 0006 — One-way folder sync](plans/0006-one-way-folder-sync.md) — accepted
- [RFC 0005 — HTTP routing and middleware](rfcs/0005-http-routing.md) — accepted
- [Tech Spec 0005 — HTTP routing and middleware](tech-specs/0005-http-routing.md) — proposed
- [Implementation Plan 0005 — HTTP routing and middleware](plans/0005-http-routing.md) — proposed
- [Implementation Plan 0004 — Remove the original experiment and reuse its configuration](plans/0004-remove-original-experiment.md) — proposed
- [RFC 0003 — Pull-based object replication](rfcs/0003-pull-based-object-replication.md) — accepted
- [Tech Spec 0003 — Pull-based object replication](tech-specs/0003-pull-based-object-replication.md)
- [Implementation Plan 0003 — Pull-based object replication](plans/0003-pull-based-object-replication.md)
- [Compose replication workflow plan](plans/0003-compose-replication.md)
- [RFC 0002 — Exchange messages between Go peers](rfcs/0002-peer-messaging.md) · [Investigation](rfcs/0002-p2p-evidence.md)
- [Peer messaging adoption review](rfcs/0002-peer-messaging.md#adoption-review) · [Benchmark results](benchmarks/0002-peer-messaging.md)
- [Tech Spec 0002 — Go peer messaging](tech-specs/0002-peer-messaging.md)
- [Implementation Plan 0002 — Go peer messaging](plans/0002-peer-messaging.md)
- [RFC 0001 — Go interfaces and ownership of object transfers](rfcs/0001-go-interfaces-and-object-transfers.md)
- [Tech Spec 0001 — Verified object transfers](tech-specs/0001-verified-object-transfers.md)
- [Implementation Plan 0001 — Verified object transfers](plans/0001-verified-object-transfers.md)
- [Verified transfer validation and benchmarks](benchmarks/0001-verified-object-transfers.md)
- [Contribution guidelines](CONTRIBUTING.md)
- [Go style and testing](go-style.md)
- [Coding agent guide](../AGENTS.md) — project rules and skills for AI coding agents
- [Original technical assessment brief](technical-assessment.md)
- [Archived feature ideas](legacy-roadmap.md)
