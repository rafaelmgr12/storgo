package peerconn

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/rafaelmgr12/storgo/internal/identity"
)

const (
	protocol         = "storgo/1"
	handshakeTimeout = 10 * time.Second
)

// ErrPeerKey means that another node answered at the address.
var ErrPeerKey = errors.New("peer has another key")

// Credentials prove the key of this node to its peers.
type Credentials struct{ cert tls.Certificate }

// NewCredentials makes a self-signed certificate for key. Peers compare only
// the key, so the names and dates of the certificate mean nothing.
func NewCredentials(key ed25519.PrivateKey) (*Credentials, error) {
	return newCredentials(key, time.Unix(0, 0).AddDate(100, 0, 0))
}

func newCredentials(key ed25519.PrivateKey, expires time.Time) (*Credentials, error) {
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Unix(0, 0), NotAfter: expires}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return nil, fmt.Errorf("create certificate: %w", err)
	}
	return &Credentials{cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}}, nil
}

// config returns the settings of both sides. verify gets the key of the peer
// before this side sends any application data.
func (c *Credentials) config(verify func(fingerprint string) error) *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		NextProtos:             []string{protocol},
		Certificates:           []tls.Certificate{c.cert},
		ClientAuth:             tls.RequireAnyClientCert,
		SessionTicketsDisabled: true, // Each connection proves the key again.
		// No authority signs these certificates. VerifyConnection checks the
		// key instead, and the handshake proves that the peer holds it.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if state.NegotiatedProtocol != protocol {
				return errors.New("peer speaks another protocol")
			}
			fingerprint, err := peerKey(state)
			if err != nil {
				return err
			}
			return verify(fingerprint)
		},
	}
}

func peerKey(state tls.ConnectionState) (string, error) {
	if len(state.PeerCertificates) == 0 {
		return "", errors.New("peer sent no certificate")
	}
	key, ok := state.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return "", errors.New("unsupported peer key")
	}
	return identity.Fingerprint(key)
}
