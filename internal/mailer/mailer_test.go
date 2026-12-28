// SPDX-License-Identifier: AGPL-3.0-only

package mailer_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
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

// TestThread: emails about one thing share a name, in what they are called and in what they answer.
func TestThread(t *testing.T) {
	r := mailertest.New(t, false)
	for range 2 {
		if err := through(r).Send(t.Context(), mailer.Email{To: "olive@example.org", Subject: "s", Text: "t", At: at, Thread: "a-long-name", Person: true}); err != nil {
			t.Fatal(err)
		}
	}
	one, two := r.Emails()[0].Header, r.Emails()[1].Header
	if a, b := one.Get("Message-ID"), two.Get("Message-ID"); a == b || !strings.HasSuffix(a, ".a-long-name@example.com>") || !strings.HasSuffix(b, ".a-long-name@example.com>") {
		t.Errorf("they are %s and %s", a, b)
	}
	if one.Get("References") != "<a-long-name@example.com>" || one.Get("Auto-Submitted") != "" {
		t.Errorf("the first has %v", one)
	}
}

// TestFiles: an email from a host to its customer, with a file.
func TestFiles(t *testing.T) {
	r := mailertest.New(t, false)
	file := bytes.Repeat([]byte{0, 1, 2, 250, '.', '\r', '\n'}, 100)
	if err := through(r).Send(t.Context(), mailer.Email{
		To: "olive@example.org", Subject: "Invoice", Text: "Hello, é.\n", At: at, From: "Adas\r\nBcc: x Hosting é", ReplyTo: "Ada <bills@ada.example>",
		Files: []mailer.File{{Name: "Rechnung \"é\".pdf", Type: "application/pdf", Data: file}},
	}); err != nil {
		t.Fatal(err)
	}
	e := r.Emails()[0]
	from, err := e.Header.AddressList("From")
	if err != nil || from[0].Name != "Adas Bcc: x Hosting é" || from[0].Address != "panel@example.com" || e.Header.Get("Reply-To") != "<bills@ada.example>" || e.Header.Get("Bcc") != "" {
		t.Errorf("it is from %v (%v), and answers go to %q", from, err, e.Header.Get("Reply-To"))
	}
	kind, params, err := mime.ParseMediaType(e.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/mixed" {
		t.Fatalf("it is %q (%v)", kind, err)
	}
	parts := multipart.NewReader(strings.NewReader(e.Text), params["boundary"])
	text, err := parts.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(text); string(got) != "Hello, é.\r\n" && string(got) != "Hello, é.\n" {
		t.Errorf("its text is %q", got)
	}
	with, err := parts.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if with.FileName() != "Rechnung \"é\".pdf" || with.Header.Get("Content-Type") != "application/pdf" {
		t.Errorf("the file is %q, %q", with.FileName(), with.Header.Get("Content-Type"))
	}
	if got, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, with)); err != nil || !bytes.Equal(got, file) {
		t.Errorf("the file has %d bytes, and should have %d (%v)", len(got), len(file), err)
	}
	if err := through(r).Send(t.Context(), mailer.Email{To: "olive@example.org", ReplyTo: "nobody\r\nBcc: x"}); err == nil || !strings.Contains(err.Error(), "could not be written") {
		t.Errorf("answers to a line break: %v", err)
	}
}

// listen returns a listener on a port that does not end in 465: there, TLS begins at once, and
// the words are others.
func listen(t *testing.T) (l net.Listener, port int) {
	t.Helper()
	for {
		l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test's
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		if port := l.Addr().(*net.TCPAddr).Port; port%1000 != 465 { //nolint:forcetypeassert // it is one
			return l, port
		}
	}
}

func TestSendFails(t *testing.T) {
	_, quiet := listen(t)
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
			r.Port = quiet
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
	cut, port := listen(t)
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
	r := mailer.Relay{Host: "localhost", Port: port, Sender: "panel@example.com", Name: "h"}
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
