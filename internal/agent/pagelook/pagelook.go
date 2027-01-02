// SPDX-License-Identifier: AGPL-3.0-only

// Package pagelook looks at some pages of a site before and after something is changed in it, and says what is worse (ADR-0088).
// It asks the web server as the edge does. What the pages have comes from strangers: it is read with limits, and never run.
package pagelook

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
)

const (
	// pageTime is how long a page may take, and MaxPages how many are looked at.
	pageTime = 30 * time.Second
	MaxPages = 24
	maxPage  = 2 << 20
	// maxLines and maxLine bound what is kept of a page's text, and maxNames its fields and parts.
	maxLines, maxLine, maxNames = 200, 60, 200
	// maxParts is how many styles and scripts are asked for, in all pages together.
	maxParts = 120
	maxHops  = 5
)

// What a page is, if it is more than a page.
const (
	// KindCart is the basket of a shop, and KindPay where one pays: both are looked at with something in the basket.
	KindCart = "cart"
	KindPay  = "pay"
	// KindInside is a page for the administrators.
	KindInside = "inside"
)

// Page is one to look at.
type Page struct {
	// Path has the query, too.
	Path  string `json:"path"`
	Title string `json:"title"`
	Kind  string `json:"kind,omitempty"`
}

// Pages are all of a site's that matter.
type Pages struct {
	Pages []Page `json:"pages"`
	// Add is the address that puts something into the basket; empty for a site that sells nothing.
	Add string `json:"add,omitempty"`
	// Inside are the cookies of an administrator, for the pages with KindInside.
	Inside map[string]string `json:"inside,omitempty"`
}

// Seen is what there was on a page, as far as it is compared. It is kept on disk while an update is tried.
type Seen struct {
	// Status is 0 if nobody answered; then Problem says why.
	Status  int    `json:"status"`
	Problem string `json:"problem,omitempty"`
	// To is the path where the visitor ended up, if it is another one, or the other site.
	To     string   `json:"to,omitempty"`
	Title  string   `json:"title,omitempty"`
	Lines  []string `json:"lines,omitempty"`
	PHP    []string `json:"php,omitempty"`
	Codes  []string `json:"codes,omitempty"`  // shortcodes that nobody has made into something
	Fields []string `json:"fields,omitempty"` // what one can fill in or press
	Styles []string `json:"styles,omitempty"`
	// Missing are styles and scripts that the server does not have.
	Missing []string `json:"missing,omitempty"`
	// Pays are the ways to pay that the shop offers.
	Pays []string `json:"pays,omitempty"`
	Ms   int64    `json:"ms"`
}

func (s Seen) ok() bool { return s.Status >= 200 && s.Status < 400 }

// Looker looks at a site's pages.
type Looker struct {
	// Addr is the web server, and Host the site's name there.
	Addr, Host string
	// Agent is what it calls itself.
	Agent string
}

// session is one visitor, with a basket of their own.
type session struct {
	Looker
	client  *http.Client
	cookies map[string]string
	parts   map[string]bool // whether the server has them
}

// Look looks at each page twice, as a new visitor each time, and keeps what was the same: texts that change by themselves, such as
// what else one could buy, say nothing. after says that it is the look after the change: then it keeps what was there at least once.
func (l Looker) Look(ctx context.Context, p Pages, after bool) []Seen {
	first, second := l.once(ctx, p), l.once(ctx, p)
	out := make([]Seen, len(first))
	for i := range first {
		out[i] = merge(first[i], second[i], after)
	}
	return out
}

func merge(a, b Seen, after bool) Seen {
	if !b.ok() && a.ok() {
		a, b = b, a // one that did not work says nothing of the other
	}
	if !a.ok() {
		if after || !b.ok() {
			return b // one slow answer is no fault
		}
		return a // it does not always work: then nobody can say that it is worse
	}
	if a.To != b.To {
		return b // as a plugin shows its welcome once in place of the page
	}
	out := b
	out.Ms = min(a.Ms, b.Ms)
	join := both
	if after {
		join = either
	}
	out.Lines, out.Fields, out.Styles, out.Pays = join(a.Lines, b.Lines), join(a.Fields, b.Fields), join(a.Styles, b.Styles), join(a.Pays, b.Pays)
	// What is wrong counts once it was there before, and only if it is there each time after.
	wrong := either
	if after {
		wrong = both
	}
	out.PHP, out.Codes, out.Missing = wrong(a.PHP, b.PHP), wrong(a.Codes, b.Codes), wrong(a.Missing, b.Missing)
	return out
}

func both(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(s string) bool { return !slices.Contains(b, s) })
}

func either(a, b []string) []string {
	out := slices.Clone(a)
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (l Looker) once(ctx context.Context, p Pages) []Seen {
	t := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, l.Addr)
		},
		MaxIdleConns: 4, IdleConnTimeout: 10 * time.Second, DisableCompression: true,
	}
	defer t.CloseIdleConnections()
	s := &session{
		Looker: l, cookies: map[string]string{}, parts: map[string]bool{},
		client: &http.Client{Transport: t, Timeout: pageTime, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	all := p.Pages[:min(len(p.Pages), MaxPages)]
	out := make([]Seen, len(all))
	look := func(mine func(Page) bool) {
		for i, pg := range all {
			if mine(pg) {
				out[i] = s.page(ctx, pg)
			}
		}
	}
	look(func(pg Page) bool { return pg.Kind == "" })
	if p.Add != "" {
		_, _ = s.get(ctx, p.Add)
	}
	look(func(pg Page) bool { return pg.Kind == KindCart || pg.Kind == KindPay })
	s.cookies = p.Inside
	if s.cookies == nil {
		s.cookies = map[string]string{}
	}
	look(func(pg Page) bool { return pg.Kind == KindInside })
	return out
}

// get asks for one address, and keeps the cookies that it gives.
func (s *session) get(ctx context.Context, at string) (*answer, error) {
	return s.ask(ctx, http.MethodGet, at)
}

// answer is what the server said to one question.
type answer struct {
	status int
	header http.Header
	url    *url.URL
	body   []byte
}

func (s *session) ask(ctx context.Context, method, at string) (*answer, error) {
	ctx, cancel := context.WithTimeout(ctx, pageTime)
	defer cancel()
	u, err := url.Parse("http://" + s.Host + at)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.Agent)
	req.Header.Set("X-Forwarded-Proto", "https") // as the edge says it
	req.Header.Set("Accept", "text/html,application/json;q=0.9,*/*;q=0.8")
	for name, value := range s.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value}) //nolint:gosec // a question has no more of a cookie
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil && len(body) == 0 {
		return nil, err
	}
	for _, c := range resp.Cookies() {
		switch {
		case c.MaxAge < 0 || !c.Expires.IsZero() && c.Expires.Before(time.Now()):
			delete(s.cookies, c.Name)
		case len(s.cookies) < 50 && len(c.Value) < 4096:
			s.cookies[c.Name] = c.Value
		}
	}
	return &answer{status: resp.StatusCode, header: resp.Header, url: resp.Request.URL, body: body}, nil
}

// page looks at one page, where it leads to.
func (s *session) page(ctx context.Context, pg Page) Seen {
	at, began := pg.Path, time.Now()
	for hop := 0; ; hop++ {
		got, err := s.get(ctx, at)
		if err != nil {
			return Seen{Problem: why(err)}
		}
		if next := got.header.Get("Location"); got.status >= 300 && got.status < 400 && next != "" {
			u, err := got.url.Parse(next)
			if err != nil || !strings.EqualFold(u.Hostname(), s.Host) {
				to := "another address"
				if err == nil {
					to = u.Scheme + "://" + u.Host
				}
				return Seen{Status: got.status, To: to}
			}
			if hop >= maxHops {
				return Seen{Problem: "it leads round in a circle"}
			}
			at = cmp.Or(u.EscapedPath(), "/")
			if u.RawQuery != "" {
				at += "?" + u.RawQuery
			}
			continue
		}
		seen := s.read(ctx, got)
		seen.Ms = time.Since(began).Milliseconds()
		if path.Clean(only(at)) != path.Clean(only(pg.Path)) {
			seen.To = only(at)
		}
		if pg.Kind == KindPay {
			seen.Pays = s.pays(ctx)
		}
		return seen
	}
}

func only(at string) string { at, _, _ = strings.Cut(at, "?"); return at }

func why(err error) string {
	var t interface{ Timeout() bool }
	if errors.As(err, &t) && t.Timeout() || errors.Is(err, context.DeadlineExceeded) {
		return "it did not answer within 30 seconds"
	}
	return "it did not answer"
}

// code is a shortcode that stands on a page as it is, as whatever made something of it is gone.
var code = regexp.MustCompile(`\[/?([a-z][a-z0-9]*[_-][a-z0-9_-]+|gallery|contact|form)( [^\[\]]{0,300})?\]`)

func (s *session) read(ctx context.Context, got *answer) Seen {
	out := Seen{Status: got.status}
	if len(bytes.TrimSpace(got.body)) == 0 {
		if out.ok() {
			out.Status, out.Problem = 0, "the page is empty"
		}
		return out
	}
	t := comparison.ReadText(got.body, got.header.Get("Content-Type"), got.url)
	out.Title, out.PHP = t.Title, messages(t.PHP)
	for _, line := range t.Lines {
		for _, m := range code.FindAllStringSubmatch(line, 5) {
			out.Codes = add(out.Codes, m[1])
		}
		if slices.Contains(t.PHP, line) {
			continue
		}
		out.Lines = add(out.Lines, cut(comparison.Key(line)))
		if len(out.Lines) >= maxLines {
			break
		}
	}
	out.Fields = fields(got.body)
	for _, p := range t.Parts {
		name := only(p)
		switch path.Ext(name) {
		case ".css", ".js":
			if path.Ext(name) == ".css" {
				out.Styles = add(out.Styles, name)
			}
			if !s.has(ctx, p) {
				out.Missing = add(out.Missing, name)
			}
		}
	}
	return out
}

func add(to []string, s string) []string {
	if s == "" || len(to) >= maxLines || slices.Contains(to, s) {
		return to
	}
	return append(to, s)
}

func cut(s string) string {
	if r := []rune(s); len(r) > maxLine {
		return string(r[:maxLine])
	}
	return s
}

// messages are PHP's, without where in the files: an update moves that.
func messages(in []string) (out []string) {
	for _, m := range in {
		what, _, _ := strings.Cut(m, " in /")
		out = add(out, cut(what))
	}
	return out
}

// has says whether the server has a style or a script.
func (s *session) has(ctx context.Context, at string) bool {
	there, asked := s.parts[at]
	if asked {
		return there
	}
	if len(s.parts) >= maxParts || ctx.Err() != nil {
		return true // nobody has looked
	}
	got, err := s.ask(ctx, http.MethodHead, at)
	there = err != nil || got.status < 400 // a slow one is no missing one
	s.parts[at] = there
	return there
}

// fields are the names of what one can fill in, choose or press in a page's forms.
func fields(body []byte) (out []string) {
	z := html.NewTokenizer(bytes.NewReader(body))
	z.SetMaxBuf(maxPage)
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return out
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		if t.DataAtom != atom.Input && t.DataAtom != atom.Select && t.DataAtom != atom.Textarea && t.DataAtom != atom.Button {
			continue
		}
		name, hidden := "", false
		for _, a := range t.Attr {
			switch a.Key {
			case "name":
				name = a.Val
			case "type":
				hidden = strings.EqualFold(a.Val, "hidden")
			}
		}
		if name != "" && !hidden && len(out) < maxNames {
			out = add(out, cut(comparison.Key(name)))
		}
	}
}

// pays are the ways to pay that the shop says it has for what is in the basket. WooCommerce's new checkout asks for them, too.
func (s *session) pays(ctx context.Context) []string {
	got, err := s.get(ctx, "/wp-json/wc/store/v1/cart")
	if err != nil || got.status != http.StatusOK {
		return nil
	}
	var cart struct {
		Items int      `json:"items_count"`
		Ways  []string `json:"payment_methods"`
	}
	if json.Unmarshal(got.body, &cart) != nil || cart.Items == 0 {
		return nil
	}
	var out []string
	for _, w := range cart.Ways {
		if len(out) < 50 {
			out = add(out, cut(w))
		}
	}
	return out
}
