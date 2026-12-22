# Implementation Plan 0002 — Go peer messaging

[Decision record](../rfcs/0002-peer-messaging.md) ·
[Technical specification](../tech-specs/0002-peer-messaging.md) ·
[Investigation](../rfcs/0002-p2p-evidence.md)

**Goal.** Let a Go program exchange messages using `p2p.Listen` and
`p2p.Call`, with Storgo as the first application to reuse the connection
code. Start from [`57aa29a`](https://github.com/rafaelmgr12/storgo/tree/57aa29a933322264a1ee4b93704b5c23fe4536a9).
The [adoption review](../rfcs/0002-peer-messaging.md#adoption-review) retains the API as experimental.

## Step 1 results

[F1](../../pkg/p2p/frame_test.go) and [H1](../../internal/node/hello_test.go)
passed on unchanged production code from `57aa29a`.

On 2026-12-22, five one-second runs of `BenchmarkPeerID` on Linux amd64
(Go 1.26.12, AMD EPYC 9V74, `-cpu=2`) measured one fresh loopback connection
per call. Both nodes ran in the benchmark process. The timed section
includes dialing, the JSON exchange and ID comparison. It excludes node
setup. Allocations include both sides of the exchange.

| Measure | Five samples in run order | Median |
| --- | --- | --- |
| ns/op | 103636, 109339, 106104, 120262, 112062 | 109339 |
| B/op | 3362, 3359, 3359, 3359, 3359 | 3359 |
| allocs/op | 62, 62, 62, 62, 62 | 62 |

Use these as a local reference. Rerun both revisions together for B1.

## Step 2 results

[Outbound TCP](../../internal/peerconn/outbound.go) now owns dialing,
deadlines, cancellation and cleanup. The node supplies a synchronous
protocol callback. [C1 and C2](../../internal/peerconn/outbound_test.go)
passed 100 runs under the race detector. The node tests also passed with
verified readers, cancellation during acknowledgement and a lost reply.

Against the phase 1 baseline (`02e034f`), both directions of `PeerID`
returned the listening node's ID. All eight binary compatibility and
rollback cases passed. Five local runs per revision with the step 1
benchmark settings gave the following results on Linux amd64.

| Revision | Median ns/op (range) | Median B/op (range) | allocs/op |
| --- | --- | --- | --- |
| Before extraction | 103859 (101068–108386) | 3359 (3359–3362) | 62 |
| After extraction | 103695 (100155–107696) | 3336 (3335–3337) | 61 |

The timing ranges overlap. Repeat B1 after the public API integration.

## Step 3 results

The [listener](../../internal/peerconn/listener.go) now owns inbound TCP.
The [admission](../../internal/peerconn/admission_test.go) and
[shutdown](../../internal/peerconn/shutdown_test.go) tests passed 100 runs
under the race detector. L1 and L2 also cover a failed deadline setup and
an accepted connection returned after shutdown. In a separate loopback
check against `storgod`, the 33rd connection received EOF. A hello succeeded
after one slot was released. Shutdown closed all 31 remaining sockets.

The [node tests](../../internal/node/lifecycle_test.go) verify that a
malformed frame leaves the listener usable, a missing directory fails
readiness and an interrupted push leaves no staged object. Against the
step 2 baseline (`88ba472`), both directions of `PeerID` returned the
expected ID and all eight transfer and rollback cases passed.

Five runs per revision with the step 1 settings on Linux amd64 gave these
loopback results.

| Revision | Median ns/op (range) | Median B/op (range) | allocs/op |
| --- | --- | --- | --- |
| Before inbound extraction | 100112 (93877–101022) | 3335 (3335–3338) | 61 |
| After inbound extraction | 98753 (93028–106121) | 4223 (4223–4224) | 73 |

Timing ranges overlap. Each exchange allocated 888 more bytes at the
median. Comparing allocation profiles over 5,000 calls per revision traced
the increase to per-connection deadlines, cancellation callbacks and
single-close protection. Keep these guarantees and recheck the cost in B1.

## Step 4 results

[`p2p.Call`](../../pkg/p2p/call.go) now exchanges one pair of v1 frames
over `peerconn.Exchange`. Its only dependency outside the standard library
is `internal/peerconn`. The [M1 tests](../../pkg/p2p/call_test.go) cover
binary, empty and maximum messages, invalid and truncated replies,
pre-dial validation, cancellation and an earlier caller deadline.
The scripted peer keeps the connection open after complete replies to
check that the caller finishes without waiting for EOF.

The [hello example](../../examples/peer-hello/main.go) returned the expected
ID against the step 3 baseline (`b9d2f28`) and the candidate daemon, both
from this checkout and from an independent Go module with a local replace.
All eight binary compatibility and rollback cases passed.

## Step 5 results

The [public listener](../../pkg/p2p/listener.go) uses the existing TCP
owner and v1 frame codec. M2 passed 100 runs under the race detector.
The [binding and echo tests](../../pkg/p2p/listener_test.go) cover nil
handlers, occupied ports and empty through maximum messages. The
[wire and shutdown tests](../../pkg/p2p/listener_lifecycle_test.go) check
independent calls, cancellation and silent closure on malformed requests,
oversized replies and private handler errors.

For E1, the [two-way echo](../../pkg/p2p/example_test.go) passed in a
separate Go module. Two independent processes built with `-race` also
exchanged their loopback addresses and verified a reply in each direction.
Both used only the public package and the Go standard library. All eight
binary compatibility and rollback cases passed against `5e3c193`.

To repeat the external example from the repository root, run the following
in a shell with Go installed.

```sh
repo=$(pwd)
work=$(mktemp -d)
cp pkg/p2p/example_test.go "$work/"
(
  cd "$work" || exit 1
  go mod init example.com/echo
  go mod edit -require github.com/rafaelmgr12/storgo@v0.0.0 \
    -replace "github.com/rafaelmgr12/storgo=$repo"
  go test -race -count=1 -v .
)
```

## Step 6 results

[Node.PeerID](../../internal/node/protocol.go) sends the JSON hello through
`p2p.Call` and validates the reply with the same JSON decoder used for
streaming operations. The existing node port still handles inbound hello,
push and fetch. The [v1 tests](../../internal/node/hello_test.go) and
[public listener checks](../../internal/node/hello_integration_test.go)
passed 100 runs under the race detector before and after migration.
They cover sender IDs, invalid replies, lost replies and replication counts.

- **H2** passed against both the original baseline (`57aa29a`) and step 5
  (`c077259`). In each direction the caller returned the listening daemon's
  ID, checked against its persisted identity.
- **R1** passed all eight transfer and rollback cases against each revision.
  The 64 MiB push and fetch, recovery after SIGKILL and partial replication
  counters also passed under the race detector.

Five one-second runs per revision on the same Linux amd64 host used the
unchanged step 1 benchmark (Go 1.26.12, AMD EPYC 9V74, `-cpu=2`).

| Revision | Median ns/op (range) | Median B/op (range) | allocs/op |
| --- | --- | --- | --- |
| Step 1 (`02e034f`) | 204520 (161180–217804) | 3359 (3359–3364) | 62 |
| Step 5 (`c077259`) | 197196 (135651–205306) | 4223 (4223–4225) | 73 |
| Step 6 | 198734 (173090–223101) | 4223 (4223–4227) | 73 |

Timing ranges overlap. Switching the caller to `p2p.Call` left median
bytes and allocations unchanged from step 5. The increase over step 1
was already present after [inbound extraction](#step-3-results).

## Step 7 results

The [RFC decision](../rfcs/0002-peer-messaging.md#adoption-review) retains
the current API as experimental. The engineering checks below used the
merged step 6 implementation (`d0aac13`). The runnable example and package
overview were added during this review.

| Check | Evidence |
| --- | --- |
| External use (E1) | In a separate Go module with a local replace, the [single-call example](../../examples/peer-echo/main.go) printed `hello` and then `echo: hello` after changing the handler. The [two-way example](../../pkg/p2p/example_test.go) passed under the race detector. |
| Compatibility (H2, R1) | Both directions of `PeerID` and all eight binary transfer and rollback cases passed against each of `57aa29a` and `c077259`. The race suite passed, including the 64 MiB boundary, abrupt restart and mixed replication outcomes. |
| Cost (B1) | [Results and raw samples](../benchmarks/0002-peer-messaging.md) compare steps 1, 5 and 6. Per exchange, step 6 allocated 864 more bytes and 11 more objects than step 1. Median loopback time increased by about 12% in both series. |
| First use (E2) | Pending. No independent developer has run the exercise. Elapsed time, interventions and points of confusion are unknown. |

### Independent first-use check

The original package overview listed the public API alongside the legacy
transport without identifying a starting point. Running `ExampleListen`
reported a pass but hid the replies. The [package overview](../../pkg/p2p/doc.go)
now points to a command that prints the reply. The automated check above
only verifies the examples.

Give a Go developer unfamiliar with the package a clean checkout with Go
installed. Start the clock when they receive the following task.

> Using only `go doc ./pkg/p2p` and the example it identifies, run the echo.
> Change the handler so the reply includes a prefix of your choice. Run it
> again and show the original and modified replies.

Record the revision, Go version, elapsed time through the second reply,
any help given and any confusing steps. If unfinished, record where the
participant stopped. The target is completion within ten minutes without
help. Add the observation here before reconsidering adoption status.

## Delivery order

Each row is a separate review unit. Build on the preceding row. Keep the
tests with the behavior they protect and run `make check` on each branch.

| Step | Change | Evidence required before proceeding |
| --- | --- | --- |
| 1. Characterize v1 | Add tests and a loopback `PeerID` benchmark against unchanged production code. | F1 and H1. Retain the binary and five measurements for comparison. |
| 2. Outbound TCP | Extract dialing, deadline setup, cancellation and single close into `internal/peerconn`. Adapt node transfers while keeping the dial function injectable. | C1 and C2. Existing verified reader and lost acknowledgement tests pass. |
| 3. Inbound TCP | Extract bounded acceptance, per-connection context, shutdown and completion reporting. Delegate node listener ownership to the shared package. | L1 and L2. Keep readiness and inbound staging cleanup checks. Move assertions about private slot and connection counts into the new owner. |
| 4. Message calls | Add `p2p.Call` on top of the outbound callback and existing frame codec. | M1 against a scripted peer. No node or store imports. |
| 5. Message listener | Add `Handler`, `Listen`, `Addr`, `Close` and `Wait`. Publish a runnable echo example in package `p2p_test`. | M2 and E1. No new runtime dependencies. |
| 6. First consumer | Route `Node.PeerID` through `p2p.Call`. Keep inbound JSON dispatch and streaming object operations on the existing node port. | H1, H2 and R1. Remove duplicate hello connection management. |
| 7. Adoption review | Publish the example, measured results and any incompatibilities. Decide whether to retain or revise the API. | E2 and B1. Document what was actually observed and any checks still pending. |

### Test matrix

Use loopback addresses with port zero. Synchronize using accepted connections,
channels and context cancellation. Use timeouts to bound failures and avoid
sleep-based ordering. Retain the legacy command build.

| ID | Scenario and expected result |
| --- | --- |
| F1 | Pin v1 header bytes for zero and exactly 1 MiB. Reject 1 MiB + 1. Retain [fragmentation, adjacent frames and truncation tests](../../pkg/p2p/frame_test.go). |
| H1 | Bind a real node on `127.0.0.1:0`, send a v1 hello without an ID and verify the bound address, reply ID and connection close. Check outbound `PeerID` includes the sender ID and rejects wrong types and missing IDs. |
| C1 | Cancel while dialing, writing and reading. Use a controlled dialer and `net.Pipe`. Confirm blocked operations return, errors remain identifiable and the connection closes once, including when release races cancellation. |
| C2 | Capture deadlines after a delayed dial. Verify a shared absolute budget for messages and separate budgets for object I/O. An earlier parent deadline always wins. Simulate deadline setup failure and check cleanup. |
| L1 | Hold 32 accepted connections, reject the next without invoking a handler, release one and demonstrate a new admission. A malformed frame affects only its connection. |
| L2 | Trigger concurrent close and wait during active work. Check context cancellation, socket release, worker exit and the final result. Inject an accept error and confirm that wait reports it and readiness fails. |
| M1 | Exercise binary, empty and maximum replies, malformed headers, truncation, oversized requests before dialing, earlier deadlines and a canceled caller. Check errors with `errors.Is`. |
| M2 | Check synchronous bind failure, nil handler rejection, independent concurrent requests, oversized replies and handler errors. Private error text must never cross the wire. |
| E1 | Run an independent module with a local `replace` as in the [investigation](../rfcs/0002-p2p-evidence.md#reproduce-the-checks). Start two listeners and call both ways using only the public package, with no HTTP, storage or explicit dispatch loops. |
| H2 | Run a baseline Go caller against a candidate node and a candidate caller against a baseline node. Compare each returned ID with the listening node's ID. Build each caller inside its own source tree because `internal/node` is private. |
| R1 | Pass all eight binary transfer and rollback cases, [SIGKILL recovery](../../internal/node/restart_test.go), [partial reconciliation metrics](../../internal/httpapi/observability_test.go) and the 64 MiB transfer boundary. |
| E2 | Ask a Go developer unfamiliar with the library to run echo and change the reply using package docs alone. Target ten minutes. Record elapsed time, interventions and confusing steps. |
| B1 | Compare the same loopback benchmark at step 1 and step 6 on the same host. Report ranges and medians for ns/op, B/op and allocs/op. Investigate regressions before expanding scope. |

## Reproduction

Run from the integrated checkout in one shell. Set `base` to `c077259`
to repeat the [transfer and rollback matrix](../../cmd/storgod/compatibility_test.go)
and mixed-version hello checks against step 5. The archived trees have no
Git metadata, so disable VCS stamping when building inside them.

```sh
set -e
work=$(mktemp -d)
base=57aa29a
mkdir "$work/base"
git archive "$base" | tar -x -C "$work/base"
(cd "$work/base" && go build -buildvcs=false -o "$work/baseline" ./cmd/storgod)
make check
go build -o "$work/candidate" ./cmd/storgod
STORGO_BASELINE_BIN="$work/baseline" STORGO_CANDIDATE_BIN="$work/candidate" \
  go test ./cmd/storgod -run '^TestBinaryCompatibility$' -count=1 -v
```

For [H2](../../cmd/storgod/peerid_compatibility_test.go), copy only the
test into the temporary baseline tree. Each test compiles the caller
against its local `internal/node` and starts the opposite daemon.

```sh
cp cmd/storgod/peerid_compatibility_test.go "$work/base/cmd/storgod/"
STORGO_PEER_BIN="$work/baseline" go test -race ./cmd/storgod \
  -run '^TestPeerIDCompatibility$' -count=1 -v
(cd "$work/base" && STORGO_PEER_BIN="$work/candidate" go test -buildvcs=false -race \
  ./cmd/storgod -run '^TestPeerIDCompatibility$' -count=1 -v)
```

For B1, use step 1 for the earliest measurement because the original
baseline predates `BenchmarkPeerID`. Run all three on the same host.

```sh
go version
go env GOOS GOARCH
for rev in 02e034f c077259 HEAD; do
  mkdir "$work/$rev"
  git archive "$rev" | tar -x -C "$work/$rev"
  (cd "$work/$rev" && go test -buildvcs=false ./internal/node -run '^$' \
    -bench '^BenchmarkPeerID$' -benchmem -benchtime=1s -count=5 -cpu=2) \
    > "$work/$rev.txt"
done
```

## Rollback and decision

On a compatibility failure, stop promotion and isolate the first failing
step. Revert dependent changes in reverse order, starting with the Storgo
integration. Keep the characterization suite. To roll back a running node,
stop the candidate, start the baseline on the same directory and compare
its ID and acknowledged bytes. Never run both against one root.

Retain the public API only if external consumers can use it independently
and Storgo shares its TCP lifecycle. Otherwise revise the experiment before
adding server automation. No disk migration, discovery, authentication
scheme or new transport is part of this plan.
