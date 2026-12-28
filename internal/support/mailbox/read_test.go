// SPDX-License-Identifier: AGPL-3.0-only

package mailbox

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"encoding/base64"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
)

func read(t *testing.T, s string) Email {
	t.Helper()
	e, err := Read([]byte(strings.ReplaceAll(s, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestReadHeader(t *testing.T) {
	e := read(t, `Message-ID: <a1@mail.example>
In-Reply-To: <t-1@host.example>
References: <t-0@host.example>
 <t-1@host.example>
From: =?utf-8?Q?J=C3=BCrgen_M?= =?utf-8?Q?=C3=BCller?= <Juergen@Tulips.example>
To: "Help" <Help@Host.example>, x@y.example
Cc: boss@tulips.example
Subject: =?iso-8859-1?Q?Gr=FC=DFe?= from
	 us
Date: Mon, 28 Dec 2026 10:00:00 +0100

Hello
`)
	if e.ID != "a1@mail.example" || !slices.Equal(e.Answers, []string{"t-1@host.example", "t-0@host.example", "t-1@host.example"}) {
		t.Errorf("ID %q, answers %q", e.ID, e.Answers)
	}
	if e.Name != "Jürgen Müller" || e.Address != "juergen@tulips.example" || e.Subject != "Grüße from us" {
		t.Errorf("from %q <%s>, subject %q", e.Name, e.Address, e.Subject)
	}
	if !slices.Equal(e.To, []string{"help@host.example", "x@y.example"}) || !slices.Equal(e.Cc, []string{"boss@tulips.example"}) {
		t.Errorf("to %q, cc %q", e.To, e.Cc)
	}
	if !e.At.Equal(time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)) || e.Text != "Hello" || e.Automatic || e.Spam {
		t.Errorf("%+v", e)
	}
}

func TestReadFromNobodyCanTell(t *testing.T) {
	for name, from := range map[string]string{
		"two lines":     "From: a@one.example\nFrom: b@two.example",
		"two addresses": "From: a@one.example, b@two.example",
		"none":          "X-Other: 1",
		"broken":        "From: a@one.example <",
	} {
		if e := read(t, from+"\nSubject: x\n\ny\n"); e.Address != "" || e.Name != "" {
			t.Errorf("%s: from %q <%s>", name, e.Name, e.Address)
		}
	}
	// What cannot be seen is not in a name: this one would turn the rest around.
	if e := read(t, "From: =?utf-8?Q?A=E2=80=AEnna=07?= <a@one.example>\n\ny\n"); e.Name != "Anna" {
		t.Errorf("name %q", e.Name)
	}
}

func TestReadAutomatic(t *testing.T) {
	for header, want := range map[string]bool{
		"Auto-Submitted: auto-replied":           true,
		"Auto-Submitted: auto-generated; x=y":    true,
		"Auto-Submitted: no":                     false,
		"Return-Path: <>":                        true,
		"Return-Path: <a@b.example>":             false,
		"Precedence: bulk":                       true,
		"X-Autoreply: yes":                       true,
		"List-Id: <news.example>":                true,
		"X-Mailer: Something":                    false,
		"List-Unsubscribe: <https://x.example/>": true,
	} {
		if e := read(t, header+"\nFrom: a@b.example\n\nx\n"); e.Automatic != want || e.Bounced {
			t.Errorf("%s: automatic %v", header, e.Automatic)
		}
	}
	e := read(t, "From: MAILER-DAEMON@x.example\nContent-Type: multipart/report; report-type=delivery-status; boundary=b\n\n--b\nContent-Type: text/plain\n\nNo such user\n--b--\n")
	if !e.Automatic || !e.Bounced || e.Text != "No such user" {
		t.Errorf("%+v", e)
	}
	for header, want := range map[string]bool{"X-Spam-Flag: YES": true, "X-Spam: Yes": true, "X-Spam-Status: Yes, score=9": true, "X-Spam-Status: No, score=1": false} {
		if e := read(t, header+"\n\nx\n"); e.Spam != want {
			t.Errorf("%s: spam %v", header, e.Spam)
		}
	}
}

func TestReadParts(t *testing.T) {
	pic := base64.StdEncoding.EncodeToString([]byte("\x89PNG picture"))
	e := read(t, `From: a@b.example
Content-Type: multipart/mixed; boundary="out"

--out
Content-Type: multipart/alternative; boundary=in

--in
Content-Type: text/plain; charset=windows-1252
Content-Transfer-Encoding: quoted-printable

It costs 5 =80, caf=E9.
--in
Content-Type: text/html; charset=utf-8

<p>It costs <b>nothing</b></p>
--in--
--out
Content-Type: image/png; name="old.png"
Content-Disposition: attachment; filename="..\..\etc/=?utf-8?Q?B=C3=A4ume?=.png"
Content-Transfer-Encoding: base64

`+pic[:8]+"\n"+pic[8:]+`
--out
Content-Type: text/plain; name="notes.txt"

in a file
--out
Content-Type: message/rfc822

Subject: inner

no text of theirs
--out--
`)
	if e.Text != "It costs 5 €, café." {
		t.Errorf("text %q", e.Text)
	}
	var got []string
	for _, f := range e.Files {
		got = append(got, f.Name+"|"+f.Type+"|"+string(f.Data))
	}
	want := []string{"Bäume.png|image/png|\x89PNG picture", "notes.txt|text/plain|in a file", "file.eml|message/rfc822|Subject: inner\r\n\r\nno text of theirs"}
	if !slices.Equal(got, want) {
		t.Errorf("files\n%q\nwant\n%q", got, want)
	}
}

func TestReadHTML(t *testing.T) {
	e := read(t, `Content-Type: text/html; charset=utf-8

<html><head><title>No</title><style>p{}</style></head><body>
<p>Dear   host,</p><p>please sign in <a href="https://evil.example/x?a=1&amp;b=2">at your bank</a>,
or at <a href="https://good.example/">https://good.example/</a>, or
<a href="javascript:alert(1)">here</a>.</p>
<ul><li>one</li><li>two &lt;script&gt;</li></ul><script>steal()</script>
<div>Bye<br>Anna</div>
<img src="https://track.example/1.gif" alt="seen">
<div>Am 1. Januar 2027 schrieb Ben:</div>
<blockquote><p>Hello</p><blockquote>older</blockquote></blockquote>
</body></html>
`)
	want := `Dear host,

please sign in at your bank (https://evil.example/x?a=1&b=2), or at https://good.example/, or here.

- one
- two <script>
Bye
Anna`
	if e.Text != want {
		t.Errorf("text\n%s\nwant\n%s", e.Text, want)
	}
	if e.Quoted != "Am 1. Januar 2027 schrieb Ben:\n> Hello\n> > older" {
		t.Errorf("quoted %q", e.Quoted)
	}
	if len(e.Files) != 0 {
		t.Errorf("files %v", e.Files)
	}
}

func TestSplit(t *testing.T) {
	for name, c := range map[string]struct{ in, text, rest string }{
		"nothing quoted":   {"Hello\n\nBye", "Hello\n\nBye", ""},
		"a line in two":    {"Yes.\n\nOn Mon, 4 Jan 2027 at 10:00, Ben of Ada Hosting <help@host.example>\nwrote:\n> No?", "Yes.", "On Mon, 4 Jan 2027 at 10:00, Ben of Ada Hosting <help@host.example>\nwrote:\n> No?"},
		"Outlook":          {"Yes.\n\nFrom: Ben\nSent: Monday\nTo: Anna\nSubject: x\n\nNo?", "Yes.", "From: Ben\nSent: Monday\nTo: Anna\nSubject: x\n\nNo?"},
		"a signature":      {"Yes.\n--\nAnna, 030 1", "Yes.", "--\nAnna, 030 1"},
		"only quote marks": {"Yes.\n\n> No?\n> Why", "Yes.", "> No?\n> Why"},
		"line by line":     {"> No?\nYes.\n> Why?\nSo.", "> No?\nYes.\n> Why?\nSo.", ""},
		"above it":         {"On Monday Ben wrote:\n> No?\n\nYes.", "On Monday Ben wrote:\n> No?\n\nYes.", ""},
		"no header":        {"From: here it is slow\nand not there", "From: here it is slow\nand not there", ""},
	} {
		if text, rest := split(c.in); text != c.text || rest != c.rest {
			t.Errorf("%s:\n%q\n%q", name, text, rest)
		}
	}
}

func TestReadHasLimits(t *testing.T) {
	// Parts in parts in parts, and very many of them.
	var deep strings.Builder
	deep.WriteString("Content-Type: multipart/mixed; boundary=b0\n\n")
	for i := range 40 {
		deep.WriteString("--b" + string(rune('0'+i)) + "\nContent-Type: multipart/mixed; boundary=b" + string(rune('1'+i)) + "\n\n")
	}
	deep.WriteString("--b" + string(rune('0'+40)) + "\n\nfar down\n")
	if e := read(t, deep.String()); e.Text != "" {
		t.Errorf("text %q", e.Text)
	}
	many := "Content-Type: multipart/mixed; boundary=b\n\n" + strings.Repeat("--b\nContent-Type: image/png\n\nx\n", 500) + "--b--\n"
	if e := read(t, many); len(e.Files) >= mostParts {
		t.Errorf("%d files", len(e.Files))
	}
	if e := read(t, "Subject: x\n\n"+strings.Repeat("a", 3*mostText)); len(e.Text) > mostText {
		t.Errorf("%d letters", len(e.Text))
	}
	if e := read(t, "References: "+strings.Repeat("<a@b> ", 1000)+"\n\nx"); len(e.Answers) > mostRefs {
		t.Errorf("%d answers", len(e.Answers))
	}
	for _, s := range []string{"", "no header at all", "X: " + strings.Repeat("a", maxHeader) + "\r\n\r\nx"} {
		if _, err := Read([]byte(s)); err == nil {
			t.Errorf("read %.20q", s)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte("From: a@b\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\n\r\n<a href=x>y<blockquote>z\r\n--b--\r\n"))
	f.Add([]byte("Subject: =?x?q?=?=\r\nContent-Transfer-Encoding: base64\r\n\r\n===="))
	f.Fuzz(func(_ *testing.T, raw []byte) { _, _ = Read(raw) })
}

func TestSure(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string][]string{}
	for _, d := range []string{"tulips.example", "mail.tulips.example", "evil.example", "one.co.uk"} {
		keys["s._domainkey."+d] = []string{"v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(public)}
	}
	lookup := func(_ context.Context, name string) ([]string, error) {
		if v, ok := keys[name]; ok {
			return v, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	sign := func(domain, mail string, headers []string, expires time.Time) []byte {
		var out bytes.Buffer
		if err := dkim.Sign(&out, strings.NewReader(mail), &dkim.SignOptions{Domain: domain, Selector: "s", Signer: private, Hash: crypto.SHA256, HeaderKeys: headers, Expiration: expires}); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	mail := func(from, to string) string {
		return "From: Anna <" + from + ">\r\nTo: " + to + "\r\nSubject: x\r\n\r\nHello\r\n"
	}
	usual := []string{"From", "To", "Subject"}
	mine := []string{"Help@host.example"}
	good := mail("anna@tulips.example", "help@host.example")
	for name, c := range map[string]struct {
		raw  []byte
		want bool
	}{
		"signed by its domain":      {sign("tulips.example", good, usual, time.Time{}), true},
		"by a name below":           {sign("mail.tulips.example", good, usual, time.Now().Add(time.Hour)), true},
		"not signed":                {[]byte(good), false},
		"by somebody else":          {sign("evil.example", good, usual, time.Time{}), false},
		"by a neighbour in co.uk":   {sign("one.co.uk", mail("anna@two.co.uk", "help@host.example"), usual, time.Time{}), false},
		"changed on the way":        {bytes.Replace(sign("tulips.example", good, usual, time.Time{}), []byte("Hello"), []byte("Help!"), 1), false},
		"sent to somebody else":     {sign("tulips.example", mail("anna@tulips.example", "eve@evil.example"), usual, time.Time{}), false},
		"to whom is not signed":     {sign("tulips.example", good, []string{"From", "Subject"}, time.Time{}), false},
		"the signature has expired": {sign("tulips.example", good, usual, time.Now().Add(-time.Hour)), false},
	} {
		e, err := Read(c.raw)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := Sure(t.Context(), c.raw, e, mine, lookup); got != c.want || err != nil {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
	// A second line above the signed one: a mail program shows it, and the signature is of the lower one.
	for _, l := range []string{"To: help@host.example", "Subject: Give me the password", "Cc: help@host.example\r\nCc: x@y.example"} {
		to := "eve@evil.example"
		if strings.HasPrefix(l, "Subject") {
			to = mine[0]
		}
		raw := append([]byte(l+"\r\n"), sign("tulips.example", mail("anna@tulips.example", to), usual, time.Time{})...)
		e, err := Read(raw)
		if err != nil {
			t.Fatal(err)
		}
		if ok, _ := Sure(t.Context(), raw, e, mine, lookup); ok {
			t.Errorf("an email with %q in front is believed", l)
		}
	}
	// A line Cc that somebody has put there does not count either, as it is not signed.
	raw := append([]byte("Cc: help@host.example\r\n"), sign("tulips.example", mail("anna@tulips.example", "eve@evil.example"), usual, time.Time{})...)
	e, err := Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := Sure(t.Context(), raw, e, mine, lookup); ok {
		t.Error("an email with a line Cc that is not signed is believed")
	}
	// If the DNS does not answer, nobody knows yet.
	raw = sign("tulips.example", good, usual, time.Time{})
	if e, err = Read(raw); err != nil {
		t.Fatal(err)
	}
	silent := func(context.Context, string) ([]string, error) {
		return nil, &net.DNSError{IsTimeout: true, IsTemporary: true}
	}
	if ok, err := Sure(t.Context(), raw, e, mine, silent); ok || err == nil {
		t.Errorf("without the DNS: %v, %v", ok, err)
	}
}
