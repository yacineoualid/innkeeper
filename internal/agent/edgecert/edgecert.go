// SPDX-License-Identifier: AGPL-3.0-only

// Package edgecert has the certificates that the edge got, for the other programs of a node
// that are reached at its name: the mail server, and FTP.
package edgecert

import (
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
)

// dir is where the edge keeps its certificates: a folder for each authority, and in it one
// for each name.
const dir = "var/lib/innkeeper/edge/caddy/certificates"

// Pair is a certificate with its key, as in files.
type Pair struct {
	Cert, Key []byte
	Until     time.Time
}

// Read reads a certificate that is for a name and holds now.
func Read(certFile, keyFile, host string, now time.Time) (Pair, bool) {
	cert, err := os.ReadFile(certFile) //nolint:gosec // the agent's and the edge's own
	if err != nil {
		return Pair{}, false
	}
	key, err := os.ReadFile(keyFile) //nolint:gosec // as above
	if err != nil {
		return Pair{}, false
	}
	both, err := tls.X509KeyPair(cert, key)
	if err != nil || both.Leaf == nil || both.Leaf.VerifyHostname(host) != nil || now.After(both.Leaf.NotAfter) || both.Leaf.NotBefore.After(now) {
		return Pair{}, false
	}
	return Pair{cert, key, both.Leaf.NotAfter}, true
}

// Find returns the edge's newest certificate for a name. root is the node's, "/" but in
// tests.
func Find(root, host string, now time.Time) (best Pair, found bool) {
	list, _ := filepath.Glob(filepath.Join(root, dir, "*", host, host+".crt"))
	for _, f := range list {
		if p, ok := Read(f, f[:len(f)-len(".crt")]+".key", host, now); ok && (!found || p.Until.After(best.Until)) {
			best, found = p, true
		}
	}
	return best, found
}

// maker is the name in certificates of the node's own making.
const maker = "Innkeeper, until there is a certificate"

// Made reports whether Make made a certificate.
func Made(cert []byte) bool {
	b, _ := pem.Decode(cert)
	if b == nil {
		return false
	}
	c, err := x509.ParseCertificate(b.Bytes)
	return err == nil && len(c.Issuer.Organization) == 1 && c.Issuer.Organization[0] == maker
}

// Make makes a certificate that nobody trusts, for a program that needs one to begin.
func Make(host string, now time.Time) (Pair, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return Pair{}, err
	}
	c := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: host, Organization: []string{maker}}, DNSNames: []string{host},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		return Pair{}, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return Pair{}, err
	}
	return Pair{
		Cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		Key:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), Until: c.NotAfter,
	}, nil
}
