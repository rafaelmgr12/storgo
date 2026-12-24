package p2p

const (
	IncomingMessage = 0x1
	IncomingStream  = 0x2
)

// RPC represents arbitrary data sent over a transport between two nodes.
type RPC struct {
	From    string
	Payload []byte
	Stream  bool
}
