// Command peer-hello sends a Storgo hello using the experimental p2p.Call API.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:7000", "Storgo peer address")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	reply, err := p2p.Call(ctx, *addr, []byte(`{"type":"hello"}`))
	cancel()
	if err != nil {
		log.Fatal(err)
	}

	var hello struct {
		Type   string `json:"type"`
		NodeID string `json:"node_id"`
	}
	if err := json.Unmarshal(reply, &hello); err != nil {
		log.Fatal(err)
	}
	if hello.Type != "ok" || hello.NodeID == "" {
		log.Fatal("invalid hello response")
	}
	fmt.Println(hello.NodeID)
}
