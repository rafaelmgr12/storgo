package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func TestPeerIDWithPublicListener(t *testing.T) {
	n := testNode(t)
	for _, tc := range []struct {
		name, reply, wantID string
	}{
		{"extended reply", `{"type":"ok","node_id":"remote","extra":true}`, "remote"},
		{"empty ID", `{"type":"ok","node_id":""}`, ""},
		{"missing type", `{"node_id":"remote"}`, ""},
		{"rejection with ID", `{"type":"error","node_id":"remote"}`, ""},
		{"lost reply", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := p2p.Listen("127.0.0.1:0", func(_ context.Context, payload []byte) ([]byte, error) {
				var req map[string]string
				if err := json.Unmarshal(payload, &req); err != nil || req["type"] != "hello" || req["node_id"] != n.ID {
					t.Errorf("unexpected hello %q, %v", payload, err)
				}
				if tc.reply == "" {
					return nil, errors.New("abort exchange")
				}
				return []byte(tc.reply), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			id, err := n.PeerID(ctx, l.Addr())
			if id != tc.wantID || (err == nil) != (tc.wantID != "") {
				t.Fatalf("PeerID = %q, %v, want ID %q", id, err, tc.wantID)
			}
			if tc.reply == "" && !errors.Is(err, io.EOF) {
				t.Fatalf("lost reply: got %v, want EOF", err)
			}
			if stats := n.ReplicationStats(); stats != (ReplicationStats{}) {
				t.Fatalf("hello counted as push: %+v", stats)
			}
		})
	}
}
