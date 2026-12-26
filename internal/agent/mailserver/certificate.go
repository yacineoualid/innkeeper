// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// edgeCertificates is where the edge keeps its certificates: a folder for each
// authority, and in it one for each name.
const edgeCertificates = "/var/lib/innkeeper/edge/caddy/certificates"

// pair is a certificate with its key, as in files.
type pair struct {
	cert, key []byte
	until     time.Time
}

// readPair reads a certificate that is for a name and holds now.
func (s *Server) readPair(certFile, keyFile, host string) (pair, bool) {
	cert, err := os.ReadFile(certFile) //nolint:gosec // the agent's and the edge's own
	if err != nil {
		return pair{}, false
	}
	key, err := os.ReadFile(keyFile) //nolint:gosec // as above
	if err != nil {
		return pair{}, false
	}
	both, err := tls.X509KeyPair(cert, key)
	if err != nil || both.Leaf == nil || both.Leaf.VerifyHostname(host) != nil || s.now().After(both.Leaf.NotAfter) || both.Leaf.NotBefore.After(s.now()) {
		return pair{}, false
	}
	return pair{cert, key, both.Leaf.NotAfter}, true
}

// fromEdge returns the edge's newest certificate for a name.
func (s *Server) fromEdge(host string) (best pair, found bool) {
	list, _ := filepath.Glob(filepath.Join(s.path(edgeCertificates), "*", host, host+".crt"))
	for _, f := range list {
		if p, ok := s.readPair(f, f[:len(f)-len(".crt")]+".key", host); ok && (!found || p.until.After(best.until)) {
			best, found = p, true
		}
	}
	return best, found
}

// certificate gives the mail server the edge's certificate for its name, or one of
// its own making until there is one. trusted says that it is the edge's.
func (s *Server) certificate(todo sysfile.Todo, host string) (trusted bool, err error) {
	p, trusted := s.fromEdge(host)
	if !trusted {
		have, ok := s.readPair(s.path(certFile), s.path(keyFile), host)
		if ok {
			// It may be the edge's from before, whose files were lost.
			return !ownMaking(have.cert), nil
		}
		if p, err = s.make(host); err != nil {
			return false, err
		}
	}
	if have, err := os.ReadFile(s.path(certFile)); err == nil && bytes.Equal(have, p.cert) {
		if key, err := os.ReadFile(s.path(keyFile)); err == nil && bytes.Equal(key, p.key) {
			return trusted, nil
		}
	}
	if err := todo.Add(reloadBoth); err != nil {
		return trusted, err
	}
	if err := sysfile.Write(s.path(keyFile), p.key, 0o600); err != nil {
		return trusted, err
	}
	return trusted, sysfile.Write(s.path(certFile), p.cert, 0o644)
}

// Renewed reports whether the edge has another certificate for the server's name
// than the mail server. Then the next Ensure takes it.
func (s *Server) Renewed(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.fromEdge(host)
	if !ok {
		return false
	}
	if have, err := os.ReadFile(s.path(certFile)); err == nil && bytes.Equal(have, p.cert) {
		return false
	}
	s.last = ""
	return true
}

// maker is the name in certificates of the server's own making.
const maker = "Innkeeper, until there is a certificate"

func ownMaking(cert []byte) bool {
	b, _ := pem.Decode(cert)
	if b == nil {
		return false
	}
	c, err := x509.ParseCertificate(b.Bytes)
	return err == nil && len(c.Issuer.Organization) == 1 && c.Issuer.Organization[0] == maker
}

func (s *Server) make(host string) (pair, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return pair{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return pair{}, err
	}
	now := s.now()
	c := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: host, Organization: []string{maker}}, DNSNames: []string{host},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		return pair{}, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return pair{}, err
	}
	return pair{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), until: c.NotAfter,
	}, nil
}
