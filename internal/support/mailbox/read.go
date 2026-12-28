// SPDX-License-Identifier: AGPL-3.0-only

package mailbox

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
)

const (
	// Largest is how large an email may be: files for 25 MB, as they travel.
	Largest = 36 << 20
	// deepest and mostParts bound how an email is put together, and mostText what is read of
	// its words.
	deepest   = 10
	mostParts = 100
	mostText  = 1 << 20
	mostRefs  = 50
	maxHeader = 256 << 10
	maxName   = 100
)

// Email is one that somebody has sent, as far as it is of interest.
type Email struct {
	// ID is its name, without the brackets, and Answers are the names of those that it answers.
	ID      string
	Answers []string
	// Name and Address are from the line From, which anybody can write.
	Name, Address string
	// To and Cc are the addresses there.
	To, Cc  []string
	Subject string
	At      time.Time
	// Text is what they wrote, and Quoted what they repeat from before, or a signature.
	Text, Quoted string
	Files        []File
	// Automatic says that no person has written it, and Bounced that it says that another one
	// did not arrive.
	Automatic, Bounced bool
	// Spam says that the mailbox's own server takes it for that.
	Spam bool
	// doubled says that a line is there twice that may be there once (RFC 5322, 3.6). A signature
	// is of the lower one, and a mail program shows the upper one.
	doubled bool
}

// File is one that came with an email. What it is called and what it is said to be, its sender
// chose.
type File struct {
	Name, Type string
	Data       []byte
}

var errHeader = errors.New("this is no email: it has no header that can be read")

// Read reads an email as it came.
func Read(raw []byte) (Email, error) {
	head := raw
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		head = raw[:i]
	}
	if len(head) > maxHeader {
		return Email{}, errHeader
	}
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Email{}, errHeader
	}
	var e Email
	h := textproto.MIMEHeader(m.Header)
	e.header(h)
	r := reading{}
	r.part(h, m.Body, 0)
	text := r.plain.String()
	if strings.TrimSpace(text) == "" {
		text = r.html.String()
	}
	e.Text, e.Quoted = split(tidy(text))
	e.Files = r.files
	return e, nil
}

func (e *Email) header(h textproto.MIMEHeader) {
	if ids := names(h.Get("Message-Id")); len(ids) > 0 {
		e.ID = ids[0]
	}
	for _, k := range []string{"In-Reply-To", "References"} {
		for _, id := range names(strings.Join(h.Values(k), " ")) {
			if len(e.Answers) < mostRefs {
				e.Answers = append(e.Answers, id)
			}
		}
	}
	// With several lines From, nobody knows which one a mail program shows.
	if from := h.Values("From"); len(from) == 1 {
		if all, err := addresses.ParseList(from[0]); err == nil && len(all) == 1 {
			e.Address, e.Name = strings.ToLower(all[0].Address), line(all[0].Name, maxName)
		}
	}
	e.To, e.Cc = list(h.Get("To")), list(h.Get("Cc"))
	for _, k := range once {
		e.doubled = e.doubled || len(h.Values(k)) > 1
	}
	e.Subject = line(decode(h.Get("Subject")), 300)
	if at, err := mail.ParseDate(h.Get("Date")); err == nil {
		e.At = at
	}
	kind, params, _ := mime.ParseMediaType(h.Get("Content-Type"))
	is := func(key string, words ...string) bool {
		v := strings.ToLower(strings.TrimSpace(h.Get(key)))
		for _, w := range words {
			if strings.HasPrefix(v, w) {
				return true
			}
		}
		return false
	}
	e.Bounced = kind == "multipart/report" && params["report-type"] == "delivery-status"
	auto := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted")))
	e.Automatic = e.Bounced || auto != "" && !strings.HasPrefix(auto, "no") || strings.TrimSpace(h.Get("Return-Path")) == "<>" || is("Precedence", "bulk", "junk", "list", "auto_reply") ||
		h.Get("X-Autoreply") != "" || h.Get("X-Autorespond") != "" || h.Get("List-Id") != "" || h.Get("List-Unsubscribe") != ""
	e.Spam = is("X-Spam-Flag", "yes") || is("X-Spam", "yes") || is("X-Spam-Status", "yes")
}

// once are the lines that an email has once at most, as far as anything here depends on them.
var once = []string{"From", "Sender", "To", "Cc", "Subject", "Date", "Message-Id", "In-Reply-To", "References", "Content-Type", "Content-Transfer-Encoding", "Mime-Version"}

// list returns the addresses in a line such as To.
func list(s string) (out []string) {
	all, err := addresses.ParseList(s)
	if err != nil {
		return nil
	}
	for _, a := range all[:min(len(all), 100)] {
		out = append(out, strings.ToLower(a.Address))
	}
	return out
}

// names returns the names of emails in a line such as "<a@b> <c@d>".
func names(s string) (out []string) {
	for {
		_, rest, ok := strings.Cut(s, "<")
		if !ok {
			return out
		}
		id, after, ok := strings.Cut(rest, ">")
		if !ok {
			return out
		}
		if id = strings.TrimSpace(id); id != "" && len(id) <= 500 && !strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			out = append(out, id)
		}
		s = after
	}
}

var (
	wordDecoder = &mime.WordDecoder{CharsetReader: charset}
	addresses   = &mail.AddressParser{WordDecoder: wordDecoder}
)

// charset reads text in another character set. One that nobody knows is read as if it were UTF-8.
func charset(name string, in io.Reader) (io.Reader, error) {
	enc, err := htmlindex.Get(strings.TrimSpace(name))
	if err != nil {
		return in, nil //nolint:nilerr // as it says above
	}
	return enc.NewDecoder().Reader(in), nil
}

func decode(s string) string {
	if out, err := wordDecoder.DecodeHeader(s); err == nil {
		return out
	}
	return s
}

// line makes a line of something that a stranger wrote: what cannot be seen is left out, such as what
// turns the direction of writing.
func line(s string, most int) string {
	s = strings.Join(strings.FieldsFunc(clean(s), unicode.IsSpace), " ")
	if r := []rune(s); len(r) > most {
		s = strings.TrimSpace(string(r[:most])) + "…"
	}
	return s
}

// clean leaves out what cannot be seen, but for spaces and the ends of lines.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == 0xAD || r == utf8.RuneError:
			return -1
		case r == 0x200D || unicode.IsPrint(r) || unicode.IsSpace(r): // one joins emoji
			return r
		}
		return -1
	}, strings.ToValidUTF8(s, "\uFFFD"))
}

// reading is an email that is being taken apart.
type reading struct {
	plain, html strings.Builder
	files       []File
	parts       int
}

// part reads a part, and those in it. What cannot be read is left out: the email as it came is kept.
func (r *reading) part(h textproto.MIMEHeader, body io.Reader, depth int) {
	if r.parts++; r.parts > mostParts || depth > deepest {
		return
	}
	kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil && kind == "" {
		kind = "text/plain"
	}
	if strings.HasPrefix(kind, "multipart/") && params["boundary"] != "" {
		parts := multipart.NewReader(body, params["boundary"])
		// Of several forms of the same, the plain one counts, and HTML if there is none.
		for r.parts <= mostParts {
			p, err := parts.NextRawPart()
			if err != nil {
				return
			}
			r.part(p.Header, p, depth+1)
		}
		return
	}
	disposition, about, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	name := decode(about["filename"])
	if name == "" {
		name = decode(params["name"])
	}
	body = transferred(h.Get("Content-Transfer-Encoding"), body)
	if isText := kind == "text/plain" || kind == "text/html"; isText && disposition != "attachment" && name == "" {
		in, _ := charset(params["charset"], body)
		text, _ := io.ReadAll(io.LimitReader(in, mostText))
		if kind == "text/html" {
			r.html.WriteString(textOf(bytes.NewReader(text)) + "\n")
		} else if r.plain.Len() < mostText {
			r.plain.Write(text)
			r.plain.WriteByte('\n')
		}
		return
	}
	data, err := io.ReadAll(body)
	if err != nil && len(data) == 0 {
		return
	}
	r.files = append(r.files, File{Name: fileName(name, kind), Type: kind, Data: data})
}

// transferred undoes how a part travels. In base64, what is no letter of it is left out.
func transferred(how string, body io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(how)) {
	case "quoted-printable":
		return quotedprintable.NewReader(body)
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &letters{bufio.NewReader(body)})
	}
	return body
}

// letters passes on the letters of base64 alone.
type letters struct{ from *bufio.Reader }

func (l *letters) Read(p []byte) (int, error) {
	for {
		n, err := l.from.Read(p)
		kept := 0
		for _, c := range p[:n] {
			if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=' {
				p[kept] = c
				kept++
			}
		}
		if kept > 0 || err != nil {
			return kept, err
		}
	}
}

// fileName makes a name of what the sender calls a file: without folders, and with an ending.
func fileName(name, kind string) string {
	name = line(path.Base(strings.ReplaceAll(clean(name), `\`, "/")), 150)
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/<>:"|?*`, r) {
			return '_'
		}
		return r
	}, strings.TrimLeft(name, ". "))
	if name != "" {
		return name
	}
	ending := ""
	switch kind {
	case "message/rfc822":
		ending = ".eml"
	default:
		if all, _ := mime.ExtensionsByType(kind); len(all) > 0 {
			ending = all[0]
		}
	}
	return "file" + ending
}

func (e Email) String() string {
	return fmt.Sprintf("%s <%s>: %s", e.Name, e.Address, e.Subject)
}
