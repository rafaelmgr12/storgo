package identity

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/rafaelmgr12/storgo/internal/privatefile"
)

const (
	keyVersion  = 1
	maxKeyBytes = 4 << 10
)

// errKeyFile hides the cause, which could quote the key.
var errKeyFile = errors.New("invalid identity file")

type keyFile struct {
	Version int    `json:"version"`
	NodeID  string `json:"node_id"`
	Key     []byte `json:"key"` // PKCS #8.
}

// CredentialsDir holds every secret of the node at root.
func CredentialsDir(root string) string { return filepath.Join(root, "credentials") }

func keyPath(root string) string { return filepath.Join(CredentialsDir(root), "identity.json") }

func readKey(root string) (nodeID string, key ed25519.PrivateKey, err error) {
	b, err := privatefile.Read(keyPath(root), maxKeyBytes)
	if err != nil {
		return "", nil, err
	}
	var f keyFile
	if err := json.Unmarshal(b, &f); err != nil || f.Version != keyVersion || !validID(f.NodeID) {
		return "", nil, errKeyFile
	}
	parsed, err := x509.ParsePKCS8PrivateKey(f.Key)
	if err != nil {
		return "", nil, errKeyFile
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return "", nil, errKeyFile
	}
	return f.NodeID, key, nil
}

// createKey stores a new key for nodeID, replacing any existing one.
func createKey(root, nodeID string) (ed25519.PrivateKey, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(keyFile{Version: keyVersion, NodeID: nodeID, Key: der})
	if err != nil {
		return nil, err
	}
	return key, privatefile.Write(keyPath(root), b)
}

// Fingerprint returns the SHA-256 of a public key in PKIX form.
func Fingerprint(key crypto.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:]), nil
}
