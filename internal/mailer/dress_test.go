// SPDX-License-Identifier: AGPL-3.0-only

package mailer

import (
	"mime"
	"mime/multipart"
	"net/mail"
	"regexp"
	"strings"
	"testing"
	"time"
)

var blue = &Look{
	Name: "nord & Co", Light: Paint{Ground: "#1D4F6E", On: "#FFFFFF", Link: "#1D4F6E"}, Dark: Paint{Ground: "#3D6E8F", On: "#FFFFFF", Link: "#6A9CBE"},
}

// plain is the page without tags and styles, a line for each block.
func plain(page string) string {
	page = regexp.MustCompile(`(?s)<head>.*</head>`).ReplaceAllString(page, "")
	page = regexp.MustCompile(`</(p|li|tr)>|<br>`).ReplaceAllString(page, "\n")
	page = regexp.MustCompile(`</t[hd]>`).ReplaceAllString(page, " ")
	page = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(page, "")
	var out []string
	for _, l := range strings.Split(page, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func TestPage(t *testing.T) {
	m := Email{
		Subject: "Your bill <1>", Language: "de",
		Text: "Hello,\n\nhere is it. Two things:\n- one, at https://a.example/x.\n- two & three\n\nPlease transfer:\n\n  To: Ada\n  IBAN: DE12 3456\n\n" +
			"Or pay it here: https://pay.example/p?a=1&b=2\n\nRoot can do it with:\n\n    sudo do --it\n\nAll of them: https://pay.example/p?a=1&b=2\n\nAda\n\nYou get this because.\nChange it: https://a.example/me\n",
		Foot:   "You get this because.\nChange it: https://a.example/me\n",
		Button: Button{Label: "Pay €5", URL: "https://pay.example/p?a=1&b=2"},
	}
	page := blue.page(m)
	want := `N nord &amp; Co
Hello,
here is it. Two things:
one, at https://a.example/x.
two &amp; three
Please transfer:
To Ada
IBAN DE12 3456
Or pay it here.
Pay €5
Root can do it with:
sudo do --it
All of them: https://pay.example/p?a=1&amp;b=2
Ada
You get this because.
Change it: https://a.example/me`
	if got := plain(page); got != want {
		t.Errorf("it says\n%s\nwant\n%s", got, want)
	}
	for _, part := range []string{
		`<html lang="de">`, `<title>Your bill &lt;1&gt;</title>`, `<a class="b" href="https://pay.example/p?a=1&amp;b=2"`, `background:#1D4F6E`, `.b{background:#3D6E8F!important`,
		`<a class="a" href="https://a.example/x"`,
	} {
		if !strings.Contains(page, part) {
			t.Errorf("it lacks %s:\n%s", part, page)
		}
	}
	// Nothing is loaded: who reads it tells nobody.
	if found := regexp.MustCompile(`(?i)<(img|link|script|iframe|object)|url\(|@import|\bsrc=|background=`).FindString(page); found != "" {
		t.Errorf("it has %s", found)
	}
}

// TestAsks: a button is made only of an address of ours with which a paragraph ends.
func TestAsks(t *testing.T) {
	const ours = "https://panel.example.com"
	for _, tc := range []struct{ name, language, text, want string }{
		{"alone", "en", "Look:\n\nhttps://panel.example.com/a\n\nBye", "Open it https://panel.example.com/a"},
		{"at the end of a sentence", "de", "Hier steht es: https://panel.example.com/a.\n", "Öffnen https://panel.example.com/a"},
		{"in a sentence", "en", "Your account at https://panel.example.com is deleted.\n", " "},
		{"of somebody else", "en", "Look: https://evil.example/a\n", " "},
		{"that looks like ours", "en", "Look: https://panel.example.com.evil.example/a\n", " "},
		{"in no known language", "", "Look: https://panel.example.com/a\n", " "},
		{"in the foot", "en", "Nothing here.\n\nChange it: https://panel.example.com/me\n", " "},
	} {
		b := Email{Language: tc.language, Text: tc.text, Foot: "Change it: https://panel.example.com/me\n"}.Asks(ours)
		if got := b.Label + " " + b.URL; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestForms: with a look, an email has both forms, also beside files, and the plain one is as before.
func TestForms(t *testing.T) {
	r := Relay{Sender: "panel@example.com"}
	m := Email{To: "a@example.org", Subject: "x", Text: "Grüße\n", At: time.Unix(0, 0), Look: blue}
	for _, files := range [][]File{nil, {{Name: "a.pdf", Type: "application/pdf", Data: []byte("%PDF")}}} {
		m.Files = files
		b, err := r.write(m)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := mail.ReadMessage(strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		kind, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		parts := multipart.NewReader(msg.Body, params["boundary"])
		if files != nil {
			if kind != "multipart/mixed" {
				t.Fatalf("with a file it is %s", kind)
			}
			p, err := parts.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			kind, params, _ = mime.ParseMediaType(p.Header.Get("Content-Type"))
			parts = multipart.NewReader(p, params["boundary"])
		}
		if kind != "multipart/alternative" {
			t.Fatalf("it is %s", kind)
		}
		var kinds []string
		for p, err := parts.NextPart(); err == nil; p, err = parts.NextPart() {
			kinds = append(kinds, p.Header.Get("Content-Type"))
		}
		if got := strings.Join(kinds, ", "); got != "text/plain; charset=utf-8, text/html; charset=utf-8" {
			t.Errorf("the forms are %s", got)
		}
	}
}
