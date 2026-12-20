package p2p

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// FrameVersion identifies the initial control-message framing format.
	FrameVersion byte = 1
	// MaxFrameSize limits control-message allocations. Object data is not yet
	// transported by this framing format.
	MaxFrameSize    = 1 << 20
	frameHeaderSize = 5
)

var (
	ErrFrameVersion  = errors.New("unsupported frame version")
	ErrFrameTooLarge = errors.New("frame exceeds maximum size")
)

// WriteFrame writes a version byte, a big-endian length, and the payload.
// Callers must serialize concurrent writes to the same writer.
func WriteFrame(w io.Writer, payload []byte) error {
	if len(payload) > MaxFrameSize {
		return ErrFrameTooLarge
	}
	var header [frameHeaderSize]byte
	header[0] = FrameVersion
	binary.BigEndian.PutUint32(header[1:], uint32(len(payload)))
	if err := writeFrameBytes(w, header[:]); err != nil {
		return fmt.Errorf("write frame header: %w", err)
	}
	if err := writeFrameBytes(w, payload); err != nil {
		return fmt.Errorf("write frame payload: %w", err)
	}
	return nil
}

func writeFrameBytes(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// ReadFrame reads one control message. A truncated frame returns an I/O error;
// callers should close the connection after any framing error.
func ReadFrame(r io.Reader) ([]byte, error) {
	var header [frameHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, fmt.Errorf("read frame header: %w", err)
	}
	if header[0] != FrameVersion {
		return nil, fmt.Errorf("%w: %d", ErrFrameVersion, header[0])
	}
	size := binary.BigEndian.Uint32(header[1:])
	if size > MaxFrameSize {
		return nil, ErrFrameTooLarge
	}
	payload := make([]byte, int(size))
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, fmt.Errorf("read frame payload: %w", err)
	}
	return payload, nil
}
