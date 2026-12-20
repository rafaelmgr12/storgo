package p2p

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

type shortFrameWriter struct{ bytes.Buffer }

func (w *shortFrameWriter) Write(p []byte) (int, error) {
	if len(p) > 2 {
		p = p[:2]
	}
	return w.Buffer.Write(p)
}

func TestFramesHandleFragmentedAndAdjacentMessages(t *testing.T) {
	w := new(shortFrameWriter)
	for _, message := range []string{"hello", "", "world"} {
		if err := WriteFrame(w, []byte(message)); err != nil {
			t.Fatal(err)
		}
	}
	r := iotest.OneByteReader(&w.Buffer)
	for _, want := range []string{"hello", "", "world"} {
		got, err := ReadFrame(r)
		if err != nil || string(got) != want {
			t.Fatalf("got %q, err %v; want %q", got, err, want)
		}
	}
	if _, err := ReadFrame(r); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestFrameRejectsInvalidAndTruncatedInput(t *testing.T) {
	oversized := make([]byte, frameHeaderSize)
	oversized[0] = FrameVersion
	binary.BigEndian.PutUint32(oversized[1:], MaxFrameSize+1)
	tests := []struct {
		name  string
		input []byte
		want  error
	}{
		{"header", []byte{1, 0}, io.ErrUnexpectedEOF},
		{"payload", []byte{1, 0, 0, 0, 2, 'a'}, io.ErrUnexpectedEOF},
		{"version", []byte{2, 0, 0, 0, 0}, ErrFrameVersion},
		{"oversized", oversized, ErrFrameTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ReadFrame(bytes.NewReader(tt.input)); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
	var out bytes.Buffer
	if err := WriteFrame(&out, make([]byte, MaxFrameSize+1)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatal("oversized message wrote bytes")
	}
}
