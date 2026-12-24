# RFC 0002 investigation — What can a Go caller reuse today?

Reviewed [`4b41ced`](https://github.com/rafaelmgr12/storgo/tree/4b41ced1e583862b930fc86642766193c1f2e491)
on Linux amd64 with Go 1.26.12. The question was whether a second Go
application could exchange messages using the same code as `storgod`.

## Two paths share a package name

| Caller | Connection and message handling | What an external Go module can use |
| --- | --- | --- |
| [`cmd/storgod`](../../cmd/storgod/serve.go) | [Node](../../internal/node/node.go) accepts and dials TCP. [Transfer](../../internal/node/peer/transfer.go) implements hello, push and fetch. [Protocol](../../internal/node/peer/protocol.go) encodes JSON using [v1 frames](../../pkg/p2p/frame.go). | The frame functions. Importing `internal/node` from `example.com/p2p-consumer` failed with Go's internal package check. |
| [`cmd/storgo`](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/cmd/storgo/main.go) | The experimental [FileServer](https://github.com/rafaelmgr12/storgo/blob/f64b93052bb1e727eacb0893804e5611d94171df/internal/server/server.go) uses [TCPTransport](../../pkg/p2p/tcp_transport.go), callbacks, an RPC channel and stream markers. | The transport is exported. It speaks a different protocol from the daemon. |

I started a local daemon on ephemeral ports and sent a framed
`{"type":"hello"}` from a separate Go module. Its `ok` reply contained the
same node ID printed at startup. The caller had to manage a TCP connection,
deadline, frame I/O and JSON. This checks interoperability with the current
handler. A claimed ID provides no proof of identity.

### Observed behavior

| Probe | Result | Consequence |
| --- | --- | --- |
| Give [DefaultDecoder](../../pkg/p2p/encoding.go) the message marker and `ab`, one byte per read | It returned `a` and no error. | A short TCP read can silently truncate a legacy message. |
| Give it two adjacent one-byte messages in a single buffer | It returned `a\x01b` and no error. | It can treat the next marker and message as payload. |
| Write two adjacent v1 frames and read one byte at a time | Both payloads came back intact. | Reuse the length prefix. The [frame tests](../../pkg/p2p/frame_test.go) also cover partial writes and malformed inputs. |
| Start legacy TCPTransport on `127.0.0.1:0` | `Addr()` returned `127.0.0.1:0`. | A second peer cannot use that address to connect. The active node returns the bound port. |

The first two probes use legal reader behavior to reproduce the problem
deterministically. They do not estimate how often it occurs on a network.
Only the experimental path uses this decoder.

### Risks identified by inspection

- [Dial](https://github.com/rafaelmgr12/storgo/blob/4b41ced1e583862b930fc86642766193c1f2e491/pkg/p2p/tcp_transport.go#L97-L105) returns before the handshake runs. A caller can see success while the peer setup later fails.
- [Close and handleConn](https://github.com/rafaelmgr12/storgo/blob/4b41ced1e583862b930fc86642766193c1f2e491/pkg/p2p/tcp_transport.go#L71-L170) close the listener and handle each connection separately. Closing the listener cannot release a goroutine blocked sending to a full RPC channel or waiting for `CloseStream`.
- [Node.Close](https://github.com/rafaelmgr12/storgo/blob/4b41ced1e583862b930fc86642766193c1f2e491/internal/node/node.go#L115-L130) tracks inbound work. [Outbound cancellation](https://github.com/rafaelmgr12/storgo/blob/4b41ced1e583862b930fc86642766193c1f2e491/internal/node/transfer.go#L48-L60) belongs to the operation's context. A new public API needs to make that distinction explicit.

## Reproduce the checks

At the reviewed revision, `make check` passed. Package tests covered 37.4%
of statements in `pkg/p2p` and 83.4% in `internal/node`. Measuring
`pkg/p2p` during the node tests alone gave 26.3%. Only functions in
`frame.go` ran. The import sites above explain the split. Coverage by
itself cannot establish that an exported API is unused downstream.

```sh
make check
go test -count=1 -cover ./pkg/p2p ./internal/node
go test -count=1 -coverpkg=./pkg/p2p -coverprofile=coverage.out ./internal/node
go tool cover -func=coverage.out
```

For the reader and hello probes, start a node with a fresh data directory.
Use a trusted local machine. Copy the printed P2P address and node ID.

```sh
go run ./cmd/storgod serve -data "$(mktemp -d)" -p2p 127.0.0.1:0 -http 127.0.0.1:0
```

From the repository root in a second terminal, create a consumer outside
the repository. Set `PEER` to the printed P2P address and run the program
below as `main.go` in that directory.

```sh
repo="$PWD"
cd "$(mktemp -d)"
go mod init example.com/p2p-consumer
go mod edit -require=github.com/rafaelmgr12/storgo@v0.0.0
go mod edit -replace=github.com/rafaelmgr12/storgo="$repo"
# Save the example below as main.go, then run go run . "$PEER"
```

```go
package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"testing/iotest"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func main() {
	var rpc p2p.RPC
	d := p2p.DefaultDecoder{}
	err := d.Decode(iotest.OneByteReader(bytes.NewReader([]byte{1, 'a', 'b'})), &rpc)
	fmt.Printf("fragmented %q %v\n", rpc.Payload, err)
	err = d.Decode(bytes.NewReader([]byte{1, 'a', 1, 'b'}), &rpc)
	fmt.Printf("adjacent %q %v\n", rpc.Payload, err)

	var buf bytes.Buffer
	for _, s := range []string{"ab", "cd"} {
		if err := p2p.WriteFrame(&buf, []byte(s)); err != nil {
			panic(err)
		}
	}
	for buf.Len() > 0 {
		b, err := p2p.ReadFrame(iotest.OneByteReader(&buf))
		if err != nil {
			panic(err)
		}
		fmt.Printf("frame %q\n", b)
	}

	tr := p2p.NewTCPTransport(p2p.TCPTransportOpts{
		ListenAddr:    "127.0.0.1:0",
		HandshakeFunc: p2p.NOPHandshakeFunc,
		Decoder:       d,
	})
	if err := tr.ListenAndAccept(); err != nil {
		panic(err)
	}
	fmt.Println("legacy address", tr.Addr())
	if err := tr.Close(); err != nil {
		panic(err)
	}

	c, err := net.DialTimeout("tcp", os.Args[1], 3*time.Second)
	if err != nil {
		panic(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		panic(err)
	}
	if err := p2p.WriteFrame(c, []byte(`{"type":"hello"}`)); err != nil {
		panic(err)
	}
	reply, err := p2p.ReadFrame(c)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(reply))
}
```
