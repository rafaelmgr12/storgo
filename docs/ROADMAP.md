# Storgo roadmap

**v0.5 is complete.** One node can [pull selected objects](v0.5.md) from
another. All five [v0.4 completion checks](#v04-completion-checks) are done. Storgo uses the [experimental Go messaging API](peer-messaging.md)
for peer identity requests. The [adoption review](rfcs/0002-peer-messaging.md#adoption-review)
records the results and the pending first-use check.
[RFC 0003](rfcs/0003-pull-based-object-replication.md) defines automatic
replication for v0.5. The
[verification record](benchmarks/0003-pull-based-object-replication.md)
lists the completed release checks.

**[First sync test](product/vision.md).** Can someone save a file on a laptop while their
desktop is off, then tell when that version is available in the desktop
folder? Start with two computers owned by one person on a trusted LAN.
Both services must be online together to transfer data. Use test files
and keep independent backups. At each milestone check whether users can
identify the latest copy, explain pending work and recover from failure.

| Milestone | Status | What users can do or expect |
| --- | --- | --- |
| [v0.1 — Local storage](v0.1.md) | Implemented | Store immutable objects by content and verify them on disk. |
| [v0.2 — Distributed storage](v0.2.md) | Implemented | Push and fetch whole objects between explicitly selected nodes. |
| [v0.3 — Developer experience](v0.3.md) | Implemented | Run nodes and use the CLI, HTTP API or Compose walkthrough. |
| [v0.4 — Reliability and observability](v0.4-observability.md) | Implemented | Inspect HTTP requests and individual push outcomes, and reconcile explicit peers. |
| [v0.5 — Automatic replication](#v05--automatic-replication) | Implemented | Pull missing objects from one configured source after a restart or outage. |
| [v0.6 — One-way folder sync](#v06--one-way-folder-sync) | Implemented | Open the latest delivered file on the desktop and see any conflicts. |
| [v0.7 — Secure pairing](#v07--secure-pairing) | Proposed | Approve or revoke devices and limit their access to specific folders. |
| [v0.8 — Self-hosted delivery](#v08--self-hosted-delivery) | Proposed | Store a file on a third device when the laptop and desktop are never online together. |
| [v0.9 — Desktop pilot](#v09--desktop-pilot) | Proposed | Set up a folder and tell when it is safe to turn off the sender. |
| [v1.0 — Independent operation](#v10--independent-operation) | Target | Run direct and self-hosted storage without a vendor account or internet access. |
| [Managed delivery](#managed-delivery) | Research | Evaluate an optional paid service for people without an always-on device. |
| [Discovery and scaling](#discovery-and-scaling) | Deferred | Revisit once the folder pilot identifies a bottleneck. |

Checked items describe merged functionality or recorded verification for
`storgod`. Milestones describe engineering progress, not release tags.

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

### v0.4 completion checks

- [x] **Retry a truncated transfer.** [TestFetchRejectsTruncatedObject](../internal/node/transfer_test.go)
  checks that neither the requested ID nor the truncated payload ID appears.
  A second fetch reconnects and verifies the final digest.
- [x] **Simulate a failed disk write.** [TestVerifiedDiskWriteFailure](../internal/store/write_failure_test.go)
  limits file size in an isolated child on macOS and Linux. It checks that no
  object or staging file remains. [Concurrent publication tests](../internal/store/verified_test.go)
  also check that a reader cannot see a partial object.
- [x] **Restart an abruptly terminated node.** [TestAcknowledgedReplicaSurvivesKill](../internal/node/restart_test.go)
  kills the receiver after a matching push acknowledgement. Reopening its
  directory preserves the node ID, object bytes and SHA-256 digest.
- [x] **Count replication attempts by outcome.** [TestReplicationMetrics](../internal/httpapi/observability_test.go)
  verifies that one HTTP 502 during reconciliation can represent one
  successful push and one failure. The [monitoring guide](v0.4-observability.md#replication-outcomes)
  explains the two series and how they relate to HTTP requests.
- [x] **Publish reproducible measurements.** The [benchmark report](benchmarks/0001-verified-object-transfers.md)
  documents hardware, filesystems, Go versions, 1 MiB payloads, commands,
  allocation counts and five-sample ranges. It separates first publication
  from repeated reconciliation.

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
- [x] Supply a Docker image, a two-node Compose setup with separate local data directories
  and a [local walkthrough](commands.md).
- [x] Provide Make targets for development, tests and benchmarks and
  [CI](../.github/workflows/go-build-test.yml) for Linux and macOS.
  The mixed-version matrix requires two explicit binary paths.

## Proposed next milestones

The [original brief](technical-assessment.md) proposed discovery and scaling.
First test automatic delivery and file availability with a fixed destination.
Keep object storage independent of folder names and version policy.
The open-source local and self-hosted modes should work independently
of any managed service, including during setup and recovery.

Ask five people about their last real transfer. Record whether their
devices were ever online together on the same network.

### v0.5 — Automatic replication

[RFC 0003](rfcs/0003-pull-based-object-replication.md) ·
[Tech Spec 0003](tech-specs/0003-pull-based-object-replication.md) ·
[Implementation Plan 0003](plans/0003-pull-based-object-replication.md)

- [x] Persist only explicitly selected IDs in the source catalog. Preserve
  local-only uploads and manual transfers. Keep both roles off by default.
- [x] Read the catalog in pages of up to 256 IDs. Check the expected source
  on every page and object response. Node IDs do not authenticate peers.
- [x] Pull missing objects sequentially at startup and 30 seconds after each
  cycle. Resume after an interruption by checking the destination store.
- [x] With B offline, share ten objects on A and keep one private. Restart
  A and then B. Verify the ten digests, absence of the private object and
  zero downloads during the next unchanged scan.

Only B reports local receipt. A successful share confirms the selection on A.
Folder publication, remote confirmation and recovery from silent corruption
remain separate concerns.

Use the [Compose pilot](docker.md#automatic-replication-with-rest-client) for
manual testing. Run `make docker-e2e-replication` to exercise an outage.
The [verification record](benchmarks/0003-pull-based-object-replication.md)
covers the standard Docker build, the manual-transfer test and the full
`make check` on macOS.

### v0.6 — One-way folder sync

[RFC 0006](rfcs/0006-one-way-folder-sync.md) defines the design ·
[Tech Spec 0006](tech-specs/0006-one-way-folder-sync.md) ·
[Implementation Plan 0006](plans/0006-one-way-folder-sync.md)

Follow the [guide](v0.6.md) to use it. The
[verification record](benchmarks/0004-one-way-folder-sync.md) links each scenario
to its test.

**No user has tried it yet.** The five-person trial is on hold until the
[desktop pilot](#v09--desktop-pilot), because setup needs a terminal today and
would hide what the trial should measure. Keep using test files until then.

- [x] Configure one source and one destination root locally. Scan at startup
  and periodically. Track relative path, source revision and object ID.
  Skip unstable writes and report files above the 64 MiB transfer limit.
- [x] Keep received paths inside the configured root, reject symlink escapes
  and publish verified bytes atomically. Update a file only if it still
  matches the previous delivery. Preserve both versions on a conflict.
- [x] Record the outcome for each path and revision durably. Show "available"
  only after the receiver confirms publication of that revision. Replaying
  a delivery must not duplicate a conflict or roll back a newer revision.
  Keep destination edits local and leave deletions unpropagated.
- [x] Repeat the outage test with a real PDF. Open the desktop file and
  compare its digest. Repeat with a conflicting desktop edit, an older
  delayed revision and a failed folder write after successful object receipt.

### v0.7 — Secure pairing

<<<<<<< HEAD
[RFC 0009](rfcs/0009-secure-pairing.md) defines the design ·
[Tech Spec 0009](tech-specs/0009-secure-pairing.md) ·
[Implementation Plan 0009](plans/0009-secure-pairing.md)
=======
[RFC 0009](rfcs/0009-secure-pairing.md) defines the design.
>>>>>>> origin/master

- [ ] Complete the [security work](#security-before-untrusted-deployment).
  Pair two devices locally, grant folder access and revoke it without
  relying on a vendor account.
- [ ] Test unknown and revoked peers, unauthorized HTTP requests, disallowed
  destinations and writes outside the granted folder. Review internet
  exposure separately before supporting remote access.

### v0.8 — Self-hosted delivery

Test whether people can leave a third device online when the laptop and
desktop are used at different times.

- [ ] Use a third `storgod` instance on a trusted LAN. Persist the bytes,
  intended recipient, relative path and revision before confirming custody.
  Define disk limits and retention. Never count custody as final delivery.
- [ ] Start with the desktop off. Wait for custody, shut down the laptop,
  restart the third node and only then start the desktop. Verify a single
  correct file and return the final receipt when the laptop reconnects.
- [ ] Simulate full storage and a lost receipt. Preserve the source, report
  a blocked handoff when needed and avoid duplicate delivery on retry.

### v0.9 — Desktop pilot

- [ ] Support setup, pairing and folder selection without a terminal.
  Explain offline peers, low disk space, conflicts and the last confirmed
  revision. State when the sender may go offline.
- [ ] Run the five-person trial moved from [v0.6](#v06--one-way-folder-sync),
  with test data. Aim for four of five participants completing setup and
  identifying the current copy unaided. Record setup time, time from
  reconnection to publication, requests for help and repeat use after a week.
  Investigate every false confirmation or lost edit before expanding the pilot.

### v1.0 — Independent operation

- [ ] With internet access disabled, install from a local package, pair,
  transfer, restart and recover pending work for both direct and self-hosted storage.
- [ ] Verify that upgrades preserve identities, files and pending work.
  Document supported systems, limits, recovery and independent backups.
  Confirm that delivered files remain readable after stopping Storgo.

### Managed delivery

[Managed delivery](product/vision.md#where-the-data-lives) is optional and
outside the v1.0 requirements.

- [ ] Validate demand for temporary, opt-in storage with people who lack
  an always-on device. Estimate storage, egress, request and support
  costs before selecting a provider. Keep provider code out of the core.
- [ ] Before a paid pilot, review end-to-end encryption, key recovery,
  metadata exposure, quotas, expiration, deletion and cancellation.
  Never upload without consent. If a transfer expires before collection,
  preserve the original and explain how to resend it.

Defer mobile clients, two-way edits, public links and permanent managed
storage until a specific use case justifies the work.

### Discovery and scaling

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
records issues in the original experiment, outside the current service
milestones. Its command, server and store were removed, which closed the
findings about them. [Plan 0004](plans/0004-remove-original-experiment.md)
covers the rest.

- [x] Align the sample YAML with the keys read by [internal/config](../internal/config/config.go)
  and use them in `storgod`.
- [x] [Close test listeners on ephemeral ports](../pkg/p2p/tcp_transport_test.go).
- [ ] Decide whether to remove the original TCP transport, which is still
  exported from [pkg/p2p](../pkg/p2p/tcp_transport.go).

Keep earlier ideas such as extra storage backends, alternative transports
and erasure coding in the [archive](legacy-roadmap.md) until a measured need
justifies a milestone.
