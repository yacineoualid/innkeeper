// SPDX-License-Identifier: AGPL-3.0-only

package pki_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/pki"
)

var now = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func newCA(t *testing.T) *pki.CA {
	t.Helper()
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func TestCARoundTrip(t *testing.T) {
	ca := newCA(t)
	if !ca.Cert.IsCA || ca.Cert.NotAfter.Sub(now) != pki.CALifetime {
		t.Errorf("CA certificate: IsCA %v, valid until %v", ca.Cert.IsCA, ca.Cert.NotAfter)
	}
	keyDER, err := ca.KeyDER()
	if err != nil {
		t.Fatal(err)
	}
	again, err := pki.LoadCA(ca.Cert.Raw, keyDER)
	if err != nil || again.Fingerprint() != ca.Fingerprint() || len(ca.Fingerprint()) != 64 {
		t.Fatalf("LoadCA: %v, fingerprint %s", err, ca.Fingerprint())
	}
	otherKey, _ := newCA(t).KeyDER()
	if _, err := pki.LoadCA(ca.Cert.Raw, otherKey); err == nil {
		t.Error("LoadCA accepted a key that does not match")
	}
}

func TestSignNode(t *testing.T) {
	ca := newCA(t)
	key, _ := pki.NewKey()
	csr, err := pki.CertificateRequest(key, "web1")
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	cert, err := ca.SignNode(csr, id, now, pki.NodeLifetime)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := pki.NodeID(cert); !ok || got != id {
		t.Errorf("NodeID = %v, %v; want %v", got, ok, id)
	}
	if !cert.NotAfter.Equal(now.Add(pki.NodeLifetime)) || len(pki.Serial(cert)) < 16 {
		t.Errorf("certificate: until %v, serial %s", cert.NotAfter, pki.Serial(cert))
	}
	if _, err := cert.Verify(x509.VerifyOptions{
		Roots: ca.Pool(), CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		t.Errorf("node certificate does not verify as a client: %v", err)
	}
	if _, err := cert.Verify(x509.VerifyOptions{
		Roots: ca.Pool(), CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err == nil {
		t.Error("node certificate verifies as a server")
	}

	long, _ := ca.SignNode(csr, id, now, 20*pki.CALifetime)
	if long.NotAfter.After(ca.Cert.NotAfter) {
		t.Error("a node certificate outlives the CA")
	}

	rsaLike, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	p384, _ := pki.CertificateRequest(rsaLike, "web1")
	if _, err := ca.SignNode(p384, id, now, pki.NodeLifetime); err == nil {
		t.Error("a P-384 request was signed")
	}
	broken := append([]byte(nil), csr...)
	broken[len(broken)-5] ^= 0xff
	if _, err := ca.SignNode(broken, id, now, pki.NodeLifetime); err == nil {
		t.Error("a request with a bad signature was signed")
	}
}

func TestNodeIDNeedsANodeURI(t *testing.T) {
	ca := newCA(t)
	srv, err := ca.ServerCertificate([]string{"localhost"}, now, pki.ServerLifetime)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pki.NodeID(srv.Leaf); ok {
		t.Error("a server certificate has a node ID")
	}
}

func TestJoinToken(t *testing.T) {
	ca := newCA(t)
	secret := base64.RawURLEncoding.EncodeToString(make([]byte, pki.SecretSize))
	tok := pki.JoinToken{Address: "panel.example.com:8444", Secret: secret, CAFingerprint: ca.Fingerprint()}
	text := tok.String()
	if !strings.HasPrefix(text, "ikjoin_") {
		t.Fatalf("token text %q", text)
	}
	got, err := pki.ParseJoinToken("  " + text[:40] + "\n" + text[40:] + " ")
	if err != nil || got != tok {
		t.Fatalf("ParseJoinToken = %+v, %v", got, err)
	}

	bad := []string{
		"",
		"ikjoin_",
		"ikjoin_!!!",
		"other_" + text[len("ikjoin_"):],
		pki.JoinToken{Address: "no-port", Secret: secret, CAFingerprint: ca.Fingerprint()}.String(),
		pki.JoinToken{Address: "h:8444", Secret: "short", CAFingerprint: ca.Fingerprint()}.String(),
		pki.JoinToken{Address: "h:8444", Secret: secret, CAFingerprint: "abc"}.String(),
	}
	for _, s := range bad {
		if _, err := pki.ParseJoinToken(s); err == nil {
			t.Errorf("ParseJoinToken(%q) accepted it", s)
		}
	}
	future := "ikjoin_" + base64.RawURLEncoding.EncodeToString([]byte(`{"v":2}`))
	if _, err := pki.ParseJoinToken(future); err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Errorf("a newer format: %v", err)
	}
}

// serve runs a TLS server with cert on a loopback port and returns its
// address.
func serve(t *testing.T, cert *tls.Certificate) string {
	t.Helper()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.(*tls.Conn).Handshake()
			_ = c.Close()
		}
	}()
	return l.Addr().String()
}

func dial(addr string, cfg *tls.Config) error {
	d := tls.Dialer{Config: cfg}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := d.DialContext(ctx, "tcp", addr)
	if err == nil {
		_ = c.Close()
	}
	return err
}

func TestPinnedTLSConfig(t *testing.T) {
	ca := newCA(t)
	cert, err := ca.ServerCertificate([]string{"localhost", "127.0.0.1"}, time.Now(), pki.ServerLifetime)
	if err != nil {
		t.Fatal(err)
	}
	addr := serve(t, cert)
	_, port, _ := net.SplitHostPort(addr)
	secret := base64.RawURLEncoding.EncodeToString(make([]byte, pki.SecretSize))

	good := pki.JoinToken{Address: "127.0.0.1:" + port, Secret: secret, CAFingerprint: ca.Fingerprint()}
	if err := dial(addr, good.PinnedTLSConfig()); err != nil {
		t.Errorf("pinned dial: %v", err)
	}
	byName := pki.JoinToken{Address: "localhost:" + port, Secret: secret, CAFingerprint: ca.Fingerprint()}
	if err := dial(addr, byName.PinnedTLSConfig()); err != nil {
		t.Errorf("pinned dial by name: %v", err)
	}

	otherCA := pki.JoinToken{Address: good.Address, Secret: secret, CAFingerprint: newCA(t).Fingerprint()}
	if err := dial(addr, otherCA.PinnedTLSConfig()); err == nil {
		t.Error("a server from another CA was accepted")
	}
	wrongHost := pki.JoinToken{Address: "panel.example.com:" + port, Secret: secret, CAFingerprint: ca.Fingerprint()}
	if err := dial(addr, wrongHost.PinnedTLSConfig()); err == nil {
		t.Error("a certificate for another host was accepted")
	}

	// A server that presents the CA it pins, but a leaf signed by another
	// key, is refused.
	impostor := newCA(t)
	fake, _ := impostor.ServerCertificate([]string{"127.0.0.1"}, time.Now(), pki.ServerLifetime)
	fake.Certificate = [][]byte{fake.Certificate[0], ca.Cert.Raw}
	fakeAddr := serve(t, fake)
	_, fakePort, _ := net.SplitHostPort(fakeAddr)
	tok := pki.JoinToken{Address: "127.0.0.1:" + fakePort, Secret: secret, CAFingerprint: ca.Fingerprint()}
	if err := dial(fakeAddr, tok.PinnedTLSConfig()); err == nil {
		t.Error("a leaf not signed by the pinned CA was accepted")
	}
}
