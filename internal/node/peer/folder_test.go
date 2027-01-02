package peer

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

var (
	sourceID = strings.Repeat("a", 64)
	destID   = strings.Repeat("b", 64)
	folderID = strings.Repeat("f", 64)
	objectID = strings.Repeat("c", 64)
)

type folderStub struct {
	page     folder.Page
	err      error
	after    string
	from     string // Expected sender. Empty means destID.
	receipts []folder.Receipt
}

func (s *folderStub) Page(_ context.Context, after string) (folder.Page, error) {
	s.after = after
	return s.page, s.err
}

func (s *folderStub) Unconfirmed(_ context.Context, after string) (folder.Page, error) {
	s.after = "unconfirmed " + after
	return s.page, s.err
}

func (s *folderStub) Confirm(_ context.Context, from string, r folder.Receipt) error {
	if from != cmp.Or(s.from, destID) {
		return errors.New("unexpected destination")
	}
	s.receipts = append(s.receipts, r)
	return s.err
}

// serveFrame returns the reply of p to one raw request.
func serveFrame(t *testing.T, p Peer, request string) string {
	t.Helper()
	return string(serveWith(t, request, func(rw io.ReadWriter) { p.Serve(t.Context(), rw) }))
}

// serveWith returns everything in the first reply of serve, or nil without one.
func serveWith(t *testing.T, request string, serve func(io.ReadWriter)) []byte {
	t.Helper()
	var in, out bytes.Buffer
	if err := p2p.WriteFrame(&in, []byte(request)); err != nil {
		t.Fatal(err)
	}
	serve(struct {
		io.Reader
		io.Writer
	}{&in, &out})
	if out.Len() == 0 {
		return nil
	}
	reply, err := p2p.ReadFrame(&out)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

func errorReply(reason string) string {
	return fmt.Sprintf(`{"type":"error","error":%q}`, reason)
}

func TestFolderRequest(t *testing.T) {
	stub := &folderStub{page: folder.Page{FolderID: folderID, Entries: []folder.Entry{{Path: "docs/<b>.pdf", Revision: 3, ObjectID: objectID, Size: 120}}}}
	p := New(sourceID, nil, nil).WithFolder(stub, destID)
	page := `{"type":"folder_page","node_id":"` + sourceID + `","folder_id":"` + folderID +
		`","entries":[{"path":"docs/<b>.pdf","revision":3,"object_id":"` + objectID + `","size":120}],"next_cursor":null}`
	request := func(rest string) string { return `{"type":"folder","node_id":"` + destID + `"` + rest + `}` }

	for _, tt := range []struct{ name, request, want, after string }{
		{"first page", request(""), page, ""},
		{"next page", request(`,"after":"docs/a.pdf"`), page, "docs/a.pdf"},
		{"unconfirmed", strings.Replace(request(`,"after":"a"`), `"folder"`, `"folder_unconfirmed"`, 1), page, "unconfirmed a"},
		{"other node", strings.Replace(request(""), "b", "d", 1), errorReply("folder unavailable"), ""},
		{"missing node", `{"type":"folder"}`, errorReply("folder unavailable"), ""},
		{"empty cursor", request(`,"after":""`), errorReply("invalid cursor"), ""},
		{"null cursor", request(`,"after":null`), errorReply("invalid cursor"), ""},
		{"hostile cursor", request(`,"after":"../x"`), errorReply("invalid cursor"), ""},
		{"unknown field", request(`,"before":"a"`), errorReply("invalid cursor"), ""},
		{"duplicate field", request(`,"after":"a","after":"b"`), errorReply("folder unavailable"), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stub.after = ""
			if got := serveFrame(t, p, tt.request); got != tt.want {
				t.Errorf("reply = %s, want %s", got, tt.want)
			}
			if stub.after != tt.after {
				t.Errorf("cursor = %q, want %q", stub.after, tt.after)
			}
		})
	}

	if got, want := serveFrame(t, New(sourceID, nil, nil), request("")), errorReply("folder unavailable"); got != want {
		t.Errorf("reply without the role = %s, want %s", got, want)
	}
	stub.err = errors.New("secret path in a database error")
	if got, want := serveFrame(t, p, request("")), errorReply("folder unavailable"); got != want {
		t.Errorf("reply after a failure = %s, want %s", got, want)
	}
}

func TestFolderReceipt(t *testing.T) {
	stub := &folderStub{}
	p := New(sourceID, nil, nil).WithFolder(stub, destID)
	valid := `{"type":"folder_receipt","node_id":"` + destID + `","folder_id":"` + folderID +
		`","path":"a","revision":3,"object_id":"` + objectID + `","outcome":"saved","reason":""}`
	if got, want := serveFrame(t, p, valid), `{"type":"folder_receipt_ok","node_id":"`+sourceID+`"}`; got != want {
		t.Fatalf("reply = %s, want %s", got, want)
	}
	want := folder.Receipt{FolderID: folderID, Path: "a", Revision: 3, ObjectID: objectID, Outcome: "saved"}
	if !slices.Equal(stub.receipts, []folder.Receipt{want}) {
		t.Fatalf("receipts = %+v, want %+v", stub.receipts, want)
	}

	for name, change := range map[string][3]string{
		"other node":      {destID, objectID, "folder unavailable"},
		"missing reason":  {`,"reason":""`, "", "unknown revision"},
		"null reason":     {`"reason":""`, `"reason":null`, "unknown revision"},
		"unknown field":   {`"reason":""`, `"reason":"","x":1`, "folder unavailable"},
		"duplicate field": {`"path":"a"`, `"path":"a","path":"b"`, "folder unavailable"},
		"wrong case":      {`"path"`, `"Path"`, "unknown revision"},
		"fraction":        {`"revision":3`, `"revision":3.5`, "unknown revision"},
	} {
		t.Run(name, func(t *testing.T) {
			got := serveFrame(t, p, strings.Replace(valid, change[0], change[1], 1))
			if got != errorReply(change[2]) {
				t.Errorf("reply = %s, want %s", got, errorReply(change[2]))
			}
		})
	}
	if len(stub.receipts) != 1 {
		t.Errorf("rejected requests reached the folder: %+v", stub.receipts)
	}
}

func validPage(n int, next string) string {
	entries := make([]string, n)
	for i := range entries {
		entries[i] = fmt.Sprintf(`{"path":"f%03d","revision":1,"object_id":"%s","size":0}`, i, objectID)
	}
	return `{"type":"folder_page","node_id":"` + sourceID + `","folder_id":"` + folderID +
		`","entries":[` + strings.Join(entries, ",") + `],"next_cursor":` + next + `}`
}

func TestDecodeFolderPage(t *testing.T) {
	for _, tt := range []struct {
		name, reply, after string
		want               error
	}{
		{"empty", validPage(0, "null"), "", nil},
		{"last", validPage(2, "null"), "f", nil},
		{"full", validPage(256, `"f255"`), "", nil},
		{"full without a next page", validPage(256, "null"), "", nil},

		{"old node", errorReply("unknown request"), "", ErrFolderUnavailable},
		{"role off", errorReply("folder unavailable"), "", ErrFolderUnavailable},
		{"other error", errorReply("invalid cursor"), "", ErrBadFolderReply},
		{"other node", strings.Replace(validPage(1, "null"), sourceID, destID, 1), "", ErrSourceChanged},
		{"not an object", "[]", "", ErrBadFolderReply},
		{"trailing data", validPage(1, "null") + "{}", "", ErrBadFolderReply},
		{"invalid UTF-8", strings.Replace(validPage(1, "null"), "f000", "f\xff", 1), "", ErrBadFolderReply},
		{"too many entries", validPage(257, "null"), "", ErrBadFolderReply},
		{"next on a short page", validPage(2, `"f001"`), "", ErrBadFolderReply},
		{"next is not the last path", validPage(256, `"f254"`), "", ErrBadFolderReply},
		{"repeated cursor", validPage(2, "null"), "f000", ErrBadFolderReply},
		{"null entries", strings.Replace(validPage(0, "null"), "[]", "null", 1), "", ErrBadFolderReply},
		{"missing folder ID", strings.Replace(validPage(1, "null"), `"folder_id":"`+folderID+`",`, "", 1), "", ErrBadFolderReply},
		{"unknown field", strings.Replace(validPage(1, "null"), `"entries"`, `"x":1,"entries"`, 1), "", ErrBadFolderReply},
		{"duplicate field", strings.Replace(validPage(1, "null"), `"entries"`, `"entries":[],"entries"`, 1), "", ErrBadFolderReply},
		{"unordered", strings.Replace(validPage(2, "null"), "f000", "f002", 1), "", ErrBadFolderReply},
		{"repeated path", strings.Replace(validPage(2, "null"), "f001", "f000", 1), "", ErrBadFolderReply},
		{"hostile path", strings.Replace(validPage(1, "null"), "f000", "../x", 1), "", ErrBadFolderReply},
		{"reserved path", strings.Replace(validPage(1, "null"), "f000", ".storgo/id", 1), "", ErrBadFolderReply},
		{"revision zero", strings.Replace(validPage(1, "null"), `"revision":1`, `"revision":0`, 1), "", ErrBadFolderReply},
		{"null size", strings.Replace(validPage(1, "null"), `"size":0`, `"size":null`, 1), "", ErrBadFolderReply},
		{"negative size", strings.Replace(validPage(1, "null"), `"size":0`, `"size":-1`, 1), "", ErrBadFolderReply},
		{"size over the limit", strings.Replace(validPage(1, "null"), `"size":0`, `"size":67108865`, 1), "", ErrBadFolderReply},
		{"short object ID", strings.Replace(validPage(1, "null"), objectID, "cc", 1), "", ErrBadFolderReply},
		{"missing entry field", strings.Replace(validPage(1, "null"), `,"size":0`, "", 1), "", ErrBadFolderReply},
		{"unknown entry field", strings.Replace(validPage(1, "null"), `"size":0`, `"size":0,"x":1`, 1), "", ErrBadFolderReply},
		{"duplicate entry field", strings.Replace(validPage(1, "null"), `"size":0`, `"path":"f","size":0`, 1), "", ErrBadFolderReply},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := decodeFolderPage([]byte(tt.reply), sourceID, tt.after); !errors.Is(err, tt.want) {
				t.Errorf("decodeFolderPage error = %v, want %v", err, tt.want)
			}
		})
	}
}

// The longest paths, made of the characters that JSON expands the most.
func TestFullFolderPageFitsInOneFrame(t *testing.T) {
	for _, fill := range []string{"<", `"`, "\u2028"} {
		var page folder.Page
		page.FolderID = folderID
		name := strings.Repeat(fill, 252/len(fill))
		for i := range folder.PageSize {
			p := fmt.Sprintf("%03d", i) + strings.Repeat("/"+name, 4)
			p += "/" + strings.Repeat("x", 1023-len(p))
			if !folder.ValidPath(p) {
				t.Fatalf("test path of %d bytes is not valid", len(p))
			}
			page.Entries = append(page.Entries, folder.Entry{Path: p, Revision: 1<<63 - 1, ObjectID: objectID, Size: MaxObjectSize})
		}
		page.Next = page.Entries[folder.PageSize-1].Path
		reply := serveFrame(t, New(sourceID, nil, nil).WithFolder(&folderStub{page: page}, destID), `{"type":"folder","node_id":"`+destID+`"}`)
		got, err := decodeFolderPage([]byte(reply), sourceID, "")
		if err != nil || !slices.Equal(got.Entries, page.Entries) || got.Next != page.Next {
			t.Errorf("page of %q changed in %d bytes: %v", fill, len(reply), err)
		}
	}
}

func TestFetchSizedRejectsOtherSize(t *testing.T) {
	object := &scriptedConn{}
	if err := writeMessage(&object.response, message{Type: "object", ID: "id", Size: 3, NodeID: sourceID}); err != nil {
		t.Fatal(err)
	}
	p := Peer{dial: func(context.Context, string) (net.Conn, error) { return object, nil }, store: transferStub{put: func(string, int64, io.Reader) error {
		t.Error("stored an object of the wrong size")
		return nil
	}}}
	if err := p.FetchSized(t.Context(), "peer", "id", sourceID, 4); !errors.Is(err, ErrFetchRejected) {
		t.Errorf("FetchSized error = %v, want %v", err, ErrFetchRejected)
	}
}

func FuzzDecodeFolderPage(f *testing.F) {
	f.Add([]byte(validPage(2, "null")))
	f.Add([]byte(errorReply("unknown request")))
	f.Fuzz(func(t *testing.T, raw []byte) {
		p, err := decodeFolderPage(raw, sourceID, "")
		if err != nil {
			return
		}
		for _, e := range p.Entries {
			if !folder.ValidPath(e.Path) || e.Revision < 1 {
				t.Errorf("accepted entry %+v", e)
			}
		}
	})
}
