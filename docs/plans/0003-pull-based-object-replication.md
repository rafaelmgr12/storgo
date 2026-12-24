# Implementation Plan 0003 — Pull-based object replication

| Field | Value |
| --- | --- |
| Status | Approved in [#83](https://github.com/rafaelmgr12/storgo/pull/83). [Verification in progress](../benchmarks/0003-pull-based-object-replication.md). |
| Decision | [RFC 0003](../rfcs/0003-pull-based-object-replication.md) |
| Contracts | [Tech Spec 0003](../tech-specs/0003-pull-based-object-replication.md) |
| Starting point | [`9764511`](https://github.com/rafaelmgr12/storgo/tree/976451195437cc8dfcdb605ab5a66da757ec39dc) |
| Exit condition | B recovers the selected objects from A after an outage, keeps private data out of the catalog and performs zero redundant downloads on the next stable scan. |

Deliver four implementation PRs in order. Each must build and pass its own
tests. Keep existing commands working and both new roles off by default.
The first two PRs perform no automatic downloads. Use only
disposable data on trusted networks throughout the pilot.

## Delivery sequence

```mermaid
flowchart TD
    A["1. Persist explicit selections"] --> B["2. Serve and validate catalog pages"]
    B --> C["3. Run verified pull cycles"]
    C --> D["4. Verify recovery and compatibility"]
    D --> E{"All exit checks pass?"}
    E -->|Yes| F["Record v0.5 evidence"]
    E -->|No| G["Keep the milestone open"]
```

### PR 1 — Catalog persistence

**Deliverable.** Add `internal/catalog` and its tests. Leave the runtime
disabled. Implement [the storage contract](../tech-specs/0003-pull-based-object-replication.md#3-sqlite-catalog)
before adding listeners or command flags.

- [x] Pin a compatible `modernc.org/sqlite` release and transitive dependencies
  in `go.mod` and `go.sum`. Record the version, minimum Go version and
  CGO-disabled build result. Keep the current Go directive unless reviewed
  separately.
- [x] Implement fresh schema creation, version checks, private file handling,
  selection, removal, startup verification and both indexed page queries.
  Exercise the real driver against temporary disk databases.
- [x] Use the existing store for validation. Test empty, exactly 64 MiB,
  oversized, missing, corrupt and unreadable objects. A failed selection
  must leave no new advertised ID.
- [x] Simulate termination before commit and after commit but before reply
  in an isolated child. Reopen the database and repeat the selection.
  Check one row, no accidental publication and no loss of private bytes.
- [x] Verify recovery with unavailable rows, a restored file, an unreadable
  database, an unknown schema and lock contention. Test more than one
  startup batch to catch nested queries on a single connection.

**Review gate.** Run the page matrix below directly against SQLite. Inspect
the continuation query with `EXPLAIN QUERY PLAN` for an indexed range scan.
Show that selection never depends on enumerating the object store.

### PR 2 — Explicit publishing and the catalog protocol

**Depends on PR 1.** Wire the opt-in publisher into
[serve](../../cmd/storgod/serve.go), [node construction](../../internal/node/node.go)
and the [existing peer dispatcher](../../internal/node/peer/transfer.go). Add a
page client for tests and the subsequent manager.

- [x] Implement `-publish-catalog`, `share`, `unshare`, the corresponding
  [client](../../internal/httpclient/client.go) and
  [selection handler](../../internal/httpapi/catalog.go). Cover flag precedence,
  disabled routes, status codes, repeated changes, bounded route labels and
  readback after unshare. Plain uploads stay out of the catalog.
- [x] Implement the [TCP v1 extension](../tech-specs/0003-pull-based-object-replication.md#4-tcp-v1-extension)
  with one frame per page. Feed fragmented frames, invalid JSON, missing
  fields, invalid IDs, oversized pages, duplicate keys and empty pages
  through a controlled TCP peer. Distinguish an unsupported request from
  a valid empty page.
- [x] Reject malformed or nonadvancing cursors, repeated IDs across page
  boundaries and an unexpected source. Preserve the existing connection
  lifetime rules. Release SQL rows before network writes. Verify close during an
  active query and failed HTTP bind after peer listener startup.

**Review gate.** Demonstrate two consecutive full pages over TCP and one
private ID absent from both. Prove zero automatic object requests with
publication alone. Existing manual operations must still work.

### PR 3 — Replication Manager and node lifecycle

**Depends on PR 2.** Connect the manager to the production fetch path and
the verified store. Keep the [manual reconciliation API](../../internal/node/reconcile.go)
independent.

- [x] Implement the manager and narrow adapters described in
  [ownership and lifecycle](../tech-specs/0003-pull-based-object-replication.md#2-ownership-and-lifecycle).
  Validate the pull address and expected identity together. Preserve
  default constructor behavior and reject the local identity.
- [x] Add the automatic-only source check to the object response header.
  Test a peer swap after listing, wrong ID, truncated body, size mismatch,
  wrong digest, disk failure and concurrent manual publication. Inspect
  both the requested and actual payload IDs after a rejected transfer.
- [x] Use a fake wait function and a blocking source to prove immediate
  startup, sequential reads, no overlap, immediate page continuation and
  exactly one 30-second wait after each finished cycle. Avoid real sleeps
  in scheduler tests.
- [x] Exercise all [cycle outcomes](../tech-specs/0003-pull-based-object-replication.md#5-reconciliation-and-diagnostics).
  Test cancellation during wait, blocked page read and blocked download.
  Check that close joins the manager, releases the listener and leaves
  no pending calls. Verify startup failure cleanup under the race detector.
- [x] Capture structured logs. Assert the expected counters, no IDs or
  addresses, unchanged push statistics and healthy local readiness while
  A is offline.

**Review gate.** Run the two-node scenario below. With a fault on one ID,
later objects still arrive. Restoring the source requires no operator retry.
Cancellation must preempt further requests.

### PR 4 — End-to-end evidence and operator documentation

**Depends on PR 3.** Add a reproducible integration target or suite using
temporary roots and ephemeral loopback ports. Include the exact invocations,
toolchains, platforms, revision and results in a verification record.

- [x] Run the [page matrix](#page-matrix) and [outage scenario](#two-node-outage-scenario)
  against real nodes. Count page and object requests at the peer boundary
  with a test observer. Do not infer network traffic from deduplicated files.
- [x] Run the existing old/new binary matrix and the extra cases below.
  See [compatibility results](../benchmarks/0003-pull-based-object-replication.md#functional-checks).
- [ ] Verify the [Docker build](../../Dockerfile) and the existing isolated
  `make docker-e2e` walkthrough.
- [x] Measure one warm, unchanged scan at 256, 512 and 4,096 IDs on loopback.
  Report page calls, object calls, duration and allocations per scan. Record
  source startup verification time separately. Investigate retained
  full-catalog buffers or repeated downloads before expanding scope.
- [x] Publish a two-terminal guide with separate data directories, explicit
  selection, expected ID, observable output, limits, recovery and opt-out.
  Explain that catalog visibility and known-ID reads have different rules.
  Update [the roadmap](../ROADMAP.md#v05--automatic-replication) only for
  checks supported by evidence.

**Review gate.** All acceptance cases have a linked result or a clearly
identified blocker. Leave v0.5 open if any mandatory case is missing.

## Page matrix

Use distinct canonical IDs sorted by binary collation. Track every returned
ID, including the first and last of each page. A stable scan must yield the
selected set exactly once and in order.

| Shared IDs | Page lengths in one cycle | Catalog calls | Downloads on an unchanged second cycle |
| ---: | --- | ---: | ---: |
| 0 | 0 | 1 | 0 |
| 1 | 1 | 1 | 0 |
| 255 | 255 | 1 | 0 |
| 256 | 256 | 1 | 0 |
| 257 | 256, 1 | 2 | 0 |
| 512 | 256, 256 | 2 | 0 |
| 513 | 256, 256, 1 | 3 | 0 |

Interrupt page two after 256 successful downloads. Require a partial
summary. The next cycle starts from page one and fetches only the remainder.
Separately, insert one ID on each side of the cursor between reads. Both
must be visible on the next stable scan if still selected. Removing a row
must never delete an object on B.

## Two-node outage scenario

1. Start A with publication enabled and B configured to pull from A. Put a
   private sentinel on B. Stop B.
2. Store eleven distinct objects on A and share ten of them. Restart A with
   the same directory, address and flags. Verify its identity is unchanged.
3. Restart B with its original settings. Await a complete cycle under a
   bounded test deadline. Compare all ten SHA-256 digests independently.
   Check the eleventh ID is absent on B and B's sentinel remains intact.
4. Observe a second cycle. Expect one catalog call, ten present objects and
   zero object requests. No manual replicate, fetch or reconcile command
   may participate in recovery.
5. Repeat with a new selection and interrupt a transfer halfway. Restart B
   and verify no partial object was visible. Only absent objects may be
   fetched again. Repeat with A offline at B startup, then restore A.

## Build and compatibility checks

Run `make check` on Linux and macOS for each implementation PR. Check the
module minimum Go version and the CI toolchain. For final compatibility
validation, run from the candidate checkout with a clean worktree and
baseline commit available locally.

```sh
set -eu
root=$(mktemp -d)
git worktree add --detach "$root/base" 976451195437cc8dfcdb605ab5a66da757ec39dc
(cd "$root/base" && go build -o "$root/old" ./cmd/storgod)
CGO_ENABLED=0 go build -o "$root/new" ./cmd/storgod
STORGO_BASELINE_BIN="$root/old" STORGO_CANDIDATE_BIN="$root/new" \
  go test -count=1 -v ./cmd/storgod -run '^Test(Binary|Pull)Compatibility$' -skip '^TestPullCompatibility$/^published$'
STORGO_PEER_BIN="$root/old" go test -count=1 -v ./cmd/storgod -run '^TestPeerIDCompatibility$'
(cd "$root/base" && STORGO_PEER_BIN="$root/new" \
  go test -count=1 -v ./cmd/storgod -run '^TestPeerIDCompatibility$')
git worktree remove "$root/base"
```

The historical baseline predates catalog publishing. The command excludes
only the new published-catalog cases. When comparing two versions that
support publication, omit the `-skip` flag to exercise pulls in both directions.

Inspect all eight [transfer cases](../../cmd/storgod/compatibility_test.go)
and both [identity directions](../../cmd/storgod/peerid_compatibility_test.go)
for skips. Additionally, point a new puller at the old binary and at a new
publisher with publication disabled. Both must report unavailable with
zero downloads. Confirm manual push, fetch and explicit reconciliation
still work in both configurations.

## Rollback

Stop the puller, remove both pull settings and restart. Disable publishing
separately on A. Confirm no catalog requests and no selection routes.
Preserve the catalog, identity file and object directories. For a binary
rollback stop the new process first, remove new flags and environment
settings, then start the baseline against the same data directory. Verify
identity, old and newly received objects, manual transfer and restart.
Never reconstruct lost selections by publishing every local object.
