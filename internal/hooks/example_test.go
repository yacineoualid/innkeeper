// SPDX-License-Identifier: AGPL-3.0-only

package hooks

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	programv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1"
)

// certificate makes one for 127.0.0.1, in files as a program has them.
func certificate(t *testing.T) (cert *x509.Certificate, certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "receiver"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if cert, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(t.TempDir(), "cert.pem"), filepath.Join(t.TempDir(), "key.pem")
	for file, block := range map[string]*pem.Block{certFile: {Type: "CERTIFICATE", Bytes: der}, keyFile: {Type: "PRIVATE KEY", Bytes: secret}} {
		if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cert, certFile, keyFile
}

// TestReceiverExample has examples/programs/webhook.py hear of what happens, which goes by the words
// of Standard Webhooks and has nothing of ours in it.
func TestReceiverExample(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skip("python3 is not here")
	}
	h := newHarness(t)
	cert, certFile, keyFile := certificate(t)
	h.trust.AddCert(cert)
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", "127.0.0.1:0")
	h.ok(err)
	port := l.Addr().(*net.TCPAddr).Port //nolint:forcetypeassert // it is TCP
	h.ok(l.Close())
	made, err := h.s.CreateHook(h.ctx, &programv1.CreateHookRequest{Name: "Books", Url: fmt.Sprintf("https://127.0.0.1:%d/", port)})
	h.ok(err)

	// Innkeeper, as far as it asks for a bill.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ikp_x" || !strings.HasPrefix(r.URL.Path, "/api/v1/bills/") {
			t.Errorf("it asks for %s with %q", r.URL, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"details":{"invoice":{"number":"2027-7","customerName":"Tulips","owed":{"units":"0","decimals":2,"currency":"EUR"}}}}`))
	}))
	defer api.Close()
	c := exec.CommandContext(t.Context(), "python3", "-I", "../../examples/programs/webhook.py", strconv.Itoa(port)) //nolint:gosec // ours
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "WEBHOOK_SECRET=" + made.GetSecret(), "INNKEEPER_URL=" + api.URL, "INNKEEPER_KEY=ikp_x", "TLS_CERTIFICATE=" + certFile, "TLS_KEY=" + keyFile}
	out, err := c.StdoutPipe()
	h.ok(err)
	var wrong bytes.Buffer
	c.Stderr = &wrong
	h.ok(c.Start())
	// What it writes about faults is there to read only once it has ended.
	ends := sync.OnceValue(func() string { _, _ = c.Process.Kill(), c.Wait(); return wrong.String() })
	defer ends()
	said := make(chan string, 100)
	go func() {
		for lines := bufio.NewScanner(out); lines.Scan(); {
			said <- lines.Text()
		}
		close(said)
	}()
	hears := func(want string) {
		t.Helper()
		select {
		case got := <-said:
			if got != want {
				t.Errorf("it heard %q, want %q", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("it never heard %q: %s", want, ends())
		}
	}
	for range 100 {
		if conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp4", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	tulips := h.customer("Tulips")
	h.looks()
	hears("customer.created " + tulips.String())
	h.one(`INSERT INTO happenings (kind, subject_id) VALUES ('bill.settled', $1) RETURNING id`, tulips)
	h.looks()
	hears("bill.settled " + tulips.String() + ": 2027-7 of Tulips, paid")
	id := made.GetHook().GetId()
	// The same again: it takes it, and does nothing.
	again, err := h.s.SendAgain(h.ctx, &programv1.SendAgainRequest{Id: h.sent(id)[0].GetId()})
	if err != nil || again.GetDelivery().GetStatus() != http.StatusNoContent {
		t.Errorf("once more: %v, %v", again, err)
	}
	// For a day, it need not know the new secret. And it does not believe what was sent long ago.
	_, err = h.s.NewHookSecret(h.ctx, &programv1.NewHookSecretRequest{Id: id})
	h.ok(err)
	try := func() uint32 {
		t.Helper()
		res, err := h.s.TryHook(h.ctx, &programv1.TryHookRequest{Id: id})
		h.ok(err)
		return res.GetDelivery().GetStatus()
	}
	if got := try(); got != http.StatusNoContent {
		t.Errorf("with both secrets: %d", got)
	}
	h.now = h.now.Add(-time.Hour)
	if got := try(); got != http.StatusUnauthorized {
		t.Errorf("what was sent an hour ago: %d", got)
	}
	h.now = h.now.Add(time.Hour)
	_, err = h.s.NewHookSecret(h.ctx, &programv1.NewHookSecretRequest{Id: id})
	h.ok(err)
	if got := try(); got != http.StatusUnauthorized {
		t.Errorf("with a secret that it does not know: %d", got)
	}
	h.ok(c.Process.Kill())
	for line := range said {
		if !strings.HasPrefix(line, "trial ") {
			t.Errorf("then it heard %q", line)
		}
	}
	if words := ends(); words != "" {
		t.Errorf("it says %s", words)
	}
}
