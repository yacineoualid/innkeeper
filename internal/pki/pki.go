// SPDX-License-Identifier: AGPL-3.0-only

// Package pki is the control plane's internal certificate authority and the
// node side of it (ADR-0012): the CA itself, node and server certificates,
// key fingerprints, and join tokens. It does no I/O.
//
// Every key is ECDSA P-256.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"time"

	"github.com/google/uuid"
)

const (
	// CALifetime is how long the CA certificate is valid.
	CALifetime = 10 * 365 * 24 * time.Hour
	// NodeLifetime is how long a node certificate is valid.
	NodeLifetime = 30 * 24 * time.Hour
	// ServerLifetime is how long the agent listener's certificate is valid.
	ServerLifetime = 90 * 24 * time.Hour

	// clockSkew backdates certificates so a node whose clock is a little
	// behind accepts them.
	clockSkew = 5 * time.Minute

	nodeURIPrefix = "urn:innkeeper:node:"
)

// CA is the internal certificate authority.
type CA struct {
	Cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// NewCA makes a CA with a new key.
func NewCA(now time.Time) (*CA, error) {
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Innkeeper internal CA"},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(CALifetime),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("make the CA certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{Cert: cert, key: key}, nil
}

// LoadCA returns the CA from its certificate and its PKCS #8 private key,
// both DER.
func LoadCA(certDER, keyDER []byte) (*CA, error) {
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, fmt.Errorf("read the CA certificate: %w", err)
	}
	key, err := ParseKey(keyDER)
	if err != nil {
		return nil, fmt.Errorf("read the CA key: %w", err)
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return nil, errors.New("the CA key does not match the CA certificate")
	}
	return &CA{Cert: cert, key: key}, nil
}

// ParseKey reads an ECDSA key from PKCS #8 DER.
func ParseKey(der []byte) (*ecdsa.PrivateKey, error) {
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("the key is not an ECDSA key")
	}
	return key, nil
}

// KeyDER returns the CA's private key as PKCS #8 DER, for sealing.
func (ca *CA) KeyDER() ([]byte, error) { return x509.MarshalPKCS8PrivateKey(ca.key) }

// Fingerprint returns the SHA-256 of the CA's public key, in hex. Join
// tokens carry it so a new node can recognise the CA.
func (ca *CA) Fingerprint() string { return Fingerprint(ca.Cert) }

// Fingerprint returns the SHA-256 of cert's public key (its
// SubjectPublicKeyInfo), in lowercase hex.
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

// SignNode checks a node's certificate signing request and returns a client
// certificate for the node, valid for lifetime (at most until the CA
// expires).
func (ca *CA) SignNode(csrDER []byte, node uuid.UUID, now time.Time, lifetime time.Duration) (*x509.Certificate, error) {
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		return nil, fmt.Errorf("read the certificate request: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("the certificate request is not signed by its key: %w", err)
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("the certificate request must be for an ECDSA P-256 key")
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: node.String()},
		URIs:         []*url.URL{NodeURI(node)},
		NotBefore:    now.Add(-clockSkew),
		NotAfter:     ca.notAfter(now.Add(lifetime)),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	return ca.sign(tmpl, pub)
}

// ServerCertificate makes a key and a server certificate for the agent
// listener, valid for hosts (names or IP addresses). The chain includes the
// CA, so a joining node can find the key it pins.
func (ca *CA) ServerCertificate(hosts []string, now time.Time, lifetime time.Duration) (*tls.Certificate, error) {
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Innkeeper agent listener"},
		NotBefore:    now.Add(-clockSkew),
		NotAfter:     ca.notAfter(now.Add(lifetime)),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else if h != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	cert, err := ca.sign(tmpl, &key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{
		Certificate: [][]byte{cert.Raw, ca.Cert.Raw},
		PrivateKey:  key,
		Leaf:        cert,
	}, nil
}

// Pool returns a certificate pool holding only the CA.
func (ca *CA) Pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(ca.Cert)
	return p
}

func (ca *CA) sign(tmpl *x509.Certificate, pub *ecdsa.PublicKey) (*x509.Certificate, error) {
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, pub, ca.key)
	if err != nil {
		return nil, fmt.Errorf("sign the certificate: %w", err)
	}
	return x509.ParseCertificate(der)
}

func (ca *CA) notAfter(t time.Time) time.Time {
	if t.After(ca.Cert.NotAfter) {
		return ca.Cert.NotAfter
	}
	return t
}

// NodeURI is the URI that names a node in its certificate.
func NodeURI(node uuid.UUID) *url.URL {
	u, _ := url.Parse(nodeURIPrefix + node.String())
	return u
}

// NodeID returns the node a certificate was issued to, if it is a node
// certificate.
func NodeID(cert *x509.Certificate) (uuid.UUID, bool) {
	if len(cert.URIs) != 1 {
		return uuid.UUID{}, false
	}
	s := cert.URIs[0].String()
	if len(s) <= len(nodeURIPrefix) || s[:len(nodeURIPrefix)] != nodeURIPrefix {
		return uuid.UUID{}, false
	}
	id, err := uuid.Parse(s[len(nodeURIPrefix):])
	return id, err == nil
}

// Serial returns a certificate's serial number in lowercase hex.
func Serial(cert *x509.Certificate) string { return cert.SerialNumber.Text(16) }

// NewKey makes an ECDSA P-256 key.
func NewKey() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// CertificateRequest makes a DER certificate signing request for key.
func CertificateRequest(key *ecdsa.PrivateKey, name string) ([]byte, error) {
	return x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: name},
	}, key)
}

func randomSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
}
