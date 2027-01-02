package peer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/folder"
)

const pairedKey = "paired key"

var (
	pairingID  = strings.Repeat("9", 64)
	errPrivate = errors.New("private path in a database error")
)

// accessStub pairs one key and publishes one object.
type accessStub struct {
	authErr, publishErr, pairErr error
	pairs                        []string
}

func (s *accessStub) Authorize(_ context.Context, fingerprint string) (Authorization, error) {
	if s.authErr != nil {
		return Authorization{}, s.authErr
	}
	if fingerprint != pairedKey {
		return Authorization{}, errors.New("no such device")
	}
	return Authorization{PairingID: pairingID, NodeID: destID, FolderID: folderID}, nil
}

func (s *accessStub) IsPublished(_ context.Context, folder, object string) (bool, error) {
	return folder == folderID && object == objectID, s.publishErr
}

func (s *accessStub) Pair(_ context.Context, fingerprint, nodeID string, secret []byte) error {
	s.pairs = append(s.pairs, fmt.Sprintf("%s %s %x", fingerprint, nodeID, secret))
	return s.pairErr
}

func (s *accessStub) serve(t *testing.T, p Peer, key, request string) string {
	t.Helper()
	return string(serveWith(t, request, func(rw io.ReadWriter) {
		p.ServeKey(t.Context(), Access{s, s, s}, key, rw)
	}))
}

func newAccessPeer() (Peer, *folderStub) {
	files := &folderStub{page: folder.Page{FolderID: folderID}, from: pairingID}
	empty := transferStub{open: func(string) (io.ReadCloser, int64, error) { return http.NoBody, 0, nil }}
	return New(sourceID, empty, nil).WithFolder(files, ""), files
}

func TestAccessTable(t *testing.T) {
	p, files := newAccessPeer()
	request := func(kind, nodeID, rest string) string {
		return fmt.Sprintf(`{"type":%q,"node_id":%q%s}`, kind, nodeID, rest)
	}
	receipt := `,"folder_id":"` + folderID + `","path":"a","revision":1,"object_id":"` + objectID + `","outcome":"saved","reason":""`
	page := `{"type":"folder_page","node_id":"` + sourceID + `","folder_id":"` + folderID + `","entries":[],"next_cursor":null}`
	other := strings.Repeat("d", 64)
	notPaired, unknown := errorReply("not paired"), errorReply("unknown request")

	for name, tt := range map[string]struct{ request, paired string }{
		"list":               {request("folder", destID, ""), page},
		"unconfirmed":        {request("folder_unconfirmed", destID, ""), page},
		"receipt":            {request("folder_receipt", destID, receipt), `{"type":"folder_receipt_ok","node_id":"` + sourceID + `"}`},
		"list as another":    {request("folder", other, ""), notPaired},
		"receipt as another": {request("folder_receipt", other, receipt), notPaired},
		"no node ID":         {`{"type":"folder"}`, notPaired},
		"published object":   {request("get", destID, `,"id":"`+objectID+`"`), `{"type":"object","node_id":"` + sourceID + `","id":"` + objectID + `"}`},
		"other object":       {request("get", destID, `,"id":"`+other+`"`), errorReply("not published")},
		"malformed object":   {request("get", destID, `,"id":"../x"`), errorReply("not published")},
		"put":                {request("put", destID, `,"id":"`+objectID+`","size":1`), unknown},
		"catalog":            {request("catalog", destID, ""), unknown},
		"hello":              {request("hello", destID, ""), unknown},
		"unknown":            {request("other", destID, ""), unknown},
	} {
		t.Run(name, func(t *testing.T) {
			files.receipts = nil
			for _, key := range []string{"another key", ""} {
				if got := (&accessStub{}).serve(t, p, key, tt.request); got != notPaired {
					t.Errorf("reply to %q = %s, want %s", key, got, notPaired)
				}
			}
			if len(files.receipts) != 0 {
				t.Error("recorded the receipt of another key")
			}
			if got := (&accessStub{}).serve(t, p, pairedKey, tt.request); got != tt.paired {
				t.Errorf("reply to the paired key = %s, want %s", got, tt.paired)
			}
			if got := (&accessStub{authErr: errPrivate}).serve(t, p, pairedKey, tt.request); got != notPaired {
				t.Errorf("reply after a failed check = %s, want %s", got, notPaired)
			}
		})
	}
}

func TestFailedChecksRevealNothing(t *testing.T) {
	get := `{"type":"get","id":"` + objectID + `"}`
	p, files := newAccessPeer()
	if got, want := (&accessStub{publishErr: errPrivate}).serve(t, p, pairedKey, get), errorReply("not published"); got != want {
		t.Errorf("failed publication check = %s, want %s", got, want)
	}
	files.err = errPrivate
	if got, want := (&accessStub{}).serve(t, p, pairedKey, `{"type":"folder","node_id":"`+destID+`"}`), errorReply("folder unavailable"); got != want {
		t.Errorf("failed list = %s, want %s", got, want)
	}
	p.store = transferStub{open: func(string) (io.ReadCloser, int64, error) { return nil, 0, errPrivate }}
	if got, want := (&accessStub{}).serve(t, p, pairedKey, get), errorReply("object unavailable"); got != want {
		t.Errorf("damaged object = %s, want %s", got, want)
	}
}

func TestPairRequest(t *testing.T) {
	p, _ := newAccessPeer()
	valid := `{"type":"pair","node_id":"` + destID + `","secret":"00ff"}`
	refused := errorReply("pairing refused")
	for name, tt := range map[string]struct {
		request string
		err     error
		want    string
		asked   bool
	}{
		"accepted":      {valid, nil, `{"type":"pair_ok","node_id":"` + sourceID + `"}`, true},
		"refused":       {valid, ErrPairingRefused, refused, true},
		"ignored":       {valid, ErrPairingIgnored, "", true},
		"failed":        {valid, errPrivate, errorReply("pairing unavailable"), true},
		"bad secret":    {strings.Replace(valid, "00ff", "0g", 1), nil, refused, false},
		"no secret":     {`{"type":"pair","node_id":"` + destID + `"}`, nil, refused, false},
		"unknown field": {strings.Replace(valid, "}", `,"x":1}`, 1), nil, refused, false},
	} {
		s := &accessStub{pairErr: tt.err}
		if got := s.serve(t, p, "new key", tt.request); got != tt.want {
			t.Errorf("%s: reply = %q, want %q", name, got, tt.want)
		}
		if asked := len(s.pairs) == 1 && s.pairs[0] == "new key "+destID+" 00ff"; asked != tt.asked {
			t.Errorf("%s: asked for %q, want a request %v", name, s.pairs, tt.asked)
		}
	}
}
