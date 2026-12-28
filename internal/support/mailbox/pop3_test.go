// SPDX-License-Identifier: AGPL-3.0-only

package mailbox

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/support/mailbox/mailboxtest"
)

// certificate makes one for 127.0.0.1, or for another name.
func certificate(t *testing.T, name string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	if ip := net.ParseIP(name); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func started(t *testing.T, s *mailboxtest.Server) Account {
	t.Helper()
	cert, roots := certificate(t, "127.0.0.1")
	s.User, s.Password = "help@host.example", "se cret"
	s.Start(t, cert)
	return Account{Host: "127.0.0.1", Port: s.Port(), User: s.User, Password: s.Password, Roots: roots}
}

func TestVisit(t *testing.T) {
	var s mailboxtest.Server
	a := started(t, &s)
	first := "Subject: One\r\n\r\nHello\r\n.\r\n..two dots\r\n"
	s.Put(first)
	s.Put("Subject: Two\r\n\r\nx\r\n")
	v, err := Open(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	all, err := v.List()
	if err != nil || len(all) != 2 || all[0].UID != "uid-1" || all[1].Number != 2 || all[0].Size != int64(len(first)) {
		t.Fatalf("list: %+v, %v", all, err)
	}
	raw, err := v.Fetch(all[0])
	if err != nil || string(raw) != first {
		t.Errorf("fetched %q, %v", raw, err)
	}
	if err := v.Delete(all[0]); err != nil {
		t.Fatal(err)
	}
	if err := v.Done(); err != nil {
		t.Fatal(err)
	}
	if left := s.Left(); !slices.Equal(left, []string{"uid-2"}) {
		t.Errorf("left: %v", left)
	}
	// Without a good end, nothing is deleted.
	if v, err = Open(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if err := v.Delete(Entry{Number: 1}); err != nil {
		t.Fatal(err)
	}
	v.Close()
	if left := s.Left(); len(left) != 1 {
		t.Errorf("deleted without a good end: %v", left)
	}
}

func TestOpenRefuses(t *testing.T) {
	good, roots := certificate(t, "127.0.0.1")
	other, otherRoots := certificate(t, "pop.elsewhere.example")
	for name, c := range map[string]struct {
		server *mailboxtest.Server
		cert   tls.Certificate
		roots  *x509.CertPool
		change func(*Account)
		want   string
		final  bool
	}{
		"wrong password":      {cert: good, roots: roots, change: func(a *Account) { a.Password = "x" }, want: "did not let us in with this user name and password: [AUTH] Invalid credentials.", final: true},
		"no encryption":       {server: &mailboxtest.Server{NoTLS: true}, cert: good, roots: roots, want: "offers no encryption on port", final: true},
		"another name":        {cert: other, roots: otherRoots, want: "The certificate is not for the name 127.0.0.1", final: true},
		"nobody vouches":      {cert: good, roots: otherRoots, want: "The certificate of 127.0.0.1 is not valid", final: true},
		"a command in a name": {cert: good, roots: roots, change: func(a *Account) { a.User = "x\r\nDELE 1" }, want: "on one line each", final: true},
		"somebody is there": {server: &mailboxtest.Server{Says: func(c string) string {
			if strings.HasPrefix(c, "PASS") {
				return "-ERR [IN-USE] the mailbox is locked\r\n"
			}
			return ""
		}}, cert: good, roots: roots, want: "[IN-USE] the mailbox is locked."},
	} {
		t.Run(name, func(t *testing.T) {
			s := c.server
			if s == nil {
				s = &mailboxtest.Server{}
			}
			s.User, s.Password = "u", "secret-word"
			s.Start(t, c.cert)
			a := Account{Host: "127.0.0.1", Port: s.Port(), User: "u", Password: "secret-word", Roots: c.roots}
			if c.change != nil {
				c.change(&a)
			}
			_, err := Open(t.Context(), a)
			var e *Error
			if !errors.As(err, &e) || !strings.Contains(e.Reason, c.want) || e.Final != c.final {
				t.Errorf("error: %+v", err)
			}
			// Nobody without encryption gets the password.
			for _, said := range s.Commands() {
				if strings.Contains(said, "secret-word") {
					t.Errorf("the server heard %q", said)
				}
			}
		})
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if _, err := Open(t.Context(), Account{Host: "127.0.0.1", Port: port}); err == nil || !strings.Contains(err.Error(), "Nothing listens") {
		t.Errorf("nobody there: %v", err)
	}
}

// What came in clear, before the encryption, does not count as an answer after it.
func TestNothingBeforeEncryption(t *testing.T) {
	s := mailboxtest.Server{Early: "\r\n+OK\r\n+OK"}
	a := started(t, &s)
	a.Password = "wrong"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := Open(ctx, a); err == nil || !strings.Contains(err.Error(), "Invalid credentials") {
		t.Errorf("took answers that came in clear: %v", err)
	}
}

func TestTooMuch(t *testing.T) {
	var s mailboxtest.Server
	s.Says = func(c string) string {
		if c == "RETR 1" {
			return "+OK\r\n" + strings.Repeat("a line that is long enough\r\n", 1000) + ".\r\n"
		}
		return ""
	}
	a := started(t, &s)
	s.Put("x")
	v, err := Open(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if _, err := v.Fetch(Entry{Number: 1, Size: 10}); err == nil || !strings.Contains(err.Error(), "more than it said") {
		t.Errorf("error: %v", err)
	}
}

func TestListLeavesOutNonsense(t *testing.T) {
	var s mailboxtest.Server
	s.Says = func(c string) string {
		switch c {
		case "LIST":
			return "+OK\r\n1 10\r\nx y\r\n2 20\r\n3\r\n.\r\n"
		case "UIDL":
			return "+OK\r\n1 a\r\n2 \r\n3 c\r\n4 d\r\n.\r\n"
		}
		return ""
	}
	v, err := Open(t.Context(), started(t, &s))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if all, err := v.List(); err != nil || len(all) != 1 || all[0] != (Entry{Number: 1, UID: "a", Size: 10}) {
		t.Errorf("list: %+v, %v", all, err)
	}
}

func TestOpenEndsWithContext(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0") // It takes connections, and says nothing.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	begun := time.Now()
	_, err = Open(ctx, Account{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(begun) > 5*time.Second {
		t.Errorf("after %s: %v", time.Since(begun), err)
	}
}
