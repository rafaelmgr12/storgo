# Tech Spec 0001 — Verified object transfers

| Field | Value |
| --- | --- |
| Status | Implemented in PRs #24–#28. The original private helper signatures below predate [#30](https://github.com/rafaelmgr12/storgo/pull/30). |
| Delivery | [Implementation Plan 0001](../plans/0001-verified-object-transfers.md) · [Validation](../benchmarks/0001-verified-object-transfers.md) |
| Parent | [RFC 0001 — Go interfaces and ownership of object transfers](../rfcs/0001-go-interfaces-and-object-transfers.md) |
| Baseline | [200bac7](https://github.com/rafaelmgr12/storgo/tree/200bac7) |
| Affected packages | `internal/store` and `internal/node` |
| Compatibility | Existing object layout, peer protocol v1, CLI and HTTP API |

## 1. Behavior to preserve

A successful push means the sender received a matching acknowledgement
after the destination accepted the complete object. A successful fetch means
the local store accepted the object requested by the caller. A failed
operation can leave a **complete** copy behind if publication preceded the
failure. No reader may observe a partially published object.

The baseline [receive path](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L152) stages a file
in the node root and then copies it into a second temporary file in the
store. The [send path](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L182) and
[replication path](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L251) verify and reopen the
object, then require a concrete file to obtain its size. The proposed design
uses one staging file for incoming bytes and one verified open handle for
outgoing bytes.

The [current transfer guide](../v0.2.md#transfer-ownership) describes the private
transfer type introduced after this specification. Automatic replication, authentication,
chunking, alternate backends and legacy data migration remain out of scope.

## 2. Package boundaries and Go contracts

The original design below placed this interface in `internal/node`. Its
current implementation is [peer.Store](../../internal/node/peer/transfer.go).
The compile-time check belongs in the consuming package.

```go
type transferStore interface {
	OpenVerified(id string) (body io.ReadCloser, size int64, err error)
	PutVerified(id string, size int64, src io.Reader) error
}

var _ transferStore = (*store.ObjectStore)(nil)
```

Add the two methods to `*store.ObjectStore`. Keep [`Node.store`](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L25)
concrete and pass that same instance into the transfer helpers. No second
store field, exported injection constructor or reverse import is needed.

The following signatures define the private helper boundaries. Bodies are
omitted. The dial function lets tests force a failure after a successful open
without replacing a package global.

```go
type dialPeer func(context.Context, string) (net.Conn, error)

func openTransfer(s transferStore, id string) (io.ReadCloser, int64, error)
func sendObject(w io.Writer, s transferStore, nodeID, id string) error
func receiveObject(r io.Reader, s transferStore, m message) error
func replicate(ctx context.Context, s transferStore, dial dialPeer, addr, nodeID, id string) error
```

| Existing caller | Proposed delegation | Resource owner |
| --- | --- | --- |
| `Node.serve`, request `get` | `sendObject(c, n.store, n.ID, m.ID)` | The accept loop owns the connection. The helper owns the reader. |
| `Node.serve`, request `put` | `receiveObject(c, n.store, m)` | The handler writes the final control response. The store borrows the stream. |
| `Node.Replicate` | `replicate(ctx, n.store, dial, addr, n.ID, id)` | The helper owns the verified reader and outbound connection. |
| `Node.Fetch` | Check response type and requested ID, then call `receiveObject(c, n.store, m)`. | The fetch caller owns the outbound connection and cancellation callback. |

Both send helpers call `openTransfer`. It propagates store errors and rejects
sizes outside `[0, maxObjectSize]`, closing any successfully opened reader
before returning a size error. On success the caller immediately arranges
one close, including on dial, frame, body or acknowledgement failure.

Keep the current signatures of `node.New`, all exported node operations,
`store.NewObjectStore`, `Put`, `Get`, `Verify` and `Cleanup`. The HTTP handler
continues using ordinary `Get`. No verification pass is added to HTTP reads.

## 3. Store behavior

### 3.1 OpenVerified

1. Validate the ID with the existing lowercase, 64-hex-digit rule. Share a
   private file-opening helper with [`Get`](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/store/object_store.go#L158)
   so only the store handles `*os.File`. Preserve lookup error classification.
2. Obtain metadata from that open handle. Reject a non-regular object with
   `ErrIntegrity`. Stream its bytes through SHA-256, tracking the count.
   A read error takes precedence over a digest comparison.
3. Require the count to equal the handle's reported size and the digest to
   equal the requested ID. Rewind the **same handle** to byte zero. Return
   the handle as `io.ReadCloser`, the verified count and nil.
4. On failure close any acquired handle and return `nil, 0, err`. Preserve
   the primary failure when reporting cleanup errors.

A pathname replacement after opening must not redirect the transfer to
unverified bytes. A handle cannot prevent in-place changes by an external
writer. The receiver independently validates the incoming bytes. Do not
buffer the full object or promise a filesystem snapshot.

### 3.2 PutVerified and ordinary Put

Use one private publication routine. Its optional expectation contains the
expected ID and size. Absence selects ordinary `Put`. An expectation with
size zero selects a real empty object. An empty expected ID is invalid.

| Step | Ordinary `Put` | `PutVerified` |
| --- | --- | --- |
| Validate | No expected ID or size. | Check ID first, then reject negative size. Do neither I/O nor staging on invalid arguments. |
| Stage | Copy until EOF as today. | Copy exactly `size` bytes. Never read byte `size+1` or wait for peer EOF. |
| Identify | Derive the lowercase SHA-256 ID from staged bytes. | Require the staged count and digest to match the expectation before publication. |
| Publish | Return the derived ID on success. | Return nil only after the shared routine succeeds, including cleanup. |

The node enforces the 64 MiB transfer policy **before** invoking the store.
The local store does not acquire a protocol size limit. The node also
checks the expected response ID before passing a fetch body to the store.

Use one `.object-*` file under the store root and hash during the copy.
For a verified input, an exact-length copy such as `io.CopyN` must classify
a premature EOF as `io.ErrUnexpectedEOF`. Preserve other copy errors. For
zero bytes, hash the empty input without reading from the source. Bytes
beyond the declared body belong to the connection owner. Each connection
serves one request and closes afterwards.

Even when the destination already exists, consume and verify the incoming
body. Then follow the existing [publication procedure](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/store/object_store.go#L41).

```text
private temporary file
    ├── copy or validation failure → close and unlink temporary file
    └── validated → sync file → close → create directories → link
            ├── new link → complete object becomes visible
            ├── already exists → check regular file and verify existing bytes
            └── other link error → fail without replacing the destination
        successful link or verified duplicate → sync directories → unlink temporary file
```

Every exit attempts temporary cleanup. Do not remove the destination on
failure. Never use `Put` followed by an ID comparison as a substitute for
pre-publication validation. A mismatched body could otherwise appear under
its actual ID, or cleanup could delete another writer's valid object.

Preserve the [current offline cleanup restriction](../v0.1.md). Leave old
`.incoming-*` files untouched. An interrupted process can leave private
temporary files. This change adds no startup sweeper.

### 3.3 Error identity and precedence

Use `errors.Is` and `errors.As` for classification. Wrap operation context
with `%w`. Join independent cleanup failures with the original error using
`errors.Join`. A failed operation must never become successful during cleanup.

| Condition | Required outcome |
| --- | --- |
| Invalid ID or missing source | Preserve `store.ErrInvalidObjectID` or `store.ErrObjectNotFound`. |
| Negative size passed directly to the store | Proposed new sentinel `store.ErrInvalidObjectSize`. The node rejects negative or excessive frame sizes before the store call. |
| Short body or I/O failure | Return `io.ErrUnexpectedEOF` for premature EOF, otherwise retain the underlying read or write error. Skip digest comparison on copy failure. |
| Digest disagreement, inconsistent open size or corrupt duplicate | Return `store.ErrIntegrity`. Never overwrite the destination. |
| File sync, close before linking or link failure other than existence | Fail before publishing a new object. A concurrent writer may have published independently. |
| Directory sync or temporary cleanup failure after linking | Return an error even if the complete object is visible. Suppress the success acknowledgement. |
| Outbound reader or connection cleanup after a terminal result | Close resources. Preserve the transfer result, including an already received matching acknowledgement. |

Keep storage error types local to the process. Peer error text is diagnostic.
Callers must use the frame type and matching ID to decide success.

## 4. Protocol and failure handling

Preserve [version 1 framing](../../pkg/p2p/frame.go) and the existing
[JSON messages](../../internal/node/peer/protocol.go). A control frame contains
a version byte, a four-byte big-endian payload length and at most 1 MiB of
JSON. Raw body bytes follow the frame. A missing JSON `size` decodes to
zero under the existing `omitempty` convention. Empty objects still require
the correct ID. Do not add a second response after an object header.

### Push

```text
Source                                             Destination
openTransfer → dial
put(node_id, id, size) ──────────────────────────► validate size and ID
exactly size bytes ──────────────────────────────► PutVerified
                      ◄────────────────────────── ok(node_id, id) or error
require ok and the requested id
```

The sender must finish opening and checking the size before dialing. Copy
exactly the advertised bytes. If the sender cannot finish writing, close
the connection and report failure. The receiver never emits `ok` after a
failed write. If sending `ok` fails, retain the published copy. A sender
that sees EOF, timeout, an invalid frame or a different ID reports failure
and must allow a caller to retry the same object.

### Fetch

```text
Requester                                          Serving peer
get(node_id, id) ────────────────────────────────► openTransfer
                     ◄─────────────────────────── object(node_id, id, size)
check type, ID and size
                     ◄─────────────────────────── exactly size bytes
PutVerified → return local result
```

No final fetch acknowledgement is added. A partial write after the
`object` frame must terminate the connection. A second control frame here
would be interpreted as object bytes by an existing receiver.

| Failure point | Wire behavior | Local result |
| --- | --- | --- |
| Unreadable initial control frame | Close without a response. | No store call. |
| Unknown request type | Attempt one existing `error` response, then close. | No store call. |
| Peer `get` fails before beginning the object header | Attempt one `error` response, then close. | No body bytes sent. |
| Header write fails, even partially | Close without appending a second frame. | Return the write failure. |
| Peer `put` rejected before or during the body | Attempt one `error` response, then close. Unread bytes can cause a reset. | No success response. A client must tolerate an I/O error instead of a readable frame. |
| Fetch receives an unexpected type, ID or size | Close immediately. | Reject before staging. |
| Body transfer fails after a header | The sending side closes. A receiving push handler may report `error` if writable. | No success acknowledgement. Discard partial staging data. |
| Response lost after publication | End the connection without rollback. | The initiator cannot infer absence. A retry must verify any existing copy. |

### Lifecycle and external behavior

Keep [outbound dialing](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/node.go#L212) and existing
deadlines. Dialing observes the caller's context. Once connected, use the
earlier of the context deadline and the 30-second connection deadline.
Retain cancellation-driven connection closure and stop its callback on
return. Concurrent cancellation and deferred cleanup can both call
`net.Conn.Close`. Do not require a particular network error string. There
is no new guarantee that cancellation interrupts a local filesystem call.

The accept loop retains its 32-slot bound, connection tracking and shutdown
wait. Avoid holding the node mutex during store or transfer I/O. Keep
[`Reconcile`](../../internal/node/reconcile.go) sequential, with distinct
addresses, continued attempts after failures and joined errors. No implicit
retry, scheduler or connection pooling is introduced.

Preserve [HTTP mappings](../../internal/httpapi/handler.go), including
400 for invalid local read IDs, 404 for missing local objects, 413 for
oversized uploads, 500 for local storage failures, 502 for failed peer
operations and 503 for failed readiness. Preserve `*http.MaxBytesError`
through the shared writer. The HTTP reconciliation limit of 32 addresses
is independent of the inbound connection bound. Keep CLI output, HTTP
metrics, logging and [trusted-network assumptions](../v0.4-observability.md)
unchanged.

## 5. Verification matrix

Use deterministic synthetic bytes and independently computed SHA-256 IDs.
Use fresh `t.TempDir()` roots for store assertions and ephemeral loopback
ports for real nodes. Run blocking cases with deadlines and explicit
synchronization. A timeout fails the test. Avoid sleeps as proof of progress.

| ID | Fixture and stimulus | Required observation |
| --- | --- | --- |
| S1 | Open a valid object, then replace the directory entry with a different file before reading the returned handle on Linux and macOS. | Original bytes, original length and initial offset zero. Missing, malformed and corrupt objects return their classified errors and no reader. |
| S2 | Promise `abc`, send `xyz` at length 3. Repeat with `xyz` already present. | `ErrIntegrity`. Neither ID appears in a fresh store. A previously valid `xyz` remains byte-identical. |
| S3 | Promise 3 bytes, deliver 2 then EOF. Separately supply 3 valid bytes followed by a marker. | First case returns unexpected EOF with no publication under either ID. Second succeeds and leaves the marker unread. |
| S4 | Use the empty digest and a reader that fails on any read. Also test invalid ID plus negative size, then valid ID plus negative size. | Empty success without a read. Invalid ID takes precedence over size. Invalid inputs create no temporary file. |
| S5 | Concurrent ordinary and verified writes to the same root. Block a writer before its last byte. | Before any publication readers see absence. After release exactly one valid object remains. A corrupt existing destination is never replaced. |
| S6 | In an isolated child process on Linux or macOS, limit file size below the payload and handle the file-size signal. | A real write fails. No partial object, leaked temporary file or success acknowledgement. The parent process limits remain unchanged. |
| S7 | Exercise the private publication routine with a per-call directory-sync function returning a sentinel after link. Also combine a copy failure with cleanup failure. | The first returns the sentinel with a verifiable copy and no acknowledgement. The second preserves both causes. No mutable package-wide hooks. |
| N1 | Return a tracking non-file reader from a fake store. Exercise both send paths with success, dial failure, header failure, short body and lost acknowledgement where applicable. | Exact length and bytes on success. One reader close per successful open. No file assertion. No dial on open failure or excessive length. |
| N2 | Use a scripted peer and `net.Pipe` for push and a loopback peer for fetch. Exercise 0, 64 MiB, 64 MiB + 1 and negative declarations. | Legal bodies round-trip. Invalid declarations never reach `PutVerified`. A wrong fetch ID never stages bytes. |
| N3 | Drop a connection halfway through a body, then fetch again over a new connection. Separately lose the push acknowledgement after publication. | First transfer fails. Explicit retry verifies the requested ID. Repeating a completed push leaves one valid object. |
| N4 | Cancel a blocked outbound read, close a node during inbound transfer and reconcile with one failed and one repeated healthy address. | No stuck operations. All owned readers close. Reconciliation reports failure and the healthy destination receives one attempt. |
| H1 | Run the existing CLI, HTTP, readiness and observability tests plus the error cases in section 4. | Existing response shapes, status codes and raw download bytes are unchanged. Uploading 64 MiB + 1 yields 413. |

For S7, keep the production sync function as the default caller argument.
On Linux and macOS a test can force cleanup failure by moving the private staging file and
placing a nonempty directory at its former path before the injected read
failure. Confine this fixture to a disposable root. A fake store returning
the same sentinel verifies the node's acknowledgement rule separately.
Do not infer disk behavior from that fake.

### Compatibility and performance

Use separate directories and ports for the baseline and candidate
`storgod` binaries. Exercise all four combinations below with distinct
nonempty payloads and fresh destination state. Download at the destination
and compare both bytes and digest. Repeat with an empty object.

| Initiator | Remote peer | Operation | Destination |
| --- | --- | --- | --- |
| Baseline | Candidate | Push | Candidate |
| Candidate | Baseline | Push | Baseline |
| Baseline | Candidate | Fetch | Baseline |
| Candidate | Baseline | Fetch | Candidate |

Stop the candidate before opening its directory with the baseline binary.
Verify the existing node ID and all acknowledged objects. Never share a
live directory between processes. No schema conversion or rollback tool
should be necessary.

Run the following from a clean checkout of each revision on the same host
with the same Go toolchain and filesystem. Use an isolated checkout because
the legacy store test clears a relative directory.

```sh
go vet ./...
go build ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test ./internal/store ./internal/node -run '^$' -bench . -benchmem -benchtime=1s -count=5
```

Report the revision, platform, CPU, Go version, filesystem, payload size,
sample count, median and range for ns/op, MB/s, B/op and allocs/op.
[BenchmarkReconcile](https://github.com/rafaelmgr12/storgo/blob/200bac7ae3110879abc18557318107d07600840a/internal/node/reconcile_test.go#L49) repeatedly
sends the same 1 MiB object. Most timed iterations encounter a duplicate.
For first-publication measurements, use the same separate benchmark fixture
on both revisions with a fresh destination per iteration and setup outside
the timer. Report it separately. Investigate regressions against run-to-run
variation before acceptance. No throughput gain is assumed.

## 6. Review gate

The implementation is acceptable when the contract tests, mixed-version
matrix and rollback checks pass, results are recorded on Linux and macOS,
and reviewers have evaluated the benchmark comparison. Peer transfer code
must contain no `*os.File` assertions, incoming temporary-file creation or
payload hashing. Identity persistence and readiness may still use the OS.

See the [validation report](../benchmarks/0001-verified-object-transfers.md)
for the original candidate results and the [roadmap](../ROADMAP.md)
for the current milestone status.
