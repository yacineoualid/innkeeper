// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// foreignCert is a certificate from elsewhere, as cPanel's archives have them:
// the key first.
func foreignCert(t *testing.T, until time.Time, names ...string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Old CA"}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: until,
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})) + string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func issuerAt(t *testing.T, c Config, host string) (string, error) {
	t.Helper()
	d := tls.Dialer{Config: &tls.Config{ServerName: host, InsecureSkipVerify: true}} //nolint:gosec // the test looks at the certificate itself
	conn, err := d.DialContext(t.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.HTTPSPort)))
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	return conn.(*tls.Conn).ConnectionState().PeerCertificates[0].Issuer.CommonName, nil //nolint:forcetypeassert // tls.Dialer's
}

// TestBrought has an edge that runs use a certificate from another server.
func TestBrought(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	backend := httptest.NewServer(http.NotFoundHandler())
	defer backend.Close()
	to := strings.TrimPrefix(backend.URL, "http://")
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	c, done := startEdge(ctx, t, dir)
	api := edgeapi.NewClient(c.Control)
	if err := api.PutRoutes(ctx, []Route{{Host: "example.com", Backend: to}, {Host: "www.example.com", Redirect: "example.com"}, {Host: "shop.example.com", Backend: to}, {Host: "own.test", Backend: to}}); err != nil {
		t.Fatal(err)
	}
	old := foreignCert(t, time.Now().Add(60*24*time.Hour), "example.com", "www.example.com", "cpanel.example.com")
	if err := api.Bring(ctx, edgeapi.Brought{Owner: "anna", PEM: old}); err != nil {
		t.Fatal(err)
	}
	if err := api.Bring(ctx, edgeapi.Brought{Owner: "anna", PEM: foreignCert(t, time.Now().Add(30*24*time.Hour), "*.example.com")}); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]edgeapi.Brought{
		"soon over": {Owner: "anna", PEM: foreignCert(t, time.Now().Add(6*24*time.Hour), "example.com")}, "nobody's": {PEM: old},
		"without a key": {Owner: "anna", PEM: old[strings.Index(old, "-----BEGIN CERT"):]}, "no certificate": {Owner: "anna", PEM: "x"},
	} {
		if err := api.Bring(ctx, bad); err == nil {
			t.Errorf("a certificate that is %s was taken", name)
		}
	}
	look := func(c Config) {
		t.Helper()
		for host, want := range map[string]string{"example.com": "Old CA", "www.example.com": "Old CA", "shop.example.com": "Old CA", "own.test": "Caddy Local Authority - ECC Intermediate"} {
			if got, err := issuerAt(t, c, host); err != nil || got != want {
				t.Errorf("%s has a certificate of %q, %v", host, got, err)
			}
		}
		// It is not given out for what is no site.
		if got, err := issuerAt(t, c, "cpanel.example.com"); err == nil {
			t.Errorf("a host that is no site has a certificate of %q", got)
		}
	}
	look(c)
	certs, err := api.Certificates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	has := edgeapi.HaveCertificate(certs)
	if !has("example.com") || !has("www.example.com") || !has("shop.example.com") || strings.Contains(strings.Join(hostsOf(certs), " "), "cpanel") {
		t.Errorf("the certificates are %+v", certs)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "caddy", "brought", "*"))
	for _, f := range files {
		if fi, err := os.Stat(f); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", f, fi, err)
		}
	}
	if len(files) != 2 {
		t.Errorf("there are %d files", len(files))
	}

	// It is there after a restart, and goes with its project.
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run: %v", err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	c, _ = startEdge(ctx, t, dir)
	api = edgeapi.NewClient(c.Control)
	look(c)
	if err := api.ForgetBrought(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	look(c)
	if err := api.ForgetBrought(ctx, "anna"); err != nil {
		t.Fatal(err)
	}
	if got, err := issuerAt(t, c, "example.com"); err != nil || got == "Old CA" {
		t.Errorf("after its project went: %q, %v", got, err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "caddy", "brought", "*")); len(files) != 0 {
		t.Errorf("%q are left", files)
	}
}

func hostsOf(certs []edgeapi.Certificate) (out []string) {
	for _, c := range certs {
		out = append(out, c.Host)
	}
	return out
}

// TestBroughtEnds uses each certificate until a week before its end, and of two
// the one that is good for longer.
func TestBroughtEnds(t *testing.T) {
	now, day := time.Now(), 24*time.Hour
	var b brought
	dir := t.TempDir()
	for _, days := range []int{20, 40} {
		if err := b.put(dir, edgeapi.Brought{Owner: "anna", PEM: foreignCert(t, now.Add(time.Duration(days)*day), "a.example.com", "example.com")}, now); err != nil {
			t.Fatal(err)
		}
	}
	left := func(at time.Time) int {
		if c := b.find(dir, "example.com", at); c != nil {
			return int(c.Leaf.NotAfter.Sub(now).Round(day) / day)
		}
		return 0
	}
	if a, z, over := left(now), left(now.Add(32*day)), left(now.Add(34*day)); a != 40 || z != 40 || over != 0 {
		t.Errorf("%d, %d, %d", a, z, over)
	}
	all := func(string) bool { return true }
	if n := len(b.list(dir, all, now)); n != 4 {
		t.Errorf("%d in the list", n)
	}
	// Those that are over go with the next one that comes.
	if err := b.put(dir, edgeapi.Brought{Owner: "bob", PEM: foreignCert(t, now.Add(90*day), "bob.example.com")}, now.Add(50*day)); err != nil {
		t.Fatal(err)
	}
	if len(b.byFile) != 1 || len(b.byName) != 1 {
		t.Errorf("%d files, %d names", len(b.byFile), len(b.byName))
	}
	if err := os.WriteFile(filepath.Join(dir, "brought", "x.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := brought{}
	if again.find(dir, "bob.example.com", now) == nil {
		t.Error("a file that is damaged hides the others")
	}
}
