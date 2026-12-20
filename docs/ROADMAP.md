# Storgo roadmap

The current prototype targets trusted networks with explicitly configured
peers. These milestones describe implementation progress. They do not imply
published releases or production readiness.

| Milestone | Status | Scope |
| --- | --- | --- |
| [v0.1 — Local storage](v0.1.md) | Implemented | Immutable SHA-256 objects, streaming, deduplication, atomic publication, verification, cleanup and concurrency tests |
| [v0.2 — Distributed storage](v0.2.md) | Implemented | Persistent identities, framed TCP protocol, explicit replication, verified fetch and integration tests |
| [v0.3 — Developer experience](v0.3.md) | Implemented | HTTP API, CLI, environment configuration, Docker and Compose |
| [v0.4 — Reliability and observability](v0.4-observability.md) | In progress | Structured HTTP logs, Prometheus counters, liveness, readiness, explicit reconciliation, failure tests and benchmarks |

## Proposed v0.4 completion checks

Existing tests cover truncated transfers, cancellation, offline peers and
partial reconciliation failures. The following work would extend that coverage.

- [ ] Interrupt a transfer, reconnect and verify the final digest after retry.
- [ ] Simulate a failed disk write and check that readers never see a partial object.
- [ ] Restart a terminated node and verify its identity and acknowledged objects.
- [ ] Record replication successes and failures without labeling metrics by peer or object.
- [ ] Publish repeatable storage and reconciliation measurements with hardware,
      Go version, object sizes and [benchmark commands](commands.md#build-and-test).

## Proposed next milestones

The sequence below remains open for review. The [original brief](technical-assessment.md)
grouped discovery and scaling under v0.5.

- **v0.5 — Automatic replication.** Persist the desired replica count and peer
  set. Repair missing copies in the background with bounded retries and backoff.
  Demonstrate recovery after a peer returns without a manual HTTP request.
- **v0.6 — Discovery and scaling.** Evaluate peer discovery, placement and
  chunking against measured workloads. Require a concrete scaling need before
  adopting a distributed hash table.
- **Security before untrusted deployment.** Authenticate peers, protect
  transport, authorize API operations and evaluate encryption at rest.
  Move this work ahead of other milestones if the deployment boundary changes.

See the [archived roadmap](legacy-roadmap.md) for earlier feature ideas.
