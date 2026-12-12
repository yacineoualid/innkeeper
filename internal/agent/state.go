// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/pki"
)

// The files in the state directory (ADR-0012). node.json is written last,
// so a node whose node.json is readable has finished joining.
const (
	nodeFile    = "node.json"
	keyPairFile = "node.pem" // the node's key and certificate, replaced together
	caFile      = "ca.crt"
)

// ErrNotJoined means the state directory holds no identity yet.
var ErrNotJoined = errors.New("this server has not joined an installation yet: " +
	"run innkeeperd join with a token from the console's Servers page")

// Identity is what the agent needs to reach the control plane.
type Identity struct {
	NodeID  uuid.UUID
	Address string // host:port of the agent listener
	CA      *x509.Certificate
	Key     *ecdsa.PrivateKey
	Cert    *x509.Certificate
}

type nodeJSON struct {
	NodeID  string `json:"node_id"`
	Address string `json:"address"`
}

// LoadIdentity reads the identity from dir. It returns ErrNotJoined if the
// server has not joined.
func LoadIdentity(dir string) (*Identity, error) {
	id, err := readNodeFile(dir)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, caFile)) //nolint:gosec // the agent's own state directory
	if err != nil {
		return nil, fmt.Errorf("read the CA certificate: %w", err)
	}
	if id.CA, err = parseCertificatePEM(b); err != nil {
		return nil, fmt.Errorf("%s: %w", caFile, err)
	}
	b, err = os.ReadFile(filepath.Join(dir, keyPairFile)) //nolint:gosec // see above
	if err != nil {
		return nil, fmt.Errorf("read the node key: %w", err)
	}
	if id.Key, id.Cert, err = parseKeyPair(b); err != nil {
		return nil, fmt.Errorf("%s: %w", keyPairFile, err)
	}
	if got, ok := pki.NodeID(id.Cert); !ok || got != id.NodeID {
		return nil, fmt.Errorf("%s does not belong to node %s: join the server again with innkeeperd join --force", keyPairFile, id.NodeID)
	}
	return id, nil
}

// readNodeFile reads node.json only.
func readNodeFile(dir string) (*Identity, error) {
	b, err := os.ReadFile(filepath.Join(dir, nodeFile)) //nolint:gosec // see LoadIdentity
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotJoined
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", nodeFile, err)
	}
	var n nodeJSON
	if err := json.Unmarshal(b, &n); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", nodeFile, err)
	}
	id, err := uuid.Parse(n.NodeID)
	if err != nil {
		return nil, fmt.Errorf("%s: bad node ID: %w", nodeFile, err)
	}
	if _, _, err := net.SplitHostPort(n.Address); err != nil {
		return nil, fmt.Errorf("%s: bad address: %w", nodeFile, err)
	}
	return &Identity{NodeID: id, Address: n.Address}, nil
}

// Save writes the identity to dir, each file replaced atomically, node.json
// last.
func (id *Identity) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the state directory: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dir, caFile), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: id.CA.Raw})); err != nil {
		return err
	}
	if err := saveKeyPair(dir, id.Key, id.Cert); err != nil {
		return err
	}
	b, err := json.MarshalIndent(nodeJSON{NodeID: id.NodeID.String(), Address: id.Address}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, nodeFile), append(b, '\n'))
}

// saveKeyPair replaces node.pem.
func saveKeyPair(dir string, key *ecdsa.PrivateKey, cert *x509.Certificate) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	b := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	b = append(b, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})...)
	return writeFileAtomic(filepath.Join(dir, keyPairFile), b)
}

func parseCertificatePEM(b []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(b)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("no certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// parseKeyPair reads a private key and its certificate, and checks that
// they match.
func parseKeyPair(b []byte) (*ecdsa.PrivateKey, *x509.Certificate, error) {
	var key *ecdsa.PrivateKey
	var cert *x509.Certificate
	for {
		var block *pem.Block
		block, b = pem.Decode(b)
		if block == nil {
			break
		}
		switch block.Type {
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("read the key: %w", err)
			}
			ec, ok := k.(*ecdsa.PrivateKey)
			if !ok {
				return nil, nil, errors.New("the key is not an ECDSA key")
			}
			key = ec
		case "CERTIFICATE":
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("read the certificate: %w", err)
			}
			cert = c
		}
	}
	if key == nil || cert == nil {
		return nil, nil, errors.New("the key or the certificate is missing")
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return nil, nil, errors.New("the certificate does not match the key")
	}
	return key, cert, nil
}

// writeFileAtomic replaces path with data, readable only by the owner: a
// crash leaves the old file or the new one, never a mix.
func writeFileAtomic(path string, data []byte) error { return writeFileMode(path, data, 0o600) }

// writeFileMode replaces path with data atomically, with the given mode.
func writeFileMode(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // a no-op after the rename
	err = f.Chmod(mode)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	// Make the rename itself durable.
	if d, err := os.Open(dir); err == nil { //nolint:gosec // see LoadIdentity
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
