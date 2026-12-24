// Package p2p exchanges one request and one reply over a fresh TCP connection.
// Use [Listen] to serve a [Handler] and [Call] to send a message to a known
// address. A program can do either or both. Each message can hold up to
// [MaxFrameSize] bytes. The application defines their meaning.
//
// This API is experimental. Use it on trusted networks only. Connections
// have no authentication or encryption.
//
// # Try the echo
//
// From the Storgo repository root, run the loopback example with Go 1.26
// or later. It prints "hello" and exits. It needs no daemon or data directory.
//
//	go run ./examples/peer-echo
//
// To change the reply, edit echo in examples/peer-echo/main.go. For example,
// replace its return statement with the following and run the command again
// to see "echo: hello".
//
//	return append([]byte("echo: "), msg...), nil
//
// For two-way calls, share each listener's [Listener.Addr] with the other
// peer. See the example on [Listen]. Close the listener when done.
//
// [NewTCPTransport] belongs to the original storgo experiment, which was
// removed. Its decoder uses a different wire format from the v1 messages used
// by Listen and Call.
package p2p
