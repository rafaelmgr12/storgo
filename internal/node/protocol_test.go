package node

import (
	"bytes"
	"testing"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func TestProtocolMessageRoundTrip(t *testing.T) {
	var b bytes.Buffer
	want := message{Type: "get", NodeID: "node", ID: "object", Size: 5}
	if err := writeMessage(&b, want); err != nil {
		t.Fatal(err)
	}
	got, err := readMessage(&b)
	if err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestProtocolRejectsInvalidMessage(t *testing.T) {
	for _, input := range []string{"{", `{}`} {
		var b bytes.Buffer
		if err := p2p.WriteFrame(&b, []byte(input)); err != nil {
			t.Fatal(err)
		}
		if _, err := readMessage(&b); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}
