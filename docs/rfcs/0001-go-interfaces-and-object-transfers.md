# RFC 0001 — Go interfaces and ownership of object transfers

| Field | Value |
| --- | --- |
| Status | Implemented in PRs #24–#28. The design below describes the original proposal against `200bac7`. |
| Delivery | [Implementation Plan 0001](../plans/0001-verified-object-transfers.md) · [Validation](../benchmarks/0001-verified-object-transfers.md) |
| Technical specification | [Tech Spec 0001 — Verified object transfers](../tech-specs/0001-verified-object-transfers.md) |
| Date | 2026-12-20 |
| Code reviewed | [200bac7](https://github.com/rafaelmgr12/storgo/tree/200bac7) |
| Scope | The `storgod` data path, before automatic replication |
| Related documents | [Roadmap](../ROADMAP.md) · [Assessment brief](../technical-assessment.md) · [Storage](../v0.1.md) · [Peer protocol](../v0.2.md) |

## Decision requested

Give the object store responsibility for opening verified content with a known
length and for validating incoming content before publication. Give the peer
transfer code a private, two-method Go interface for those operations. Keep
node construction, local reads and HTTP wiring concrete.

The practical test is simple. A peer must be able to send a verified object
from a reader that has no filesystem methods. A receiver must reject a short
or mismatched stream without publishing **any** new object, even under the
digest of the bytes it actually received.

The [delivery record](../ROADMAP.md#verified-transfers--merged-during-v04)
tracks the implementation and #30 follow-up. See the [v0.4 checklist](../ROADMAP.md#v04-completion-checks)
for the restart and replication outcome tests.

## Why this decision matters

A sender needs the byte count before it writes a control frame. Today
[`ObjectStore.Get`](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/store/object_store.go#L158) promises an
`io.ReadCloser`. Both callers in the peer protocol reach through that contract.

| Call site | Observed behavior | Consequence |
| --- | --- | --- |
| [Serving a peer read](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L182) | Calls `Verify`, reopens the path with `Get`, checks `r.(*os.File)`, then calls `Stat`. | A valid non-file reader would fail before the response body. |
| [Pushing a replica](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L251) | Repeats the sequence with an unchecked type assertion. | A non-file reader would panic. The current store returns a file, so this is a latent dependency. |
| [Receiving a push or a fetch](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L152) | Stages bytes in `.incoming-*`, hashes, rewinds and calls [`Put`](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/store/object_store.go#L41), which stages and hashes again. | Networking owns temporary-file cleanup and duplicates storage work. |
| [Serving an HTTP read](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/httpapi/handler.go#L69) | Streams `Get` directly. | Changing every read to verify first would add a full read to this path. |

A separate `Size(id)` method would remove the assertion but leave three
independent lookups. If a path is replaced between verification and opening,
the stream could differ from the verified file. Storgo's own publication
scheme avoids replacing objects. External modification is a risk inferred
from the code, not a failure observed in the test run.

The receiving side has a less obvious constraint. Suppose a peer promises
the ID of `abc` and sends `xyz`. Calling ordinary `Put` and checking its result
afterwards would publish `xyz` under its own valid ID. Returning an error
would leave that unintended object behind. Deleting it could destroy an
existing copy used by another caller. Validation must precede publication.

## Scope and boundaries

The [original design brief](../technical-assessment.md#software-design) asks
for small APIs, information hiding and incremental change. The review found
three named interfaces declared in production code. All three belong to the
experimental transport. The active path already uses `io.Reader`, `io.Writer`,
`io.ReadCloser`, `net.Conn`, `net.Listener`, `context.Context` and `http.Handler`.
The number of declarations is a poor measure of how well responsibilities
are separated.

### Proposed dependency direction

```text
cmd/storgod
    └── httpapi.NewHandler(*node.Node) + Observe
          └── node.Node
                ├── local Put / Get ──────────────► *store.ObjectStore
                ├── identity, readiness, listener and shutdown
                └── peer operations
                      ├── control messages ───────► p2p.ReadFrame / WriteFrame
                      └── object transfers ───────► transferStore
                                                        ▲
                                      *store.ObjectStore implements it
```

Use the same store instance for local and peer operations. Keep
[`node.New(root, addr)`](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L39) as the production
constructor. Pass the store to package-private transfer helpers at the
point of use. This avoids two configurable fields that could accidentally
refer to different roots. Tests can call those helpers with a small fake
and a buffer or `net.Pipe`.

### D1. Define the contract at the consumer

The following Go declaration illustrates the proposed semantics in
`internal/node`. The methods do not exist in the reviewed revision.

```go
type transferStore interface {
    OpenVerified(id string) (body io.ReadCloser, size int64, err error)
    PutVerified(id string, size int64, src io.Reader) error
}
```

The concrete implementation belongs to `internal/store`. Go's implicit
interface satisfaction keeps the store independent of the node package.
Keep `NewObjectStore` returning `*ObjectStore`. The existing local `Put`,
`Get`, `Verify` and offline `Cleanup` remain available with their current
semantics. A transfer helper has no reason to invoke cleanup or access paths.

| Operation | Required behavior |
| --- | --- |
| `OpenVerified` succeeds | Return a non-nil reader positioned at byte zero and the exact nonnegative size of the verified content. The caller closes it on every exit, including header, dial and copy failures. |
| `OpenVerified` fails | Release any acquired resources. Return no usable reader. Preserve invalid ID, missing object and integrity classifications. Send no object bytes. |
| `PutVerified` succeeds | Consume exactly the declared byte count. Validate length and digest before atomic publication. An existing valid copy is a success. The caller retains ownership of the source. |
| `PutVerified` fails | Reject invalid IDs, negative lengths, short reads and digest mismatches. Preserve existing objects. A failure after publication can leave a complete object visible. Never acknowledge a failed operation. |

For the filesystem implementation, verify and rewind the same open file
and derive its size from that handle. A single handle avoids reopening a
changed path. It cannot prevent an external writer from modifying the file
in place. The receiving node must still verify the bytes it receives.

Share the existing publication logic between local and peer writes. A peer
write can hash into one private temporary file and validate before linking.
Consume exactly the declared length, including zero. Waiting for EOF would
deadlock a sender waiting for acknowledgement. A limited reader alone cannot
distinguish a short stream from a complete one. Check the actual count.

Preserve hard-link publication, directory sync, duplicate verification,
cleanup error reporting and concurrent writer behavior. Keep the existing
restriction on running `Cleanup` during writes. Do not sweep abandoned
`.incoming-*` files from older versions as part of this refactor.

### D2. Keep protocol and lifecycle decisions in the node

- The node checks peer size limits before receiving bytes or advertising an
  outbound body. Keep size policy out of the general-purpose local store.
- Both outbound paths use the same verified-open contract. The peer client
  still requires a matching `ok` and object ID. A missing acknowledgement
  leaves the remote outcome uncertain. Retrying the same ID remains safe.
- The handler for inbound `put` and the client for `fetch` use the same
  verified-write contract. A fetch must match the requested ID against the
  response header before accepting the body.
- Keep control framing on `io.Reader` and `io.Writer`. Use `net.Conn` where
  deadlines or closure matter. Each operation owns its connection. Preserve
  [context cancellation](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L212) and the distinction
  between closing inbound connections and cancelling outbound work.
- Keep [reconciliation](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/reconcile.go#L11) sequential and
  explicit. Try each distinct address once, continue after peer errors and
  preserve joined failures when the context ends. A future scheduler can
  consume a single replication operation once it has concrete requirements.

### D3. Leave other boundaries concrete until a use case justifies them

| Boundary | Decision and reason to revisit |
| --- | --- |
| HTTP → node | Keep `NewHandler(*node.Node)`. The handler reads the `ID` field and uses readiness, object and peer operations. A blanket interface would mirror most of the node and still need an identity accessor. Extract a smaller route dependency if a specific error path proves hard to exercise. |
| HTTP middleware | Keep [`Observe(http.Handler, *slog.Logger)`](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/httpapi/observability.go#L39) composable. HTTP status counts cannot describe individual outcomes of a multi-peer request. Address that separately in v0.4. |
| TCP dialing | Retain the private dial helper. If a deterministic dial failure requires substitution, consider a function argument before adding a transport hierarchy. |
| Storage internals | Keep OS calls inside the store. A fake transfer store can test a peer's reaction to failure. Only a real store test can establish publication and cleanup behavior under a failed write. |
| Identity, logging and configuration | Keep concrete functions and standard library types. No second behavior is required here. |

Avoid a shared interfaces package, global test hooks, generated mocks and
new runtime dependencies. Keep errors recognizable with `errors.Is` and
`errors.As` across wrapping. In particular, preserving `*http.MaxBytesError`
keeps oversized HTTP uploads distinguishable from storage failures.

## Compatibility and alternatives

The refactor must preserve the [CLI and HTTP contract](../v0.3.md), node
identity, SHA-256 IDs, object layout, existing data and the [observability
contract](../v0.4-observability.md). Keep the current TCP protocol, one
request per connection, version 1 control frames, 1 MiB control limit,
64 MiB peer and HTTP upload limits, 30-second peer operation timeout and
32 inbound slots per node. The HTTP reconciliation limit of 32 addresses
is a separate constraint. Local `ObjectStore.Put` has no such HTTP limit.

No migration or dual writing is necessary. Old and new nodes must exchange
objects in both directions. Rolling back should require only the previous
binary and a normal restart with the same data directory. Retain the
trusted-network deployment assumption. This work adds no authentication,
discovery, background repair, new storage backend or chunk format.

| Alternative | Benefit | Cost and disposition |
| --- | --- | --- |
| Add verified methods and keep all callers concrete | Least indirection. | Viable fallback if transfer helpers have no useful independent tests. The proposed interface earns its place by testing non-file readers and controlled failures. |
| Add `Stat` or expose `*os.File` | Small change to sender code. | Couples transfers to filesystem operations or separate lookups. Leaves inbound staging in the node. |
| Wrap all of `Node` and `ObjectStore` in interfaces | Easy to substitute whole components. | Broad contracts couple unrelated operations and obscure resource ownership. |
| Reuse the original `p2p.Transport` | Reuses existing declarations. | Its RPC channel and stream lifecycle differ from the current framed request/response model. Adapting both protocols would expand the change and risk compatibility. |

The main cost of the proposal is a second write mode in the store. Local
writes discover the ID, while peer writes require a known ID and length.
Keep one publication implementation and distinguish those preconditions
explicitly. Verification still reads outbound data before transmission.
Removing one inbound staging pass is a performance hypothesis until measured.

## Evidence required for acceptance

These are review criteria for a future change. The baseline below only
covers the existing implementation.

| Scenario | Observable result |
| --- | --- |
| Non-file reader | Both peer send paths work with a verified `io.NopCloser(bytes.NewReader(data))`. A tracking reader records one close on success and on injected errors. No peer code asserts `*os.File`. |
| Invalid stream | For a fresh store, truncate a transfer and send a wrong digest. Neither the advertised ID nor the actual payload ID becomes visible. Check the temporary directory after failure. Repeat with a pre-existing valid payload and ensure it survives. |
| Boundary sizes | Zero bytes and exactly 64 MiB round-trip. A peer declaration one byte over the limit is rejected before consuming the body. A negative size fails. An oversized HTTP upload still returns 413. |
| Publication failure | Inject a real write failure before linking. No partial object or success acknowledgement appears. After a simulated post-link failure allow only a complete, verifiable object if present. Retry without overwriting a corrupt destination. |
| Concurrent publication | Concurrent local and peer writes of identical bytes converge on one valid object. Readers see either absence or the complete object. |
| Lifecycle | Cancel a blocked transfer and close a node with an active inbound connection. Operations finish within the test deadline and release their resources. Preserve partial reconciliation success and duplicate suppression. |
| Compatibility | Exercise push and fetch between the baseline and proposed binaries in both directions. Reopen the same data directory with the baseline binary and verify identity and acknowledged objects. Existing HTTP 400, 404, 413, 500, 502 and 503 mappings remain intact. |
| Performance | Compare the [existing benchmarks](../commands.md#build-and-test) on the same host and Go version with identical payloads and repetitions. Report throughput and allocations. Separate first publication from repeated transfers to a populated peer. Investigate regressions before acceptance. |

Keep real temporary-directory and loopback integration tests alongside
isolated tests. Require the existing build, vet, normal and race suites to
pass. Review differences on both [CI platforms](../../.github/workflows/go-build-test.yml).
A passing race run only covers executed paths.

## Repository review and baseline

Reviewed all 31 tracked Go files, including 12 test files, across nine
packages at the revision above. The two commands use different runtime paths
despite sharing the `store` and `p2p` packages.

| Area | Source evidence and scope |
| --- | --- |
| Active entry point | [`cmd/storgod`](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/cmd/storgod/main.go#L48) wires flags, environment, node, HTTP middleware and shutdown. [CLI tests](../../cmd/storgod/main_test.go) use a real HTTP server. [Docker](../../Dockerfile) builds this command. |
| HTTP | [Handlers](../../internal/httpapi/handler.go) translate store errors and forward request contexts. [Endpoint tests](../../internal/httpapi/handler_test.go) start two nodes. [Observability tests](../../internal/httpapi/observability_test.go) check route labels and readiness. |
| Node | [Identity](../../internal/identity/identity.go), [control messages](../../internal/node/peer/protocol.go), [connections](../../internal/node/node.go) and explicit reconciliation are distinct concerns. [Transfer tests](../../internal/node/transfer_test.go), [cancellation tests](../../internal/node/hello_test.go) and [node tests](../../internal/node/node_test.go) cover truncation, a wrong hash, cancellation and graceful restart. The wrong-hash test checks only the advertised ID. |
| Store | [Object tests](../../internal/store/object_store_test.go) exercise concurrent publication, reader and directory failures, cleanup and corruption. The legacy [`Store`](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/internal/legacy/store/store.go) addresses keys and exposes an `io.Reader` through `Read`, hiding close ownership. It has different semantics from `ObjectStore`. |
| Shared P2P package | Active nodes call [frame functions](../../pkg/p2p/frame.go). [Fragmentation tests](../../pkg/p2p/frame_test.go) already demonstrate the value of standard I/O interfaces. [`Peer`, `Transport`](../../pkg/p2p/transport.go) and [`Decoder`](../../pkg/p2p/encoding.go) support the experimental [TCP transport](../../pkg/p2p/tcp_transport.go). |
| Experimental command | [`cmd/storgo`](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/cmd/storgo/main.go) wires [Viper configuration](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/config/config.go), [`FileServer`](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/internal/server/server.go) and [stream helpers](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/internal/cryptoutil/cripto.go). The [Makefile](../../Makefile) retains this path under `make run`. Keep its CLI and data separate. |

### Separate maintenance findings

These observations come from code inspection. They warrant independent
follow-up and do not expand this RFC's implementation scope.

- [Legacy writes](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/store/store.go#L114) open files without
  closing them in `WriteDecrypt` and `writeStream`. [Legacy deletion](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/store/store.go#L98)
  removes the first path directory recursively, potentially affecting keys
  that share it. Use isolated fixtures for any future regression tests.
- [Peer registration](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/server/server.go#L218) holds a lock while
  [broadcast](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/server/server.go#L55) iterates the same map without
  that lock. Concurrent use deserves a targeted test. The current suite has
  no direct server tests.
- [Legacy configuration](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/config/config.go) expects `port` while
  [the sample](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/config.yaml) uses `ports`. The example values match the
  defaults. This can hide the mismatch during manual testing.
- [The legacy TCP test](../../pkg/p2p/tcp_transport_test.go) binds a fixed
  port and omits listener cleanup. At the reviewed revision, the [legacy store test](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/internal/legacy/store/store_test.go)
  cleared the default relative root. Prefer ephemeral listeners and
  `t.TempDir()` when revisiting those tests.

### Verification performed

On 2026-12-20, a clean temporary export of `200bac7` passed the following
commands on macOS arm64 with Go 1.27.1. The [module](../../go.mod) declares
Go 1.21.5 and CI selects Go 1.26. This local run does not establish results
for those other toolchains or Linux.

```sh
go vet ./...
go build ./...
go test -count=1 -cover ./...
go test -count=1 -race ./...
```

| Package | Statement coverage |
| --- | ---: |
| `internal/store` | 82.9% |
| `internal/httpapi` | 75.2% |
| `internal/node` | 74.1% |
| `internal/cryptoutil` | 70.0% |
| `cmd/storgod` | 41.1% |
| `pkg/p2p` | 35.5% |
| `cmd/storgo`, `config`, `internal/server` | 0.0% each |

Coverage is package-wide. The store and P2P figures combine the two code
paths. No proposed interface, mixed-version test or performance gain has
been validated by these baseline results.

## Review questions and next documents

1. Should verified peer reads and writes belong to the store while local
   reads keep their current cost and verification behavior?
2. Does the two-method contract justify its cost through the non-file reader
   and failure tests, or should the helpers initially take a concrete store?
3. Can the HTTP boundary and legacy fixes remain separate from this change?

The [technical specification](../tech-specs/0001-verified-object-transfers.md)
records the original contracts. The [implementation plan](../plans/0001-verified-object-transfers.md)
links each phase to the checks and measurements.
