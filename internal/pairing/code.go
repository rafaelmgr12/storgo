package pairing

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

const (
	codePrefix   = "storgo1-"
	codeVersion  = 1
	maxCodeBytes = 1 << 10

	secretBytes   = 16
	keyBytes      = sha256.Size
	checksumBytes = 4
)

var (
	// ErrCode means that a code was copied wrongly or comes from a newer version.
	ErrCode = errors.New("invalid pairing code")
	// ErrAddress means that no peer could connect to an address.
	ErrAddress = errors.New("invalid peer address")

	codeEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)
)

// Code is what the source shows to one new device. It is a secret, so never
// log it.
type Code struct {
	Secret      []byte // 16 random bytes that work once.
	Fingerprint string // Key of the source.
	Address     string
}

// Encode returns the text that the user copies.
func (c Code) Encode() (string, error) {
	key, err := hex.DecodeString(c.Fingerprint)
	if err != nil || len(key) != keyBytes || len(c.Secret) != secretBytes {
		return "", ErrCode
	}
	if err := CheckAddress(c.Address); err != nil {
		return "", err
	}
	b := append([]byte{codeVersion}, c.Secret...)
	b = append(append(b, key...), c.Address...)
	text := codePrefix + codeEncoding.EncodeToString(append(b, checksum(b)...))
	if len(text) > maxCodeBytes {
		return "", ErrAddress
	}
	return text, nil
}

// ParseCode reads the text of a code. It catches copying mistakes, but cannot
// tell whether the code still works.
func ParseCode(text string) (Code, error) {
	text = strings.TrimSpace(text)
	encoded, ok := strings.CutPrefix(text, codePrefix)
	if !ok || len(text) > maxCodeBytes {
		return Code{}, ErrCode
	}
	b, err := codeEncoding.DecodeString(encoded)
	// Encoding it again rejects stray bits in the last character.
	if err != nil || codeEncoding.EncodeToString(b) != encoded || len(b) < 1+secretBytes+keyBytes+checksumBytes {
		return Code{}, ErrCode
	}
	b, sum := b[:len(b)-checksumBytes], b[len(b)-checksumBytes:]
	if b[0] != codeVersion || !bytes.Equal(sum, checksum(b)) {
		return Code{}, ErrCode
	}
	b = b[1:]
	c := Code{
		Secret:      b[:secretBytes:secretBytes],
		Fingerprint: hex.EncodeToString(b[secretBytes : secretBytes+keyBytes]),
		Address:     string(b[secretBytes+keyBytes:]),
	}
	return c, CheckAddress(c.Address)
}

func checksum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:checksumBytes]
}

// CheckAddress returns ErrAddress unless a peer can connect to a host and port.
func CheckAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" {
		return ErrAddress
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return ErrAddress
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsUnspecified() {
		return ErrAddress
	}
	for _, c := range []byte(host) {
		if c <= ' ' || c > '~' {
			return ErrAddress
		}
	}
	return nil
}
