# Tech Spec 0002 — Go peer messaging

| Field | Value |
| --- | --- |
| Status | Implemented and [retained as experimental](../rfcs/0002-peer-messaging.md#adoption-review). Independent first-use check pending. |
| Parent | [RFC 0002](../rfcs/0002-peer-messaging.md) · [Investigation](../rfcs/0002-p2p-evidence.md) · [Implementation Plan 0002](../plans/0002-peer-messaging.md) |
| Baseline | [`57aa29a`](https://github.com/rafaelmgr12/storgo/tree/57aa29a933322264a1ee4b93704b5c23fe4536a9) |
| Compatibility | Go 1.21.5, standard library, TCP v1, existing CLI, HTTP and storage contracts |

## 1. Public contract

A program can send one opaque message to an explicit TCP address and receive
one reply. A second program can accept calls with one handler. Both programs
can play either role. No HTTP service, storage directory or peer identity
is required. The experimental API in `github.com/rafaelmgr12/storgo/pkg/p2p`
is shown below with method bodies omitted.

```go
type Handler func(context.Context, []byte) ([]byte, error)

func Listen(addr string, handle Handler) (*Listener, error)
func (l *Listener) Addr() string
func (l *Listener) Close() error
func (l *Listener) Wait() error
func Call(ctx context.Context, addr string, msg []byte) ([]byte, error)
```

- `Listen` rejects a nil handler before binding. It binds synchronously,
  returns bind errors to the caller and starts accepting before returning.
  `Addr` reports the bound address including the chosen port for `:0`.
  Callers must choose a reachable address when advertising a wildcard bind.
- One listener can run handlers concurrently. Each invocation owns its
  request slice. The handler may return it as the reply. It must leave the
  returned bytes unchanged after return. Shared handler state needs synchronization.
- `Call` requires a non-nil context and opens a fresh connection. The caller
  leaves the request unchanged until return and owns the reply. A nil or
  empty payload is valid. A failed call returns a nil reply and a non-nil error.
- An address identifies a destination for this exchange. Use a separate
  advertised listening address for a reverse call. Keep examples on loopback.
  The first version provides no authentication, encryption or discovery.
  A claimed Storgo ID is untrusted. Restrict use to trusted networks.

## 2. Framing and error behavior

Reuse [ReadFrame and WriteFrame](../../pkg/p2p/frame.go). Each direction
carries one byte `0x01`, four bytes of unsigned big-endian length and exactly
that many bytes of payload. Lengths range from 0 through 1,048,576 inclusive.
Process a complete frame without waiting for EOF. Dispatch at most once per
connection. Close after the first reply or any failure. No retry or pooling.

| Condition | Required behavior |
| --- | --- |
| Oversized request | Return `ErrFrameTooLarge` locally before dialing. |
| Already canceled context and valid input | Return the context error before dialing. |
| Invalid frame version or size | Reject before allocating the body. Preserve `ErrFrameVersion` or `ErrFrameTooLarge` at the reader. Skip the handler on a bad request. |
| Missing or partial frame | Preserve `io.EOF` or `io.ErrUnexpectedEOF` as returned by `io.ReadFull`. Never deliver partial bytes. |
| Handler returns an error or oversized reply | Close without writing a reply or private error text. The caller sees a failed exchange. Application rejections that callers must interpret belong in a valid reply. |
| Complete reply followed by cancellation or cleanup failure | Keep the successful reply. The application validates its meaning. |

Use `%w` when adding operation names. When cancellation interrupts I/O,
preserve both the underlying error and `ctx.Err()` with `errors.Join` if
needed. If the effective deadline expires just before the context timer
fires, classify the socket timeout as `context.DeadlineExceeded` too.
A caller can use `errors.Is` without parsing text. Losing a reply leaves
the remote outcome unknown.

## 3. One owner for each connection

| Owner | Responsibilities |
| --- | --- |
| `internal/peerconn` | Bind, accept, admit, dial, apply deadlines, interrupt I/O and close TCP connections. Import only the standard library. |
| `pkg/p2p` | Adapt a borrowed stream to one v1 request and reply. Keep legacy `Transport`, `Peer` and decoder exports available to `cmd/storgo`. |
| `internal/node` | Maintain identity, readiness, reconciliation and counters. |
| `internal/node/peer` | Encode and validate Storgo JSON, dispatch inbound operations and stream objects. |

The internal package lends an `io.ReadWriter` to a synchronous callback
for one operation. The callback must neither retain nor close the stream.
Keep the dial function injectable per operation for deterministic tests.
Keep listener state private. Neither the frame codec nor the TCP package
needs a store, JSON model, global registry or application logger.

### Outbound calls

Start one 30-second budget **before dialing** for `Call`. An earlier caller
deadline wins. Use `DialContext`, then set the connection deadline to that
same absolute time. Close immediately if setting it fails. Arrange for
context cancellation to interrupt blocked reads and writes. Normal return
and cancellation share one close function, as implemented by
[`context.AfterFunc` and `sync.OnceFunc`](../../internal/peerconn/outbound.go).
Stop the cancellation callback and release the connection on every exit.
A listener owns only inbound work. Outbound concurrency belongs to the caller.

### Inbound calls and shutdown

The [internal listener](../../internal/peerconn/listener.go) implements
these rules. It counts active workers under a mutex and tracks cancellation
through a child context for each admitted connection. The [node](../../internal/node/node.go)
uses the same listener for hello, push and fetch.

1. Reserve one of 32 slots **before** launching a worker or reading a header.
   If full, close the new connection immediately. No handler or waiting queue
   is created. The sender may observe EOF or a connection error.
2. Register the connection and worker under the shutdown lock. Reject an
   accept racing with shutdown. Count the accept loop before starting it so
   waiting cannot complete while new workers can still register.
3. Give each admitted connection a 30-second deadline from acceptance and
   a matching handler context derived from the listener context. Cover
   reading, handling and writing. On setup failure, release the slot.
   Cancel the context, close once, unregister and release capacity on exit.
4. The first stop event wins. Intentional close or terminal accept failure
   stops admission, cancels contexts and closes the listener and active
   sockets. Perform blocking cleanup outside the lock. Publish completion
   only after the accept loop and workers exit. A bad frame or a single
   handler failure affects only its own connection.
5. Concurrent `Close` and `Wait` callers await the same completion. `Wait`
   never initiates shutdown. Both report the terminal accept error or nil
   for intentional shutdown. Handlers must honor cancellation and must never
   call their own listener's blocking `Close` or `Wait`. Remote disconnect
   may only become apparent at the next I/O. Go cannot force a handler to exit.

## 4. Storgo integration

Bind one listener per node. Reuse the internal inbound owner with
[`Peer.Serve`](../../internal/node/peer/transfer.go) as the protocol dispatcher.
Keep `Node.Ready` sensitive to listener termination and directory availability.
Initialize the node's identity and store before dispatch can begin.

| Path | Migration and invariant |
| --- | --- |
| [`Node.PeerID`](../../internal/node/node.go) | Marshal `{"type":"hello","node_id":"…"}`, use `p2p.Call` and require a JSON `ok` with a nonempty `node_id`. Keep accepting existing hello clients that omit their ID. Dial, write and read share one deadline. |
| Push and fetch | Use the internal connection callback. Preserve the existing 30-second dial limit and separate 30-second I/O deadline after connection, shortened by the caller. Keep one control frame followed by exactly N raw body bytes when required. |
| Integrity and metrics | Preserve the [64 MiB object limit and verified publication](0001-verified-object-transfers.md), matching push acknowledgement and [one count per completed push](../v0.4-observability.md#replication-outcomes). A hello or a generic call never increments those counters. |

Keep the existing node API, disk layout and v1 JSON fields. A generic handler
does not interpret object bodies. Public streaming, connection multiplexing,
peer discovery, automatic replication and new server endpoints remain outside
this experiment.
