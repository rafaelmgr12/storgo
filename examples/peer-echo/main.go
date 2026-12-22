// Command peer-echo starts a local listener, calls it once and prints the reply.
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func echo(_ context.Context, msg []byte) ([]byte, error) {
	return msg, nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	peer, err := p2p.Listen("127.0.0.1:0", echo)
	if err != nil {
		return err
	}
	defer peer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := p2p.Call(ctx, peer.Addr(), []byte("hello"))
	if err != nil {
		return err
	}
	fmt.Println(string(reply))
	return nil
}
