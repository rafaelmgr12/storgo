# Exchange messages between Go peers

Use [`p2p.Listen`](../pkg/p2p/listener.go) to handle incoming messages and
[`p2p.Call`](../pkg/p2p/call.go) to send one request and receive one reply.
Both can run in the same program. The API is experimental. Use a trusted
network because the connection has no encryption or authentication.

## Run and change a reply

From the repository root, run the [loopback example](../examples/peer-echo/main.go).
It starts a listener on a free port, sends `hello`, prints the reply and exits.
No running daemon, HTTP service or storage directory is required.

```sh
go run ./examples/peer-echo
```

In `examples/peer-echo/main.go`, change the return statement in `echo` to
the following. Run the command again and check that it prints `echo: hello`.

```go
return append([]byte("echo: "), msg...), nil
```

Run `go doc ./pkg/p2p` for the package overview and `go doc ./pkg/p2p.Handler`
for the callback contract.

## Run a two-way echo

The [two-peer example](../pkg/p2p/example_test.go) starts two listeners
and checks the reply in each direction. The Go test runner reports a pass
when both replies match the expected output.

```sh
go test -v -count=1 -run '^ExampleListen$' ./pkg/p2p
```

For separate programs, call `p2p.Listen("127.0.0.1:0", echo)` in each
process and share each listener's `Addr()` with the other program. Use
the destination's listening address in `p2p.Call` for each direction.
An outgoing connection's source port can differ from the listening port.

### Handling requests

- Listen returns bind errors immediately. It accepts up to 32 concurrent
  connections and closes excess connections without queuing requests.
  Each connection has 30 seconds from acceptance through the reply.
- Each handler owns its request slice and can return it directly. Leave
  the reply unchanged after returning. Protect shared state because
  handlers can run concurrently.
- A handler error or oversized reply closes the connection silently.
  If a caller needs a reason for rejection, encode it in a normal reply.
  Invalid frames never reach the handler.
- Honor `ctx.Done()` on timeout or shutdown. A caller disconnect may only
  become visible during later I/O. Call `Close()` outside handlers to cancel
  active work and wait for completion. `Wait()` waits without stopping the
  listener. Both return the terminal accept error or nil on intentional close.

## Try a Storgo hello

From the repository root, run `make serve` in one terminal. In a second
terminal, run the [hello example](../examples/peer-hello/main.go).

```sh
go run ./examples/peer-hello -addr 127.0.0.1:7000
```

Compare the printed ID with the node's startup line. Use the P2P port.
The ID is a claim by the remote peer. Stop the daemon with Ctrl+C.

The example imports `github.com/rafaelmgr12/storgo/pkg/p2p` and calls
the existing Storgo peer protocol with a three-second deadline.

```go
ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
defer cancel()
reply, err := p2p.Call(ctx, addr, []byte(`{"type":"hello"}`))
if err != nil {
    return err
}
```

The application decodes the JSON reply and checks for an `ok` response
with a nonempty `node_id`. Other applications can exchange arbitrary
binary messages with peers that understand them.

## Outbound limits and failures

- Each call opens a fresh TCP connection. Dial, write and read share
  30 seconds, shortened by an earlier context deadline. Cancel the
  context to interrupt I/O.
- Both [v1 frames](../pkg/p2p/frame.go) can carry 0 through 1 MiB each.
  A nil request sends an empty frame. Leave the request unchanged until
  return. The caller owns the reply.
- On failure the reply is nil. Use `errors.Is` for `p2p.ErrFrameTooLarge`,
  `p2p.ErrFrameVersion`, `context.Canceled` or `context.DeadlineExceeded`.
  An oversized request fails before dialing.
- A lost reply can follow a completed operation. Call never retries.
  Check whether repeating the operation is safe before trying again.

Storgo's [Node.PeerID](../internal/node/node.go) delegates to the
[peer protocol](../internal/node/peer/protocol.go), which uses `p2p.Call`
and includes the local node ID in its hello. The node
accepts both forms. [Object transfers](v0.2.md#transfer-ownership) use
the same port and stream the object body separately from control frames.
