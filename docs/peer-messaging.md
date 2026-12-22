# Call a peer from Go

The experimental [`p2p.Call`](../pkg/p2p/call.go) function sends one message
to a TCP address and returns one reply. The caller needs only a context,
a destination and the bytes to send. Both peers must agree on the payload
format. Use a trusted network because the connection has no encryption
or authentication.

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

## Limits and failures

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

The [implementation plan](plans/0002-peer-messaging.md) tracks the public
listener and the migration of Storgo's own `PeerID` caller.
