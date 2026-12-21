# Storgo roadmap

**Last reviewed on 2026-12-21** against [master at 29cb493](https://github.com/rafaelmgr12/storgo/tree/29cb493619fc1013099c7bab7038a584944cedfd), including PR #30.

**Current milestone — v0.4.** Three of the five original completion checks
are done. The remaining work is to verify recovery after abrupt termination
and expose replication outcomes per attempt.

| Milestone | Status | What users can do or expect |
| --- | --- | --- |
| [v0.1 — Local storage](v0.1.md) | Implemented | Store immutable objects by content and verify them on disk. |
| [v0.2 — Distributed storage](v0.2.md) | Implemented | Push and fetch whole objects between explicitly selected nodes. |
| [v0.3 — Developer experience](v0.3.md) | Implemented | Run nodes and use the CLI, HTTP API or Compose walkthrough. |
| [v0.4 — Reliability and observability](v0.4-observability.md) | In progress | Inspect HTTP activity and request replication to several peers. |
| [v0.5 — Automatic replication](#v05--automatic-replication) | Proposed | Maintain a desired replica count after upload and peer outages. |
| [v0.6 — Discovery and scaling](#v06--discovery-and-scaling) | Proposed | Evaluate discovery, placement and chunking against measured workloads. |

Checked items describe merged functionality or recorded verification for
`storgod`. Milestones describe engineering progress, not release tags.
The legacy `cmd/storgo` experiment has a separate storage and networking model.

**Deployment boundary.** Use a trusted network. HTTP clients can supply peer
addresses. The HTTP and P2P services lack authentication and TLS. Complete
the [security work](#security-before-untrusted-deployment) before exposing
either service to untrusted clients.

## v0.4 — Reliability and observability

### Available now

- [x] Emit structured JSON logs with bounded route names, HTTP method, status
  and duration. Omit object IDs, query strings and peer addresses.
- [x] Export Prometheus HTTP request counters by method, route and status class
  at `GET /metrics`. Counters reset when the process restarts.
- [x] Expose process liveness at `GET /health` and local node readiness at
  `GET /ready`. Readiness does not check remote peers or guarantee a future write.
- [x] Reconcile one local object with 1–32 explicitly supplied addresses via
  `POST /reconcile/{id}`. Attempt each distinct address once, continue after
  peer failures and report partial failure as HTTP 502.
- [x] Test offline peers, wrong hashes, malformed headers, cancellation,
  interrupted inbound shutdown and retry after a lost acknowledgement.

An upload creates one local object. The caller still chooses peers and
schedules retries. A failed reconciliation can leave valid remote copies.
The service does not automatically replace corrupt replicas.

### Proposed v0.4 completion checks

This is the original five-item checklist. The count above refers only to
these checks, independent of the other completed work.

- [x] **Retry a truncated transfer.** [TestFetchRejectsTruncatedObject](../internal/node/node_test.go)
  checks that neither the requested ID nor the truncated payload ID appears.
  A second fetch reconnects and verifies the final digest.
- [x] **Simulate a failed disk write.** [TestVerifiedDiskWriteFailure](../internal/store/write_failure_test.go)
  limits file size in an isolated child on macOS and Linux. It checks that no
  object or staging file remains. [Concurrent publication tests](../internal/store/put_verified_test.go)
  also check that a reader cannot see a partial object.
- [ ] **Restart an abruptly terminated node.** Kill a receiver after a push
  acknowledgement, without graceful shutdown. Reopen the same directory,
  compare the node ID and verify the acknowledged bytes and digest.
  [Graceful restart](../internal/node/node_test.go) and [binary rollback](../cmd/storgod/compatibility_test.go)
  already pass. Neither exercises abrupt termination.
- [ ] **Count replication attempts by outcome.** Count completed outbound
  successes and failures for direct pushes and reconciliation. Test one
  reachable and one unavailable destination in the same request. Expect one
  success and one failure, even though the HTTP response is a single 502.
  Exclude object IDs and peer addresses from labels. The current
  [HTTP counters](../internal/httpapi/observability.go) cannot show this split.
- [x] **Publish reproducible measurements.** The [benchmark report](benchmarks/0001-verified-object-transfers.md)
  documents hardware, filesystems, Go versions, 1 MiB payloads, commands,
  allocation counts and five-sample ranges. It separates first publication
  from repeated reconciliation.

**Suggested order.** Verify abrupt restart first, then add per-attempt
counters. Close v0.4 once both checks have passing tests and the monitoring
guide describes the new metrics.

## Verified transfers — merged during v0.4

This work implements [RFC 0001](rfcs/0001-go-interfaces-and-object-transfers.md)
and its [technical specification](tech-specs/0001-verified-object-transfers.md).
The [implementation plan](plans/0001-verified-object-transfers.md) records
the original phases. The follow-up in #30 keeps the same storage contract.

| Merged change | Result |
| --- | --- |
| [#24](https://github.com/rafaelmgr12/storgo/pull/24) | Characterization tests and an empty-destination benchmark. |
| [#25](https://github.com/rafaelmgr12/storgo/pull/25) | `OpenVerified` returns the verified handle and length. `PutVerified` checks length and digest before publication. |
| [#26](https://github.com/rafaelmgr12/storgo/pull/26) | Peer transfers use a private `transferStore` contract. One store-owned staging file replaces the two incoming copies. |
| [#27](https://github.com/rafaelmgr12/storgo/pull/27) | Lifecycle, HTTP error, mixed-version transfer and rollback tests. |
| [#28](https://github.com/rafaelmgr12/storgo/pull/28) | Design records, implementation plan, updated guides and benchmark results. |
| [#30](https://github.com/rafaelmgr12/storgo/pull/30) | A private `transfer` handles protocol operations. Reconciliation accepts a push function. Outbound connections close once and cancellation preserves peer failures. |

On 2026-12-21, build, vet, normal and race suites passed on macOS arm64
with Go 1.27.1 at `29cb493`. Both runs enabled the eight-case binary
compatibility matrix against `200bac7`. The published macOS and Linux
performance measurements predate #30.

## Delivered foundations

### v0.1 — Local storage

- [x] Identify immutable objects by the SHA-256 of their bytes and deduplicate
  identical content within a store.
- [x] Stream writes, reads and explicit integrity verification. Ordinary
  `Get` does not recompute the digest.
- [x] Publish by hard link, sync files and directories, and verify existing
  copies without replacing a corrupt destination.
- [x] Exercise concurrent writers, persistence on reopen, error cleanup and
  offline removal of abandoned staging files in [store tests](../internal/store/object_store_test.go).

### v0.2 — Distributed storage

- [x] Persist node identity across restarts and reject malformed identities.
- [x] Use versioned [TCP control frames](../pkg/p2p/frame.go), one request
  per connection, deadlines and context cancellation.
- [x] Replicate to an explicit peer, require a matching acknowledgement and
  verify remote fetches before local publication.
- [x] Exercise empty and 64 MiB transfers, reject invalid sizes and bound
  inbound concurrency to 32 connections per node.

### v0.3 — Developer experience

- [x] Provide [HTTP endpoints and CLI commands](v0.3.md) for upload,
  download, replication and fetch. Limit HTTP uploads to 64 MiB.
- [x] Configure data paths, listener addresses and client URLs with flags
  and environment variables.
- [x] Supply a Docker image, a two-node Compose setup with separate volumes
  and a [local walkthrough](commands.md).
- [x] Provide Make targets for development, tests and benchmarks and
  [CI](../.github/workflows/go-build-test.yml) for Linux and macOS.
  The mixed-version matrix requires two explicit binary paths.

## Proposed next milestones

The [original brief](technical-assessment.md) placed discovery and scaling
in v0.5. The current proposal prioritizes automatic recovery on explicitly
configured peers before introducing discovery.

### v0.5 — Automatic replication

- [ ] Define how the local copy counts toward the replica target and what
  an upload acknowledgement guarantees when peers are offline.
- [ ] Persist the desired replica count and peer set across restarts.
- [ ] Schedule replication after upload and repair missing copies in the
  background with bounded concurrency, retries and backoff.
- [ ] Demonstrate that an offline peer catches up after returning without
  a manual HTTP request. Verify the digest and avoid duplicate work after retry.

### v0.6 — Discovery and scaling

- [ ] Evaluate automatic discovery and placement across distinct nodes.
- [ ] Measure whole-object transfer costs before choosing chunk boundaries,
  manifest format, partial retrieval or parallel downloads.
- [ ] If chunking is adopted, test ordered reconstruction, integrity and
  recovery when a chunk replica is unavailable.
- [ ] Document a concrete scaling need and compare simpler options before
  adopting a distributed hash table.

### Security before untrusted deployment

- [ ] Authenticate peer identities and protect transport with TLS.
- [ ] Authenticate and authorize HTTP clients and restrict permitted peer destinations.
- [ ] Evaluate encryption at rest and key management against the deployment threat model.

## Separate maintenance backlog

The [legacy review](rfcs/0001-go-interfaces-and-object-transfers.md#separate-maintenance-findings)
records these issues outside the current service milestones.

- [ ] Close legacy file handles and scope deletion to the requested object.
- [ ] Synchronize legacy peer-map access and add a concurrent regression test.
- [ ] Align the sample YAML with the legacy configuration keys.
- [ ] Isolate legacy storage tests and release test listeners on ephemeral ports.

Keep earlier ideas such as extra storage backends, alternative transports
and erasure coding in the [archive](legacy-roadmap.md) until a measured need
justifies a milestone.
