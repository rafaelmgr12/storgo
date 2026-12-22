package p2p_test

import (
	"context"
	"fmt"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// Each peer shares its listening address with the other. Both use the
// same echo protocol and can make calls while accepting requests.
func ExampleListen() {
	echo := func(_ context.Context, msg []byte) ([]byte, error) {
		return msg, nil
	}
	a, err := p2p.Listen("127.0.0.1:0", echo)
	if err != nil {
		panic(err)
	}
	defer a.Close()

	b, err := p2p.Listen("127.0.0.1:0", echo)
	if err != nil {
		panic(err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	fromB, err := p2p.Call(ctx, b.Addr(), []byte("hello from A"))
	if err != nil {
		panic(err)
	}
	fmt.Println(string(fromB))

	fromA, err := p2p.Call(ctx, a.Addr(), []byte("hello from B"))
	if err != nil {
		panic(err)
	}
	fmt.Println(string(fromA))

	// Output:
	// hello from A
	// hello from B
}
