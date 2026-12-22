# RFC 0002 — Exchange messages between Go peers

| Field | Value |
| --- | --- |
| Status | [Adoption review](#adoption-review) complete for engineering checks. Independent usability check pending. |
| Delivery | [Tech Spec 0002](../tech-specs/0002-peer-messaging.md) · [Implementation Plan 0002](../plans/0002-peer-messaging.md) |
| Date | 2026-12-21 |
| Baseline | [`4b41ced`](https://github.com/rafaelmgr12/storgo/tree/4b41ced1e583862b930fc86642766193c1f2e491) · [Reproducible investigation](0002-p2p-evidence.md) |
| First consumer | Storgo's existing TCP peer protocol |
| Decision | Retain the experimental `p2p.Listen` and `p2p.Call` API for explicit peers on trusted networks. |

## Adoption review

**Keep the current API experimental.** The [echo](../peer-messaging.md#run-and-change-a-reply)
works outside the Storgo module using only the public package and the Go
standard library. [Node.PeerID](../../internal/node/protocol.go) uses the
same `Call` function. Both the public listener and the Storgo dispatcher
use [one TCP implementation](../../internal/peerconn) for deadlines,
cancellation and shutdown. There is no second listener on the node port.

The [verification record](../plans/0002-peer-messaging.md#step-7-results)
covers mixed-version calls, object transfer and rollback. We found no
wire or storage incompatibility in those cases. Existing users should
account for the single 30-second hello budget across dialing and I/O.
The older `NewTCPTransport` decoder uses a separate wire format.

The [measurements](../benchmarks/0002-peer-messaging.md) show higher
allocation counts and a higher median loopback time than step 1. Retain
the handler cancellation and cleanup guarantees. The [first-use exercise](../plans/0002-peer-messaging.md#independent-first-use-check)
still needs a Go developer unfamiliar with the library. Revisit the
documentation or API if they cannot finish independently in ten minutes.

| Review question | Decision and evidence |
| --- | --- |
| Is one reply sufficient? | Yes for echo and Storgo hello. Both finish after one frame in each direction. |
| Does the handler need a remote address? | Neither consumer uses it. Keep the signature small. Revisit when a concrete diagnostic needs it. An address cannot establish identity. |
| Should streaming be public? | Keep it inside Storgo. Only the object protocol needs raw bodies, verified publication and acknowledgements. Revisit for an independent streaming consumer. |

Keep discovery, pooling and automatic replication outside this decision.
Use trusted networks only. Peers still lack authentication and encryption.

## What should be easy?

Two Go programs know each other's TCP addresses. Either can initiate a
request, handle a message and reply. A developer should be able to try
this on loopback without setting up HTTP, storage, an identity file or a
background service. Sending a request should also work without opening a
listening port.

Start with **one request and one reply per connection** in the existing
`github.com/rafaelmgr12/storgo/pkg/p2p` package. Make the library useful
to a second application before adding discovery or a replication scheduler.
The first exercise is an echo. The second is Storgo's real `hello` exchange.

## First use

The [runnable example](../../pkg/p2p/example_test.go) uses two peers.
The sketch below uses one listener and prefixes its replies. Compare it
with the [baseline example](0002-p2p-evidence.md#reproduce-the-checks).

```go
func exchange(ctx context.Context) error {
	peer, err := p2p.Listen("127.0.0.1:0", func(ctx context.Context, msg []byte) ([]byte, error) {
		return append([]byte("echo: "), msg...), nil
	})
	if err != nil {
		return err
	}
	defer peer.Close()

	reply, err := p2p.Call(ctx, peer.Addr(), []byte("hello"))
	if err != nil {
		return err
	}
	fmt.Println(string(reply)) // echo: hello
	return nil
}
```

For two independent processes, put `Listen` in one, share its bound address
and invoke `Call` from the other. Both can listen and call simultaneously.
Each request opens a fresh TCP connection. There is no persistent session
or automatic return route. The source port of an outgoing connection can differ from the listening
port. Reverse calls need a separately advertised listening address.

| Experimental API | Contract |
| --- | --- |
| `Listen(addr string, handle Handler) (*Listener, error)` | Bind synchronously, reject nil handlers, start accepting and return bind errors directly. |
| `type Handler func(context.Context, []byte) ([]byte, error)` | Receive one complete message per invocation. Different calls may run concurrently. Return one reply or abort the exchange. |
| `(*Listener).Addr() string` | Return the actual bound address, including the assigned port. A wildcard bind still needs a reachable advertised host. |
| `(*Listener).Close() error` | Idempotently stop accepting, cancel handlers, close active inbound connections and wait for handlers to return. Call from outside the handler. |
| `(*Listener).Wait() error` | Block until the accept loop and handlers exit. Report terminal accept errors. An intentional close returns nil from Wait. |
| `Call(ctx context.Context, addr string, msg []byte) ([]byte, error)` | Return a complete reply or an error. The caller owns cancellation. No listener, callbacks or stream cleanup required. |

## Why start here?

At the [investigation baseline](0002-p2p-evidence.md), the legacy
`NewTCPTransport` decoder could split a single message or combine two.
The daemon handled fragmentation but kept connection management inside
`internal/node`. An external caller had to supply connection and protocol
code to read a real node ID.

The design should hide dialing, deadlines, framing and cleanup while leaving
payload meaning to each application. That gives us a concrete test of value
over simply documenting [Go's net package](https://pkg.go.dev/net).

```mermaid
flowchart TD
    A[External Go application] --> B[pkg/p2p Listen and Call]
    C[Storgo node] -->|hello| B
    C --> D[Storgo v1 object protocol]
    B --> E[internal/peerconn]
    B --> F[pkg/p2p framing]
    D --> E
    D --> F
    D --> G[Verified object store]
    E --> H[Go net and context]
```

### Keep one TCP implementation

The shared [internal package](../../internal/peerconn) owns connections
for both callers. It stays independent of `pkg/p2p` to avoid an import cycle.
It lends a connected stream to a callback for one operation, owns cancellation
and closes the connection exactly once. It has no knowledge of JSON or files.
Keep [frame.go](../../pkg/p2p/frame.go) as the single v1 framing implementation.

Storgo's outbound `PeerID` encodes its existing `hello`, calls the public
function and validates `ok` and a nonempty ID. Storgo
still owns its inbound protocol dispatcher. **Do not start a second listener**
on the node's P2P port. The node needs the shared connection callback because
`put` and `get` include a body beyond the first frame.

| Exchange | Bytes on the wire | Completion |
| --- | --- | --- |
| Generic call | One opaque v1 frame each way | A complete reply, including a valid zero-length frame |
| Storgo hello | Existing JSON `hello` and `ok` frames | Storgo validates the claimed ID |
| Storgo push | JSON `put`, exactly N raw bytes, then a reply frame | Matching acknowledgement after verified storage |
| Storgo fetch | JSON `get`, then an `object` frame and N raw bytes or an error frame | Verified publication of the requested ID |

A generic echo and `storgod` understand different payloads. Sharing a frame
format does not make them interchangeable. Keep object bodies streaming up
to 64 MiB. The [verified transfer contract](0001-go-interfaces-and-object-transfers.md),
node IDs, HTTP behavior and replication counters stay with Storgo.

## Bounds and failure semantics

- Preserve the v1 header (version byte, big-endian uint32 length) and the
  1 MiB frame limit. Reject oversized requests locally before dialing and
  oversized incoming lengths before allocation. Apply the same limit to
  replies. Close on framing errors. Handlers receive their own byte slice.
  Callers must leave request bytes unchanged until `Call` returns.
- Start with 32 concurrent inbound handlers per listener. Close excess
  connections without queueing a goroutine per waiting request. Individual
  handlers own their allocations. Callers bound outbound concurrency.
- Give a call one 30-second budget across dial, write and read, shortened
  by an earlier context deadline. Canceling closes the socket to unblock I/O.
  Preserve `errors.Is` for context and framing errors. This total budget is
  stricter than the original separate dial and I/O timeouts. Preserve the existing
  timing for object transfers during migration and test slow dialing separately.
- The handler context ends on local timeout or listener shutdown. Remote
  cancellation may only become visible on the next I/O. A handler must
  honor its context because Go cannot forcibly stop arbitrary application code.
- An application rejection that the caller must understand belongs in
  a normal reply. A handler error aborts the connection without sending
  private error text. The caller sees an exchange failure and cannot infer
  whether the peer acted. Never retry implicitly. A lost reply may follow
  a completed write. One connection per request avoids correlation IDs.
- Keep transport and application versions separate. Changing the header
  requires a protocol migration. Applications version their own payloads.
  Use one application protocol per listening address in this first design.
- Restrict the first release to trusted networks. Bind examples to loopback.
  Neither the source address nor Storgo's persistent ID authenticates a peer.
  Require an authenticated transport and an authorization policy before
  deployment on untrusted networks. Keep discovery separate from trust.

## Alternatives and reasons to revisit

| Option | Benefit | Cost or reason to revisit |
| --- | --- | --- |
| Document frames and `net.Conn` alone | No new API or migration | Each caller repeats deadline, cancellation and listener ownership code. Keep this option if the experiment saves little work. |
| Repair the legacy transport | Preserves its callbacks and RPC channel | Changing message boundaries risks breaking the old protocol. The daemon would still have a separate path. Keep existing exports and document their scope. |
| Publish an object client first | Convenient for Storgo users | Couples generic callers to object IDs, storage and acknowledgements. Consider it later as a separate consumer. |
| Adopt [go-libp2p Host](https://pkg.go.dev/github.com/libp2p/go-libp2p/core/host#Host) | Provides peer IDs, protocol handlers and streams | A migration needs an identity and wire compatibility plan. Compare it in a separate prototype if authenticated peers, multiplexing or NAT traversal become required. |
| Add discovery first | Saves manual address exchange | Adds address freshness and trust decisions while callers still manage I/O. Start with explicit addresses. Evaluate LAN discovery when manual configuration becomes the measured obstacle. |

## Original acceptance criteria

The [implementation plan](../plans/0002-peer-messaging.md) maps these
criteria to seven steps and records the checks for each step.

| Step | Acceptance check |
| --- | --- |
| 1. Pin current behavior | Test a real v1 hello, fragmented and adjacent frames, zero and maximum lengths, truncated input and ephemeral binding. Keep the experimental command working. |
| 2. Extract TCP ownership | Exercise cancellation during blocked reads and writes, shutdown with active handlers and saturation at 32. Verify that capacity returns after completion and each connection closes once under `go test -race`. |
| 3. Try the public API | Run echo from a separate Go module and two listening peers calling each other. No imports from `internal`, manual goroutines for dispatch, sleeps, HTTP or data directories. Verify bind errors, handler failure, repeated close and timeout. |
| 4. Use it in Storgo | Run `PeerID` both ways against the baseline. Retain streaming push and fetch. Pass `make check`, the [eight compatibility cases](../../cmd/storgod/compatibility_test.go), abrupt restart and mixed outcome tests. |
| 5. Review before expanding | Have a Go developer unfamiliar with the package run echo and change the reply using only package docs. Target ten minutes. Record time and points of confusion. Compare allocations and latency of the old and new hello paths under identical conditions. |

If interoperability breaks, follow the [rollback plan](../plans/0002-peer-messaging.md#rollback-and-decision).
No disk migration or coordinated peer upgrade is required.
