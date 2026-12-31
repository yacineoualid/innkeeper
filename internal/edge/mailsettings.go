// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	_ "embed" // the templates
	"fmt"
	htmltemplate "html/template"
	"io"
	"net/http"
	"net/mail"
	"strings"
	texttemplate "text/template"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// The settings of a domain's mail (ADR-0037, decision 14): for Thunderbird and
// others that ask by themselves, as a profile for iPhones and Macs, and as a page
// for whoever types them. None of it is secret, and nothing here knows which
// mailboxes there are.

var (
	mailFuncs = texttemplate.FuncMap{"xml": func(s string) string {
		var b strings.Builder
		_ = xmlEscape(&b, s)
		return b.String()
	}, "uuid": stableUUID}
	mailConfig  = texttemplate.Must(texttemplate.New("config").Funcs(mailFuncs).Parse(pageFile("mail-config.xml")))
	mailProfile = texttemplate.Must(texttemplate.New("profile").Funcs(mailFuncs).Parse(pageFile("mail-profile.xml")))
	mailPage    = htmltemplate.Must(htmltemplate.New("page").Parse(strings.Replace(pageFile("mail.html"), "{{css}}", pageFile("page.css")+pageFile("mail.css"), 1)))
	mailPolicy  = "default-src 'none'; style-src " + sourceHash(pageFile("page.css")+pageFile("mail.css")) + "; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

// mailAbout is what the templates know.
type mailAbout struct {
	*edgeapi.Mail
	Address, Problem string
}

// xmlEscape writes a text for XML, without what XML cannot have.
func xmlEscape(w io.Writer, s string) error {
	_, err := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;").WriteString(w, strings.Map(func(r rune) rune {
		if r < ' ' {
			return -1
		}
		return r
	}, s))
	return err
}

// stableUUID is always the same for the same thing: a second profile replaces the
// first one, and does not add a second account.
func stableUUID(of ...string) string {
	b := sha256.Sum256([]byte(strings.Join(of, "\x00")))
	b[6], b[8] = b[6]&0x0f|0x80, b[8]&0x3f|0x80 // a UUID of a kind of one's own (RFC 9562)
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16]))
}

// isOf says whether something is an address of a domain, and nothing else.
func isOf(address, domain string) bool {
	a, err := mail.ParseAddress(address)
	return err == nil && a.Name == "" && a.Address == address && strings.HasSuffix(strings.ToLower(address), "@"+domain) && len(address) <= 254
}

// serveMail answers at the name of a domain's settings.
func serveMail(w http.ResponseWriter, r *http.Request, m *edgeapi.Mail) error {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return nil
	}
	send := func(status int, kind string, t interface{ Execute(io.Writer, any) error }, about mailAbout) error {
		var b bytes.Buffer
		if err := t.Execute(&b, about); err != nil {
			return err
		}
		h.Set("Content-Type", kind)
		w.WriteHeader(status)
		if r.Method == http.MethodGet {
			_, _ = w.Write(b.Bytes())
		}
		return nil
	}
	page := func(status int, about mailAbout) error {
		h.Set("Content-Security-Policy", mailPolicy)
		h.Set("X-Robots-Tag", "noindex")
		return send(status, "text/html; charset=utf-8", mailPage, about)
	}
	about := mailAbout{Mail: m}
	switch r.URL.Path {
	case "/mail/config-v1.1.xml", "/.well-known/autoconfig/mail/config-v1.1.xml":
		return send(http.StatusOK, "text/xml; charset=utf-8", mailConfig, about)
	case "/":
		// The code for a phone in the panel leads here with the address in it.
		if a := r.URL.Query().Get("address"); isOf(a, m.Domain) {
			about.Address = strings.ToLower(a)
		}
		return page(http.StatusOK, about)
	case "/profile":
		about.Address = strings.TrimSpace(r.URL.Query().Get("address"))
		if !isOf(about.Address, m.Domain) {
			about.Problem = "Enter your whole address, such as anna@" + m.Domain + "."
			return page(http.StatusBadRequest, about)
		}
		about.Address = strings.ToLower(about.Address)
		h.Set("Content-Disposition", `attachment; filename="`+cmp.Or(m.Domain, "mail")+`.mobileconfig"`)
		return send(http.StatusOK, "application/x-apple-aspen-config", mailProfile, about)
	}
	about.Problem = "There is no such page. This is the way to your mailbox."
	return page(http.StatusNotFound, about)
}
