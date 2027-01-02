package pairing

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func testCode(address string) Code {
	return Code{Secret: bytes.Repeat([]byte{7}, secretBytes), Fingerprint: newID(), Address: address}
}

func TestCodeRoundTrip(t *testing.T) {
	for _, address := range []string{"127.0.0.1:9000", "[::1]:9000", "laptop.local:65535", "[fe80::1%en0]:1"} {
		want := testCode(address)
		text, err := want.Encode()
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseCode("  " + text + "\n")
		if err != nil || got.Address != want.Address || got.Fingerprint != want.Fingerprint || !bytes.Equal(got.Secret, want.Secret) {
			t.Errorf("ParseCode = %+v, %v, want %+v", got, err, want)
		}
	}
}

func TestCodeRefusesBadAddress(t *testing.T) {
	for _, address := range []string{"", "host", "host:", ":9000", "host:0", "host:65536", "host:http", "0.0.0.0:9000",
		"[::]:9000", "a b:1", "a\n:1", strings.Repeat("a", maxCodeBytes) + ":1"} {
		if text, err := testCode(address).Encode(); !errors.Is(err, ErrAddress) {
			t.Errorf("Encode with address %.20q = %.20q, %v, want %v", address, text, err, ErrAddress)
		}
	}
}

func TestChangedCodeIsRefused(t *testing.T) {
	text, err := testCode("127.0.0.1:9000").Encode()
	if err != nil {
		t.Fatal(err)
	}
	for i := range text {
		changed := []byte(text)
		changed[i] = 'a'
		if text[i] == 'a' {
			changed[i] = 'b'
		}
		for name, bad := range map[string]string{
			"changed": string(changed), "missing": text[:i] + text[i+1:], "truncated": text[:i],
		} {
			if _, err := ParseCode(bad); !errors.Is(err, ErrCode) {
				t.Errorf("%s at %d: %v, want %v", name, i, err, ErrCode)
			}
		}
	}
	for name, bad := range map[string]string{
		"upper case": strings.ToUpper(text), "oversized": codePrefix + strings.Repeat("a", maxCodeBytes),
	} {
		if _, err := ParseCode(bad); !errors.Is(err, ErrCode) {
			t.Errorf("%s: %v, want %v", name, err, ErrCode)
		}
	}
}

func FuzzParseCode(f *testing.F) {
	text, err := testCode("127.0.0.1:9000").Encode()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(text)
	f.Add(codePrefix)
	f.Fuzz(func(t *testing.T, text string) {
		c, err := ParseCode(text)
		if err != nil {
			return
		}
		if again, err := c.Encode(); err != nil || again != strings.TrimSpace(text) {
			t.Errorf("Encode = %q, %v, want %q", again, err, text)
		}
	})
}
