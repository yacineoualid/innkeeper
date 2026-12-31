// SPDX-License-Identifier: AGPL-3.0-only

package visit

import (
	"context"
	"crypto/tls"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	// maxPage is how much of a page is read. Those who wrote it may be hostile.
	maxPage = 512 << 10
	// maxAddress is how long an address may be.
	maxAddress = 2000
	// maxHops is how often a first page may lead on, such as to its language.
	maxHops = 3
	// saysSomething is how many letters a page has to have for people to see something without its scripts.
	saysSomething = 60
)

// Face is how a site can be shown small (ADR-0079).
type Face struct {
	// Page is where its first page is, after it has led on; empty if there is none that people can see.
	Page string
	// Framed says that a page of another site may show it in a frame, and that there is something to see without
	// its scripts.
	Framed bool
	// Image is the picture that the page names for links to it, and Icon its icon; empty if it names none, or one
	// that is not on the site's own domains.
	Image, Icon string
	// Color is the colour that it names for the browser around it, such as #2f6276.
	Color string
}

// Look asks for a host's first page, as Site does, and reads how the site can be shown. own says which hosts are the
// site's: it goes nowhere else, and keeps no address elsewhere.
func Look(ctx context.Context, address, host string, own func(host string) bool) (*Face, error) {
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > maxHops || r.URL.Scheme != "https" || r.URL.Port() != "" || !own(strings.ToLower(r.URL.Hostname())) {
				return http.ErrUseLastResponse
			}
			return nil
		},
		Transport: &http.Transport{
			DisableKeepAlives: true, MaxResponseHeaderBytes: maxHeader,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				return d.DialContext(ctx, network, address)
			},
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: true, //nolint:gosec // as in Site
				VerifyConnection:   func(cs tls.ConnectionState) error { return checkLeaf(cs, cs.ServerName, time.Now()) },
			},
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Innkeeper-Check/1.0")
	req.Header.Set("Accept", "text/html")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || kind != "text/html" && kind != "application/xhtml+xml" || resp.StatusCode != http.StatusOK || len(resp.Request.URL.String()) > maxAddress {
		return &Face{}, nil
	}
	f := &Face{Page: resp.Request.URL.String()}
	says := f.read(io.LimitReader(resp.Body, maxPage), resp.Request.URL, own)
	f.Framed = says && mayBeFramed(resp.Header)
	return f, ctx.Err()
}

// mayBeFramed reports whether browsers show a page in a frame of another site.
func mayBeFramed(h http.Header) bool {
	named := false
	for _, policies := range h.Values("Content-Security-Policy") {
		for _, policy := range strings.Split(policies, ",") {
			for _, directive := range strings.Split(policy, ";") {
				words := strings.Fields(strings.ToLower(directive))
				if len(words) == 0 || words[0] != "frame-ancestors" {
					continue
				}
				named = true
				all := false
				for _, w := range words[1:] {
					all = all || w == "*" || w == "https:"
				}
				if !all {
					return false
				}
			}
		}
	}
	// A policy that names who may do it counts instead of the older header.
	return named || len(h.Values("X-Frame-Options")) == 0
}

// unseen are elements whose text nobody sees while no script runs, or that are no text. What stands in noscript is
// seen then, and mostly says that nothing works without them.
var unseen = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Template: true, atom.Noscript: true, atom.Title: true, atom.Textarea: true, atom.Iframe: true, atom.Select: true}

// read reads what a page says of itself, and reports whether there is something to see without its scripts. It goes
// from one tag to the next and builds nothing.
func (f *Face) read(body io.Reader, at *url.URL, own func(string) bool) bool {
	z := html.NewTokenizer(body)
	z.SetMaxBuf(maxPage)
	var (
		hidden atom.Atom
		depth  int
		inBody bool
		says   int
		best   int
	)
	for {
		switch kind := z.Next(); kind {
		case html.ErrorToken:
			return says >= saysSomething
		case html.TextToken:
			if inBody && hidden == 0 && says < saysSomething {
				for _, r := range string(z.Text()) {
					if unicode.IsLetter(r) {
						says++
					}
				}
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			t := z.Token()
			start := kind == html.StartTagToken
			if hidden != 0 {
				if t.DataAtom == hidden && start {
					depth++
				} else if t.DataAtom == hidden && kind == html.EndTagToken {
					if depth--; depth <= 0 {
						hidden = 0
					}
				}
				continue
			}
			switch {
			case unseen[t.DataAtom] && start:
				hidden, depth = t.DataAtom, 1
			case t.DataAtom == atom.Body && start:
				inBody = true
			case kind == html.EndTagToken:
			case t.DataAtom == atom.Img && inBody:
				says += saysSomething / 2
			case t.DataAtom == atom.Base && start && !inBody:
				if u, err := at.Parse(attr(t, "href")); err == nil {
					at = u
				}
			case t.DataAtom == atom.Meta:
				f.meta(t, at, own)
			case t.DataAtom == atom.Link:
				if n := iconSize(t); n > best {
					if u := address(attr(t, "href"), at, own); u != "" {
						f.Icon, best = u, n
					}
				}
			}
		}
	}
}

func (f *Face) meta(t html.Token, at *url.URL, own func(string) bool) {
	content := attr(t, "content")
	switch strings.ToLower(attr(t, "property") + attr(t, "name")) {
	case "og:image", "og:image:secure_url", "twitter:image":
		if f.Image == "" {
			f.Image = address(content, at, own)
		}
	case "theme-color":
		if c := color(content); c != "" && f.Color == "" && !strings.Contains(attr(t, "media"), "dark") {
			f.Color = c
		}
	}
}

func attr(t html.Token, name string) string {
	for _, a := range t.Attr {
		if a.Key == name {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

// address returns a whole address over HTTPS on one of the site's own hosts, or nothing.
func address(ref string, at *url.URL, own func(string) bool) string {
	if ref == "" || len(ref) > maxAddress {
		return ""
	}
	u, err := at.Parse(ref)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Port() != "" || u.User != nil || !own(strings.ToLower(u.Hostname())) {
		return ""
	}
	u.Scheme, u.Fragment, u.Host = "https", "", strings.ToLower(u.Host)
	if s := u.String(); len(s) <= maxAddress {
		return s
	}
	return ""
}

// iconSize returns how wide an icon is, as far as its link says; 0 if it is none.
func iconSize(t html.Token) int {
	icon, touch := false, false
	for _, w := range strings.Fields(strings.ToLower(attr(t, "rel"))) {
		icon = icon || w == "icon"
		touch = touch || w == "apple-touch-icon" || w == "apple-touch-icon-precomposed"
	}
	if !icon && !touch {
		return 0
	}
	most := 0
	for _, w := range strings.Fields(strings.ToLower(attr(t, "sizes"))) {
		n, _, _ := strings.Cut(w, "x")
		if v, err := strconv.Atoi(n); err == nil && v > most && v <= 1024 {
			most = v
		}
	}
	switch {
	case most > 0:
		return most
	case touch:
		return 180
	case strings.HasSuffix(strings.ToLower(attr(t, "href")), ".svg"):
		return 150
	}
	return 16
}

var hex = regexp.MustCompile(`^#(?:[0-9a-f]{3}|[0-9a-f]{6})$`)

// color returns a colour with six digits, or nothing.
func color(s string) string {
	if s = strings.ToLower(s); !hex.MatchString(s) {
		return ""
	}
	if len(s) == 4 {
		s = "#" + strings.Repeat(s[1:2], 2) + strings.Repeat(s[2:3], 2) + strings.Repeat(s[3:4], 2)
	}
	return s
}
