// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// TestWebmail: with webmail, Dovecot and Postfix have doors on the loopback, and the panel
// can open mailboxes for some hours (ADR-0039).
func TestWebmail(t *testing.T) {
	s := newServer(t, noble)
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	want := someSettings()
	ensure := func() {
		t.Helper()
		now = now.Add(time.Minute) // it believes what it saw a moment ago
		if err := s.Ensure(t.Context(), want); err != nil && !errors.As(err, new(NoCertificateError)) {
			t.Fatal(err)
		}
	}
	ensure()
	s.run.take()
	if c := s.read(t, dovecotFile); !strings.Contains(c, "protocols = imap pop3 lmtp\n") || !strings.Contains(c, "    address = 127.0.0.1\n    port = 0\n") || strings.Contains(c, "managesieve") || strings.Contains(s.read(t, masterFile), ":10587") {
		t.Errorf("without webmail:\n%s", c)
	}
	// Nothing is opened where there is no webmail, and that is no error.
	if _, _, err := s.Open(t.Context(), "anna@example.com", now.Add(time.Hour)); err != nil || s.read(t, openedPasswords) != "anna@example.com:"+strings.SplitN(s.read(t, openedPasswords), ":", 3)[1]+"::::::allow_nets=127.0.0.1\n" {
		t.Errorf("opened %q, %v", s.read(t, openedPasswords), err)
	}
	if err := os.Remove(s.path(openedState)); err != nil {
		t.Fatal(err)
	}

	want.Webmail = true
	ensure()
	if got := s.run.take(); !strings.HasPrefix(got, "apt-get update -q\napt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold dovecot-managesieved\n") || !strings.Contains(got, "systemctl restart dovecot.service") {
		t.Errorf("ran\n%s", got)
	}
	c := s.read(t, dovecotFile)
	for _, part := range []string{
		"protocols = imap pop3 lmtp sieve\n", "    address = 127.0.0.1\n    port = 143\n", "service managesieve-login {\n  inet_listener sieve {\n    address = 127.0.0.1\n    port = 4190\n", "args = username_format=%Lu /etc/dovecot/innkeeper/passwords.panel\n",
		"sieve = file:~/own-rules;active=~/own-rules.active\n", "sieve_max_redirects = 0\n", "  unix_listener anvil-auth-penalty {\n    mode = 0\n", "sieve_extensions = -reject -enotify -editheader\n",
	} {
		if !strings.Contains(c, part) {
			t.Errorf("Dovecot's settings lack %q", part)
		}
	}
	if m := s.read(t, masterFile); !strings.Contains(m, "\n127.0.0.1:10587") || !strings.Contains(m, "  -o smtpd_tls_auth_only=no\n  -o smtpd_relay_restrictions=permit_sasl_authenticated,reject\n") {
		t.Errorf("Postfix's programs:\n%s", m)
	}

	id, password, err := s.Open(t.Context(), "anna@example.com", now.Add(8*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(password))
	line := "anna@example.com:{SHA256}" + base64.StdEncoding.EncodeToString(sum[:]) + "::::::allow_nets=127.0.0.1\n"
	if got := s.read(t, openedPasswords); got != line || s.owners[openedPasswords] != "root:dovecot" || strings.Contains(s.read(t, openedState), password) {
		t.Errorf("Dovecot reads %q of %s", got, s.owners[openedPasswords])
	}
	if _, _, err := s.Open(t.Context(), "gone@example.com", now.Add(9*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// It stays when the settings are written again, for mailboxes that there are.
	ensure()
	if got := s.read(t, openedPasswords); got != line {
		t.Errorf("after new settings, Dovecot reads %q", got)
	}
	// Dovecot takes one for each mailbox, so whoever opens it as well gets the same, and once
	// one of them may not any longer, nobody has it.
	if _, again, err := s.Open(t.Context(), "anna@example.com", now.Add(10*time.Hour)); err != nil || again != password || strings.Count(s.read(t, openedPasswords), "anna@") != 1 {
		t.Errorf("opened twice: the same password %t, %q, %v", again == password, s.read(t, openedPasswords), err)
	}
	if err := s.Close(t.Context(), id); err != nil || strings.Contains(s.read(t, openedPasswords), "anna") {
		t.Errorf("closed: %q, %v", s.read(t, openedPasswords), err)
	}
	if _, next, err := s.Open(t.Context(), "anna@example.com", now.Add(8*time.Hour)); err != nil || next == password {
		t.Errorf("opened after that: the same password %t, %v", next == password, err)
	}
	// After a start of the agent's, nobody knows the password that it had.
	s.panel = nil
	if _, _, err := s.Open(t.Context(), "anna@example.com", now.Add(8*time.Hour)); err != nil || strings.Count(s.read(t, openedState), "anna@") != 1 {
		t.Errorf("after a start: %q, %v", s.read(t, openedState), err)
	}
	now = now.Add(9 * time.Hour)
	if err := s.Close(t.Context(), ""); err != nil || s.read(t, openedPasswords) != "" {
		t.Errorf("after its time: %q, %v", s.read(t, openedPasswords), err)
	}
	for range maxOpened {
		if _, _, err := s.Open(t.Context(), "anna@example.com", now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Open(t.Context(), "anna@example.com", now.Add(time.Hour)); !errors.Is(err, ErrTooManyOpen) {
		t.Errorf("one more: %v", err)
	}
}
