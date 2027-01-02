package pull

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
)

func newKey(t *testing.T) (*peerconn.Credentials, string) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := peerconn.NewCredentials(key)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := identity.Fingerprint(public)
	if err != nil {
		t.Fatal(err)
	}
	return c, fingerprint
}

// source is a paired node with one published object.
type source struct{ id, folderID, device string }

func (s source) Authorize(_ context.Context, key string) (peer.Authorization, error) {
	if key != s.device {
		return peer.Authorization{}, errors.New("unknown device")
	}
	return peer.Authorization{NodeID: strings.Repeat("b", 64), FolderID: s.folderID}, nil
}

func (s source) IsPublished(context.Context, string, string) (bool, error) { return false, nil }

func (s source) Page(context.Context, string) (folder.Page, error) {
	return folder.Page{FolderID: s.folderID}, nil
}

func (s source) Unconfirmed(ctx context.Context, after string) (folder.Page, error) {
	return s.Page(ctx, after)
}

func (s source) Confirm(context.Context, string, folder.Receipt) error { return nil }

func (s source) listen(t *testing.T) (addr, key string) {
	t.Helper()
	c, key := newKey(t)
	l, err := peerconn.ListenTLS("127.0.0.1:0", c, func(ctx context.Context, device string, rw io.ReadWriter) {
		peer.New(s.id, nil, nil).WithFolder(s, "").ServeKey(ctx, peer.Access{Authorizer: s, Publisher: s}, device, rw)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l.Addr(), key
}

func TestFolderFollowsPairing(t *testing.T) {
	c, device := newKey(t)
	first := source{strings.Repeat("1", 64), strings.Repeat("f", 64), device}
	second := source{strings.Repeat("2", 64), strings.Repeat("e", 64), device}
	stranger := source{first.id, first.folderID, "another device"}
	firstAddr, firstKey := first.listen(t)
	secondAddr, secondKey := second.listen(t)
	strangerAddr, strangerKey := stranger.listen(t)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()

	var now struct {
		addr, key, id string
		err           error
	}
	remote := Folder(func(context.Context) (Source, error) {
		p := peer.New(strings.Repeat("b", 64), nil, nil).WithDial(peerconn.DialTLS(c, now.key))
		return Source{now.addr, now.id, p}, now.err
	})
	for _, tt := range []struct {
		name, addr, key, id string
		sourceErr           error
		want                string
		wantErr             error
	}{
		{"paired", firstAddr, firstKey, first.id, nil, first.folderID, nil},
		{"another address and pairing", secondAddr, secondKey, second.id, nil, second.folderID, nil},
		{"another key at the address", secondAddr, firstKey, first.id, nil, "", folder.ErrIdentity},
		{"another node ID", firstAddr, firstKey, second.id, nil, "", folder.ErrIdentity},
		{"not paired there", strangerAddr, strangerKey, stranger.id, nil, "", folder.ErrNotPaired},
		{"no pairing here", "", "", "", peer.ErrNotPaired, "", folder.ErrNotPaired},
		{"away", closed.Addr().String(), firstKey, first.id, nil, "", new(net.OpError)},
		{"paired again", firstAddr, firstKey, first.id, nil, first.folderID, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now.addr, now.key, now.id, now.err = tt.addr, tt.key, tt.id, tt.sourceErr
			page, err := remote.List(t.Context(), "")
			if page.FolderID != tt.want {
				t.Errorf("folder = %q, want %q", page.FolderID, tt.want)
			}
			if network := new(net.OpError); tt.name == "away" {
				if !errors.As(err, &network) || errors.Is(err, folder.ErrNotPaired) || errors.Is(err, folder.ErrIdentity) {
					t.Errorf("error = %v, want only a network error", err)
				}
			} else if !errors.Is(err, tt.wantErr) {
				t.Errorf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}

	now.addr, now.key, now.id, now.err = firstAddr, firstKey, first.id, nil
	entry := folder.Entry{Path: "a", Revision: 1, ObjectID: strings.Repeat("c", 64)}
	if err := remote.Fetch(t.Context(), entry); !errors.Is(err, folder.ErrChanged) || errors.Is(err, folder.ErrObject) {
		t.Errorf("Fetch of an object that is not published = %v, want %v", err, folder.ErrChanged)
	}
	now.addr, now.key, now.id = strangerAddr, strangerKey, stranger.id
	if err := remote.Fetch(t.Context(), entry); !errors.Is(err, folder.ErrNotPaired) {
		t.Errorf("Fetch without a pairing = %v, want %v", err, folder.ErrNotPaired)
	}
	if err := remote.Confirm(t.Context(), folder.Receipt{FolderID: first.folderID}); !errors.Is(err, folder.ErrNotPaired) {
		t.Errorf("Confirm without a pairing = %v, want %v", err, folder.ErrNotPaired)
	}
}
