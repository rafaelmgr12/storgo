# Implementation Plan 0001 — Verified object transfers

**Status** — Merged into `master` in PRs #24–#28. See the [delivery record](../ROADMAP.md#verified-transfers--merged-during-v04) for the follow-up in #30.

[Decision record](../rfcs/0001-go-interfaces-and-object-transfers.md) ·
[Technical specification](../tech-specs/0001-verified-object-transfers.md) ·
[Validation and benchmarks](../benchmarks/0001-verified-object-transfers.md)

## Objective

Make the store responsible for opening verified content with a known size
and checking incoming bytes before publication. Keep framing, limits,
cancellation and peer acknowledgements in the node. Preserve the v1 protocol,
CLI, HTTP status mappings, identity and existing object layout.

## Delivery sequence

Each row builds on the previous one. Keep the characterization tests when
reverting a later change. Revert dependent production changes in reverse
order if review identifies a regression.

| Phase | Change | Evidence required |
| --- | --- | --- |
| 0. Baseline | Export `200bac7` to an isolated directory. Build and retain the baseline binary. Capture vet, tests, race, coverage and five benchmark samples. | Use the same first-publication benchmark fixture in both trees. |
| 1. Characterization | [0482214](https://github.com/rafaelmgr12/storgo/commit/0482214) records wrong and truncated payload IDs, mismatched acknowledgements, empty uploads over P2P and HTTP failures. | Run the additional tests against the unmodified production packages. |
| 2. Verified reads | [ec8db8f](https://github.com/rafaelmgr12/storgo/commit/ec8db8f) adds `OpenVerified` and shares the file opening and digest logic. | S1 verifies handle identity, size, offset and classified failures. |
| 3. Verified writes | [bb362c8](https://github.com/rafaelmgr12/storgo/commit/bb362c8) shares one publication routine between `Put` and `PutVerified`. | S2–S7 cover length, digest, duplicates, concurrent writes, disk errors and late failures. |
| 4. Outbound migration | [06ac175](https://github.com/rafaelmgr12/storgo/commit/06ac175) introduces the private `transferStore` interface, verified opens and per-call dialing. | N1 exercises non-file readers, failing writes and reader ownership. |
| 5. Inbound migration | [29824cc](https://github.com/rafaelmgr12/storgo/commit/29824cc) routes incoming push and fetch bodies directly into the store. | N2–N3 cover limits, unexpected headers, truncation, explicit retry and a lost acknowledgement. |
| 6. Lifecycle | [0d9e332](https://github.com/rafaelmgr12/storgo/commit/0d9e332) adds cancellation, shutdown, duplicate suppression and HTTP storage failure coverage. | N4 and H1 exercise resources and external behavior. |
| 7. Compatibility | [2f0a953](https://github.com/rafaelmgr12/storgo/commit/2f0a953) exercises independently built binaries. Run the [opt-in matrix](../../cmd/storgod/compatibility_test.go) with fresh roots, then compare benchmarks. | Eight cases on each OS, including rollback. Compare ranges as well as medians. |
| 8. Documentation | Update [storage](../v0.1.md), [peer transfers](../v0.2.md) and the [documentation index](../README.md). | Review compatibility evidence and performance trade-offs before merging. |

## Release checks and rollback

Run the [verification commands](../benchmarks/0001-verified-object-transfers.md#reproduction)
on Linux and macOS. Require all twelve specification scenarios, normal and
race suites, vet, build and mixed-version checks to pass. Confirm no
filesystem casts, payload hashing or incoming temporary-file creation in
the peer transfer helpers. Review all measured slowdowns with the benchmark
setup and raw ranges.

To roll back, stop the candidate before restarting the baseline binary on
the same root. Compare the node ID and download acknowledged objects to
verify their bytes. Never run both binaries on the same root concurrently.
A missing acknowledgement permits a retry of the same ID. It does not
prove that the destination lacks the object.

## Follow-up

The [roadmap](../ROADMAP.md) stays separate. This work adds interrupted
transfer recovery tests, write failure coverage and performance evidence.
The [abrupt restart test](../v0.2.md#recovery-after-abrupt-termination)
and [per-attempt metrics](../v0.4-observability.md#replication-outcomes)
followed separately in v0.4.
Automatic replication, discovery, chunking, authentication and legacy server
maintenance remain outside this change.
