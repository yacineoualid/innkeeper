// SPDX-License-Identifier: AGPL-3.0-only

package comparison

import (
	"bytes"
	"cmp"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
)

const (
	// maxPage is how much of a page is read.
	maxPage = 2 << 20
	// maxLines, maxLine and maxTitle bound what is kept of its text.
	maxLines, maxLine, maxTitle = 4000, 500, 200
	// maxFound is how many links, and how many pictures and styles, are kept of a page.
	maxFound = 500
)

// page is what a server answered, as far as it is compared.
type page struct {
	// Status is 0 if nobody answered; then Problem says why.
	Status  int
	Problem string
	// To is where a visitor ends up if that is another address: a path of the same site, or
	// a whole address elsewhere.
	To    string
	Title string
	// Lines are what a visitor reads.
	Lines []string
	// PHP are messages of PHP in the text.
	PHP []string
	// links are the addresses of other pages, and parts those of pictures, styles and
	// scripts, as the page has them.
	links, parts []string
	// at is where the page came from.
	at *url.URL
}

// ok reports whether a visitor gets what they came for.
func (p *page) ok() bool { return p.Status >= 200 && p.Status < 400 }

// phpMessage is what PHP writes into a page when something is wrong with its program.
var phpMessage = regexp.MustCompile(`^(?:PHP )?(Fatal error|Parse error|Warning|Notice|Deprecated|Recoverable fatal error): .+ in \S.* on line \d+`)

// blocks are the elements that begin a new line.
var blocks = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Body: true, atom.Br: true, atom.Button: true, atom.Dd: true, atom.Div: true, atom.Dl: true,
	atom.Dt: true, atom.Fieldset: true, atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Form: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true,
	atom.H5: true, atom.H6: true, atom.Header: true, atom.Hr: true, atom.Li: true, atom.Main: true, atom.Nav: true, atom.Ol: true, atom.Option: true, atom.P: true, atom.Pre: true,
	atom.Section: true, atom.Select: true, atom.Table: true, atom.Td: true, atom.Th: true, atom.Tr: true, atom.Ul: true,
}

// unseen are the elements whose text nobody reads.
var unseen = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Template: true, atom.Noscript: true, atom.Svg: true, atom.Iframe: true, atom.Textarea: true}

// read reads a page. It goes from one tag to the next and builds nothing, as whoever wrote
// the page may be hostile.
func (p *page) read(body io.Reader, contentType string) error {
	b, err := io.ReadAll(io.LimitReader(body, maxPage))
	if err != nil && len(b) == 0 {
		return err
	}
	r, err := charset.NewReader(bytes.NewReader(b), contentType)
	if err != nil {
		r = bytes.NewReader(b)
	}
	var (
		z       = html.NewTokenizer(r)
		line    strings.Builder
		title   strings.Builder
		inTitle bool
		hidden  atom.Atom // the unseen element that we are in
		depth   int
	)
	z.SetMaxBuf(maxPage)
	flush := func() {
		if s := tidy(line.String(), maxLine); s != "" && len(p.Lines) < maxLines {
			p.Lines = append(p.Lines, s)
			if phpMessage.MatchString(s) {
				p.PHP = append(p.PHP, s)
			}
		}
		line.Reset()
	}
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			flush()
			p.Title = tidy(title.String(), maxTitle)
			return nil // it ends there, or cannot be read further; what is there counts
		}
		if kind == html.TextToken {
			switch {
			case hidden != 0:
			case inTitle:
				title.Write(z.Text())
			case line.Len() < 4*maxLine:
				line.Write(z.Text())
			}
			continue
		}
		if kind != html.StartTagToken && kind != html.EndTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		start := kind == html.StartTagToken
		switch {
		case hidden != 0:
			if t.DataAtom == hidden {
				if start {
					depth++
				} else if depth--; depth <= 0 && kind == html.EndTagToken {
					hidden = 0
				}
			}
			continue
		case unseen[t.DataAtom] && start:
			p.found(t)
			hidden, depth = t.DataAtom, 1
			continue
		case t.DataAtom == atom.Title:
			inTitle = start && title.Len() == 0
			continue
		}
		if blocks[t.DataAtom] {
			flush()
		}
		if kind != html.EndTagToken {
			p.found(t)
		}
	}
}

// found keeps the address that an element has.
func (p *page) found(t html.Token) {
	attr := func(name string) string {
		for _, a := range t.Attr {
			if a.Key == name {
				return strings.TrimSpace(a.Val)
			}
		}
		return ""
	}
	keep := func(to *[]string, s string) {
		if s != "" && len(s) <= 2000 && len(*to) < maxFound {
			*to = append(*to, s)
		}
	}
	switch t.DataAtom {
	case atom.A:
		keep(&p.links, attr("href"))
	case atom.Img, atom.Script:
		keep(&p.parts, attr("src"))
	case atom.Link:
		if slices.Contains(strings.Fields(strings.ToLower(attr("rel"))), "stylesheet") {
			keep(&p.parts, attr("href"))
		}
	}
}

// tidy makes one line of a text, without what cannot be shown.
func tidy(s string, most int) string {
	var b strings.Builder
	space := false
	n := 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			continue
		}
		if n >= most {
			return b.String() + "…"
		}
		if space {
			b.WriteByte(' ')
			space = false
			n++
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// within resolves addresses that a page has, and returns those that are of the same site,
// each once, in their order, as path and query. mine says which names are the site's.
func (p *page) within(found []string, mine func(host string) bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range found {
		u, err := p.at.Parse(f)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || !mine(u.Hostname()) || u.Port() != "" || u.User != nil {
			continue
		}
		at := where(u)
		if len(at) > 2000 || seen[at] {
			continue
		}
		seen[at] = true
		out = append(out, at)
	}
	return out
}

// where is an address without its server.
func where(u *url.URL) string {
	return (&url.URL{Path: cmp.Or(u.Path, "/"), RawPath: u.RawPath, RawQuery: u.RawQuery}).String()
}

// does are words in an address that say that it does something, or is not for visitors.
var does = regexp.MustCompile(`(?i)log-?in|log-?out|sign-?(in|out|up)|password|delete|remove|checkout|basket|subscribe|admin|wp-json|xmlrpc|download|ajax|install|update|confirm` +
	`|(^|[^a-z])(register|cart|add|buy|order|vote|feed|action|print|cron|setup|reset)([^a-z]|$)`)

// pages are the ends of names of pages. All else with a dot in its last part is a file.
var pages = map[string]bool{"": true, ".html": true, ".htm": true, ".php": true, ".shtml": true, ".phtml": true, ".xhtml": true}

// queries are the parts of an address that only say which page is wanted.
var queries = map[string]bool{"p": true, "page_id": true, "id": true, "page": true, "cat": true, "lang": true, "view": true, "option": true, "Itemid": true}

// harmless reports whether an address is only for reading, as far as it says so itself.
func harmless(at string) bool {
	u, err := url.Parse(at)
	if err != nil || does.MatchString(at) || !pages[strings.ToLower(path.Ext(u.Path))] {
		return false
	}
	q := u.Query()
	for k := range q {
		if !queries[k] {
			return false
		}
	}
	return len(q) <= 3
}

// Text is what a page says, for others who compare pages.
type Text struct {
	Title string
	// Lines are what a visitor reads, and PHP the messages of PHP among them.
	Lines, PHP []string
	// Parts are the pictures, styles and scripts of the same site, as paths.
	Parts []string
}

// ReadText reads a page that came from at. Whoever wrote it may be hostile.
func ReadText(body []byte, contentType string, at *url.URL) Text {
	p := &page{at: at}
	_ = p.read(bytes.NewReader(body), contentType) // from memory it cannot fail
	return Text{Title: p.Title, Lines: p.Lines, PHP: p.PHP, Parts: p.within(p.parts, func(host string) bool { return host == at.Hostname() })}
}

// Key is a line without what changes by itself, such as a date or a count.
func Key(line string) string { return key(line) }
