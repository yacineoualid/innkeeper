// SPDX-License-Identifier: AGPL-3.0-only

package mailer_test

import (
	"context"
	"errors"
	"mime"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/mailer/mailertest"
)

func through(r *mailertest.Relay) mailer.Relay {
	return mailer.Relay{Host: "localhost", Port: r.Port, Sender: "panel@example.com", User: r.How().User, Password: r.How().Password, Name: "host1.example.com", Roots: r.Roots}
}

var at = time.Date(2026, 12, 23, 8, 0, 1, 0, time.UTC)

func TestSend(t *testing.T) {
	text := "Hello,\n\n.a dot first, é, and a line that is longer than those of an email may be: " + strings.Repeat("long ", 40) + "\n"
	for name, change := range map[string]func(*mailertest.How){
		"STARTTLS":          func(*mailertest.How) {},
		"LOGIN only":        func(r *mailertest.How) { r.Ways = "LOGIN" },
		"without a sign-in": func(r *mailertest.How) { r.User, r.Password = "", "" },
		"TLS at once":       nil,
	} {
		r := mailertest.New(t, change == nil)
		if change != nil {
			r.Set(change)
		}
		if err := through(r).Send(t.Context(), mailer.Email{To: "olive@example.org", Subject: "Backups: é\r\nBcc: x", Text: text, At: at}); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := r.Emails()
		if len(got) != 1 {
			t.Fatalf("%s: %d emails", name, len(got))
		}
		e := got[0]
		subject, _ := (&mime.WordDecoder{}).DecodeHeader(e.Header.Get("Subject"))
		if e.From != "panel@example.com" || e.To != "olive@example.org" || e.Text != text || subject != "Backups: é\r\nBcc: x" || e.Header.Get("Bcc") != "" {
			t.Errorf("%s: %+v, subject %q", name, e, subject)
		}
		for h, want := range map[string]string{
			"From": `"Innkeeper" <panel@example.com>`, "To": "<olive@example.org>", "Date": "Wed, 23 Dec 2026 08:00:01 +0000",
			"Auto-Submitted": "auto-generated", "Content-Type": "text/plain; charset=utf-8",
		} {
			if e.Header.Get(h) != want {
				t.Errorf("%s: %s is %q", name, h, e.Header.Get(h))
			}
		}
		if id := e.Header.Get("Message-ID"); !strings.HasSuffix(id, "@example.com>") || len(id) < 40 {
			t.Errorf("%s: Message-ID %q", name, id)
		}
	}
}

func TestSendFails(t *testing.T) {
	// On a port that ends in 465, TLS begins at once, and the words are others.
	quiet, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test's
	for err == nil && strings.HasSuffix(quiet.Addr().String(), "465") {
		t.Cleanup(func() { _ = quiet.Close() })
		quiet, err = net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // as above
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = quiet.Close() })
	refuse := func(start, answer string) func(*mailertest.How, *mailer.Relay) {
		return func(s *mailertest.How, _ *mailer.Relay) { s.Refuse[start] = answer }
	}
	for name, tc := range map[string]struct {
		change  func(*mailertest.How, *mailer.Relay)
		want    string
		final   bool
		address string
	}{
		"a wrong password":     {func(_ *mailertest.How, r *mailer.Relay) { r.Password = "wrong" }, "localhost refused the user name or the password: 535 5.7.8 Authentication failed.", true, ""},
		"no encryption":        {func(s *mailertest.How, _ *mailer.Relay) { s.Plain = true }, "does not offer encryption", true, ""},
		"another authority":    {func(_ *mailertest.How, r *mailer.Relay) { r.Roots = nil }, "from an authority that this server does not trust", false, ""},
		"no such name":         {func(_ *mailertest.How, r *mailer.Relay) { r.Host = "relay.invalid" }, "could not be looked up", false, ""},
		"nothing there":        {func(_ *mailertest.How, r *mailer.Relay) { r.Port = 1 }, "Nothing listens at localhost:1.", false, ""},
		"no password asked":    {func(s *mailertest.How, _ *mailer.Relay) { s.User = "" }, "Leave both empty.", true, ""},
		"ways it does not do":  {func(s *mailertest.How, _ *mailer.Relay) { s.Ways = "XOAUTH2" }, "no way to sign in with a password (it offers XOAUTH2)", true, ""},
		"the sender":           {refuse("MAIL", "553 5.7.1 Not your address\x07"), "does not take emails from panel@example.com: 553 5.7.1 Not your address.", true, ""},
		"the address":          {refuse("RCPT", "550 5.1.1 No such user"), "refused the address olive@example.org: 550 5.1.1 No such user.", true, "olive@example.org"},
		"the address, for now": {refuse("RCPT", "451 4.7.1 Greylisted"), "451 4.7.1 Greylisted.", false, ""},
		"the email":            {refuse("DATA", "554 5.7.1 Spam"), "did not take the email: 554 5.7.1 Spam.", true, ""},
		"it says nothing": {func(_ *mailertest.How, r *mailer.Relay) {
			r.Port = quiet.Addr().(*net.TCPAddr).Port //nolint:forcetypeassert // it is one
		}, "did not greet this server in time. If it expects TLS from the start, use port 465.", false, ""},
	} {
		s := mailertest.New(t, false)
		r := through(s)
		s.Set(func(h *mailertest.How) { tc.change(h, &r) })
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		err := r.Send(ctx, mailer.Email{To: "olive@example.org", Subject: "x", Text: "x", At: at})
		cancel()
		var e *mailer.Error
		if !errors.As(err, &e) || !strings.Contains(e.Reason, tc.want) || e.Final != tc.final || e.Address != tc.address || strings.Contains(e.Reason, r.Password) && r.Password != "" {
			t.Errorf("%s: %+v (%v)", name, e, err)
		}
		if len(s.Emails()) != 0 {
			t.Errorf("%s: it was sent", name)
		}
	}
	// One that ends the connection, before and after TLS.
	cut, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test's
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cut.Close() })
	go func() {
		for {
			conn, err := cut.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("220 hello\r\n"))
			_, _ = conn.Read(make([]byte, 100))
			_, _ = conn.Write([]byte("250-hello\r\n250 STARTTLS\r\n"))
			_, _ = conn.Read(make([]byte, 10))
			_, _ = conn.Write([]byte("220 go on\r\n"))
			_ = conn.(*net.TCPConn).SetLinger(0) //nolint:forcetypeassert // it is one
			_ = conn.Close()
		}
	}()
	r := mailer.Relay{Host: "localhost", Port: cut.Addr().(*net.TCPAddr).Port, Sender: "panel@example.com", Name: "h"} //nolint:forcetypeassert // it is one
	if err := r.Send(t.Context(), mailer.Email{To: "olive@example.org"}); err == nil || err.Error() != "The connection to localhost could not be encrypted: connection reset by peer." {
		t.Errorf("cut off: %v", err)
	}
	// A certificate for another name, and a relay that is plain where TLS is
	// expected.
	s := mailertest.New(t, false, "relay.example.com")
	if err := through(s).Send(t.Context(), mailer.Email{To: "olive@example.org"}); err == nil || !strings.Contains(err.Error(), "is for another name (relay.example.com)") {
		t.Errorf("another name: %v", err)
	}
	s = mailertest.New(t, true)
	s.Set(func(h *mailertest.How) { h.Plain = true })
	if err := through(s).Send(t.Context(), mailer.Email{To: "olive@example.org"}); err == nil || !strings.Contains(err.Error(), "does not begin with TLS") {
		t.Errorf("no TLS: %v", err)
	}
	if err := through(s).Send(t.Context(), mailer.Email{To: "olive@example.org\r\nBcc: x@example.org"}); err == nil || !strings.Contains(err.Error(), "could not be written") {
		t.Errorf("an address with a line break: %v", err)
	}
}
