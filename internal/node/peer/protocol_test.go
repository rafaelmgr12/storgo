package peer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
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

func TestInvalidCatalogPage(t *testing.T) {
	source := strings.Repeat("a", 64)
	payload := func(n int, next any) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("%064x", i)
		}
		raw, _ := json.Marshal(map[string]any{"type": "catalog_page", "ids": ids, "next_cursor": next, "node_id": source})
		return string(raw)
	}
	valid := payload(1, nil)
	for _, s := range []string{"", valid + "{}", strings.Replace(valid, `"ids":`, `"ids":[], "ids":`, 1), strings.Replace(valid, `"ids":`, `"other":`, 1), strings.Replace(valid, `"next_cursor":null`, `"next_cursor":""`, 1), strings.Replace(valid, strings.Repeat("0", 64), "bad", 1), strings.Replace(payload(2, nil), fmt.Sprintf("%064x", 1), strings.Repeat("0", 64), 1), payload(257, nil), payload(0, source), payload(256, source), payload(1, source)} {
		if _, err := decodePage([]byte(s), source, ""); err == nil {
			t.Fatalf("accepted %.80s", s)
		}
	}
	if _, err := decodePage([]byte(valid), source, strings.Repeat("0", 64)); err == nil {
		t.Fatal("repeated cursor")
	}
}
