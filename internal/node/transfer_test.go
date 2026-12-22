package node

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

type transferStub struct {
	open func(string) (io.ReadCloser, int64, error)
	put  func(string, int64, io.Reader) error
}

func (s transferStub) OpenVerified(id string) (io.ReadCloser, int64, error) { return s.open(id) }
func (s transferStub) PutVerified(id string, size int64, r io.Reader) error {
	return s.put(id, size, r)
}

type trackedBody struct {
	io.Reader
	closes int
}

func (b *trackedBody) Close() error { b.closes++; return nil }

type failingHeader struct{ calls int }

func (w *failingHeader) Write([]byte) (int, error) { w.calls++; return 0, io.ErrClosedPipe }

// A scripted connection keeps the sent bytes inspectable even after Close.
type scriptedConn struct {
	net.Conn
	response bytes.Buffer
	sent     bytes.Buffer
	writeErr error
	closed   bool
}

func (c *scriptedConn) Read(p []byte) (int, error) { return c.response.Read(p) }
func (c *scriptedConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return c.sent.Write(p)
}
func (c *scriptedConn) SetDeadline(time.Time) error { return nil }
func (c *scriptedConn) Close() error                { c.closed = true; return nil }

func readerStore(t *testing.T, size int64) transferStub {
	t.Helper()
	body := &trackedBody{Reader: strings.NewReader("abc")}
	t.Cleanup(func() {
		if body.closes != 1 {
			t.Errorf("reader closed %d times", body.closes)
		}
	})
	return transferStub{open: func(string) (io.ReadCloser, int64, error) { return body, size, nil }}
}

func TestSendObjectReaderOwnership(t *testing.T) {
	for _, tc := range []struct {
		name           string
		size           int64
		frame, payload string
		success        bool
	}{
		{"complete", 3, "object", "abc", true},
		{"short", 4, "object", "abc", false},
		{"large", maxObjectSize + 1, "error", "", false},
		{"negative", -1, "error", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			tr := transfer{nodeID: "node", store: readerStore(t, tc.size)}
			err := tr.sendObject(&out, "id")
			if (err == nil) != tc.success {
				t.Fatalf("unexpected result: %v", err)
			}
			m, err := readMessage(&out)
			if err != nil || m.Type != tc.frame || out.String() != tc.payload {
				t.Fatalf("%+v %q %v", m, out.String(), err)
			}
			if m.Type == "object" && (m.ID != "id" || m.NodeID != "node" || m.Size != tc.size) {
				t.Fatalf("bad header: %+v", m)
			}
		})
	}
	t.Run("header failure", func(t *testing.T) {
		w := new(failingHeader)
		tr := transfer{nodeID: "node", store: readerStore(t, 3)}
		err := tr.sendObject(w, "id")
		if !errors.Is(err, io.ErrClosedPipe) || w.calls != 1 {
			t.Fatalf("writes=%d err=%v", w.calls, err)
		}
	})
}

func TestReplicateReaderOwnership(t *testing.T) {
	for _, tc := range []struct {
		name              string
		size              int64
		dialErr, writeErr error
		ack, success      bool
	}{
		{"complete", 3, nil, nil, true, true},
		{"dial", 3, io.ErrClosedPipe, nil, false, false},
		{"header", 3, nil, io.ErrClosedPipe, false, false},
		{"short", 4, nil, nil, true, false},
		{"lost ack", 3, nil, nil, false, false},
		{"oversize", maxObjectSize + 1, nil, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &scriptedConn{writeErr: tc.writeErr}
			if tc.ack {
				if err := writeMessage(&c.response, message{Type: "ok", ID: "id"}); err != nil {
					t.Fatal(err)
				}
			}
			dial := func(context.Context, string) (net.Conn, error) {
				if tc.size > maxObjectSize {
					t.Fatal("dialed for oversized object")
				}
				if tc.dialErr != nil {
					return nil, tc.dialErr
				}
				return c, nil
			}
			tr := transfer{nodeID: "node", store: readerStore(t, tc.size), dial: dial}
			err := tr.replicate(context.Background(), "peer", "id")
			if (err == nil) != tc.success {
				t.Fatalf("unexpected result: %v", err)
			}
			if tc.size <= maxObjectSize && tc.dialErr == nil && !c.closed {
				t.Fatal("connection left open")
			}
			if tc.success {
				m, e := readMessage(&c.sent)
				if e != nil || m.Type != "put" || m.ID != "id" || m.NodeID != "node" || m.Size != tc.size || c.sent.String() != "abc" {
					t.Fatalf("%+v %q %v", m, c.sent.String(), e)
				}
			}
		})
	}
	s := transferStub{open: func(string) (io.ReadCloser, int64, error) { return nil, 0, io.ErrUnexpectedEOF }}
	// A nil dialer would panic if opening failed to short-circuit the call.
	tr := transfer{store: s}
	if err := tr.replicate(context.Background(), "peer", "id"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}
