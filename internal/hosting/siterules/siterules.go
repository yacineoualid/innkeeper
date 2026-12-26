// SPDX-License-Identifier: AGPL-3.0-only

// Package siterules is what the edge does with a site's requests before the site sees
// them (ADR-0040): where paths lead, who may come in, headers, and pages for errors. The
// control plane checks and stores them, and the edge follows them.
package siterules

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/http/httpguts"
)

// Limits.
const (
	MaxRedirects = 200
	MaxAccess    = 30
	MaxUsers     = 20
	MaxNetworks  = 200
	MaxHeaders   = 20
	MaxExcepted  = 100
	maxPath      = 1024
	maxValue     = 4096
	maxName      = 64
	// maxSteps is how many redirects in a row a visitor may meet.
	maxSteps = 10
)

// Rules are a site's.
type Rules struct {
	Redirects []Redirect `json:"redirects,omitempty"`
	Access    []Access   `json:"access,omitempty"`
	Headers   []Header   `json:"headers,omitempty"`
	Pages     Pages      `json:"pages,omitzero"`
	Filter    Filter     `json:"filter,omitzero"`
}

// Mode is what happens with a request that looks like an attack.
type Mode string

// The modes; the empty one looks at nothing.
const (
	Tell   Mode = "tell"
	Refuse Mode = "refuse"
)

// Filter is how requests for the site's program are looked at.
type Filter struct {
	Mode       Mode        `json:"mode,omitempty"`
	Exceptions []Exception `json:"exceptions,omitempty"`
}

// Exception is a rule that does not hold at a path.
type Exception struct {
	Rule uint32 `json:"rule"`
	Path string `json:"path"`
}

// Redirect leads a path elsewhere.
type Redirect struct {
	// From is such as /old, or /shop/* for all at and below /shop.
	From string `json:"from"`
	// To is a path of the site, or an address elsewhere. With a * at the end of both, what
	// comes after From's is put in its place.
	To string `json:"to"`
	// ForNow says that it is not for good, so that search engines keep the old address.
	ForNow bool `json:"for_now,omitempty"`
}

// Kind is who may come in to a path.
type Kind string

// The kinds. All rules that match a request hold, but for three things: of those with a
// password, the one with the longest path does; Everybody lifts what a shorter path says,
// and nothing lifts NeverFrom.
const (
	Password  Kind = "password"
	Everybody Kind = "everybody"
	OnlyFrom  Kind = "only_from"
	NeverFrom Kind = "never_from"
)

// Access says who may come in to a path and all below it.
type Access struct {
	Path string `json:"path"`
	Kind Kind   `json:"kind"`
	// Users are for Password.
	Users []User `json:"users,omitempty"`
	// Networks are for OnlyFrom and NeverFrom: addresses, such as 203.0.113.7, and
	// networks, such as 2001:db8::/32.
	Networks []string `json:"networks,omitempty"`
}

// User is somebody who may come in, with the bcrypt hash of their password.
type User struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// Header is one that each answer gets. With an empty value, it is taken out.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// Pages are files of the site, by their paths in it, that visitors get with an error.
type Pages struct {
	NotFound  string `json:"not_found,omitempty"`
	Forbidden string `json:"forbidden,omitempty"`
	// Broken is for when the site's program does not answer.
	Broken string `json:"broken,omitempty"`
}

// IsZero reports whether there are no rules.
func (r *Rules) IsZero() bool {
	return r == nil || len(r.Redirects) == 0 && len(r.Access) == 0 && len(r.Headers) == 0 && r.Pages == Pages{} && r.Filter.Mode == "" && len(r.Filter.Exceptions) == 0
}

// Equal reports whether two say the same.
func (r *Rules) Equal(o *Rules) bool {
	if r.IsZero() || o.IsZero() {
		return r.IsZero() && o.IsZero()
	}
	return reflect.DeepEqual(r, o)
}

var pageName = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+\.(?i:html?)$`)

// notSettable are the headers that carry the connection or somebody's session, or that say
// what the answer is.
var notSettable = []string{
	"Connection", "Content-Encoding", "Content-Length", "Content-Range", "Date", "Keep-Alive", "Location", "Proxy-Authenticate", "Proxy-Connection",
	"Retry-After", "Set-Cookie", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Www-Authenticate",
}

// Clean brings the rules into the one form that they are kept in, and says what is wrong
// with them, in words for whoever wrote them.
func (r *Rules) Clean() error {
	if len(r.Redirects) > MaxRedirects {
		return fmt.Errorf("a site can have %d paths that lead elsewhere", MaxRedirects)
	}
	seen := map[string]bool{}
	for i := range r.Redirects {
		d := &r.Redirects[i]
		if err := d.clean(); err != nil {
			return err
		}
		if seen[d.From] {
			return fmt.Errorf("%s is there twice", d.From)
		}
		seen[d.From] = true
	}
	if from := r.circle(); from != "" {
		return fmt.Errorf("%s leads back to itself", from)
	}
	if err := r.cleanAccess(); err != nil {
		return err
	}
	if len(r.Headers) > MaxHeaders {
		return fmt.Errorf("a site can have %d headers", MaxHeaders)
	}
	seen = map[string]bool{}
	for i := range r.Headers {
		h := &r.Headers[i]
		h.Name, h.Value = http.CanonicalHeaderKey(strings.TrimSpace(h.Name)), strings.TrimSpace(h.Value)
		switch {
		case !httpguts.ValidHeaderFieldName(h.Name) || len(h.Name) > maxName:
			return fmt.Errorf("%q is not the name of a header, such as Referrer-Policy", h.Name)
		case slices.Contains(notSettable, h.Name):
			return fmt.Errorf("the header %s belongs to the server or the site's program", h.Name)
		case !httpguts.ValidHeaderFieldValue(h.Value) || len(h.Value) > maxValue || !ascii(h.Value):
			return fmt.Errorf("the value of %s has characters that a header cannot have, or is too long", h.Name)
		case seen[h.Name]:
			return fmt.Errorf("the header %s is there twice", h.Name)
		}
		seen[h.Name] = true
	}
	for _, p := range []*string{&r.Pages.NotFound, &r.Pages.Forbidden, &r.Pages.Broken} {
		if *p == "" {
			continue
		}
		clean, err := cleanPath(*p)
		if err != nil {
			return err
		}
		// It goes into Apache's settings as well.
		if !pageName.MatchString(clean) {
			return fmt.Errorf("%q is not a page such as /404.html or /errors/not-found.html: use letters, digits, hyphens and dots", clean)
		}
		for part := range strings.SplitSeq(clean, "/") {
			if strings.HasPrefix(part, ".") {
				return fmt.Errorf("the page %s is hidden, and nobody can see it", clean)
			}
		}
		*p = clean
	}
	return r.Filter.clean()
}

func (f *Filter) clean() error {
	if f.Mode != "" && f.Mode != Tell && f.Mode != Refuse {
		return fmt.Errorf("nobody knows what a filter does that is set to %q", f.Mode)
	}
	if len(f.Exceptions) > MaxExcepted {
		return fmt.Errorf("a site can have %d exceptions from the filter", MaxExcepted)
	}
	var out []Exception
	for _, e := range f.Exceptions {
		// As the filter reads a request's path. It is not one that people write.
		if e.Rule < 900000 || e.Rule > 9999999 || !strings.HasPrefix(e.Path, "/") || path.Clean(e.Path) != e.Path || len(e.Path) > maxPath || !utf8.ValidString(e.Path) {
			return fmt.Errorf("%d at %q is no exception that the filter knows", e.Rule, e.Path)
		}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	f.Exceptions = out
	return nil
}

func (d *Redirect) clean() error {
	from, all := strings.CutSuffix(strings.TrimSpace(d.From), "/*")
	if all && from == "" {
		from = "/"
	}
	from, err := cleanPath(from)
	if err != nil {
		return err
	}
	if from == "/" && !all {
		return errors.New("/ is the site's first page: lead /* elsewhere, or change the site's domains")
	}
	d.From = from
	if all {
		d.From = strings.TrimSuffix(from, "/") + "/*"
	}
	to := escaped(strings.TrimSpace(d.To))
	bare, star := strings.CutSuffix(to, "*")
	if star && !all {
		return fmt.Errorf("%s leads to an address with a *, which is only for one that ends with /* itself", d.From)
	}
	if star && !strings.HasSuffix(bare, "/") {
		return fmt.Errorf("the * of %s has to come after a /", to)
	}
	u, err := url.Parse(bare)
	switch {
	case bare == "" || err != nil || len(to) > maxPath || !ascii(to) || strings.ContainsAny(to, " \"<>\\^`{|}"):
		return fmt.Errorf("%q is neither a path such as /new nor an address such as https://example.com/new", to)
	case strings.HasPrefix(bare, "/") && !strings.HasPrefix(bare, "//"):
	case (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && u.Hostname() != "":
	default:
		return fmt.Errorf("%q is neither a path such as /new nor an address such as https://example.com/new", to)
	}
	if star && (u.RawQuery != "" || u.Fragment != "") {
		return fmt.Errorf("%s has a * after a ? or a #", to)
	}
	d.To = to
	return nil
}

// cleanPath gives a path as a request has it once it is decoded, without a / at its end.
func cleanPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	bad := fmt.Errorf("%q is not a path of the site, such as /shop", p)
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || len(p) > maxPath || strings.ContainsAny(p, "?#*\\") {
		return "", bad
	}
	d, err := url.PathUnescape(p)
	if err != nil {
		return "", bad
	}
	for _, c := range d {
		if c < ' ' || c == 0x7f {
			return "", bad
		}
	}
	for part := range strings.SplitSeq(d, "/") {
		if part == "." || part == ".." {
			return "", bad
		}
	}
	return path.Clean(d), nil
}

// escaped writes what is no ASCII as addresses have it.
func escaped(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if s[i] < 0x80 {
			b.WriteByte(s[i])
		} else {
			fmt.Fprintf(&b, "%%%02X", s[i])
		}
	}
	return b.String()
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] < ' ' || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

func (r *Rules) cleanAccess() error {
	if len(r.Access) > MaxAccess {
		return fmt.Errorf("a site can have %d rules for who may come in", MaxAccess)
	}
	type key struct {
		path string
		who  bool
	}
	seen := map[key]bool{}
	for i := range r.Access {
		a := &r.Access[i]
		p, err := cleanPath(a.Path)
		if err != nil {
			return err
		}
		a.Path = p
		switch a.Kind {
		case Password, Everybody:
			if seen[key{p, true}] {
				return fmt.Errorf("two rules say who may come in to %s", p)
			}
			seen[key{p, true}] = true
			if a.Networks = nil; a.Kind == Everybody {
				a.Users = nil
			}
			if a.Kind == Password {
				if err := a.cleanUsers(); err != nil {
					return err
				}
			}
		case OnlyFrom, NeverFrom:
			a.Users = nil
			if err := a.cleanNetworks(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("nobody knows who %q are", a.Kind)
		}
	}
	return nil
}

func (a *Access) cleanUsers() error {
	if len(a.Users) == 0 || len(a.Users) > MaxUsers {
		return fmt.Errorf("%s needs a name with a password, and can have %d", a.Path, MaxUsers)
	}
	names := map[string]bool{}
	for i := range a.Users {
		u := &a.Users[i]
		u.Name = strings.TrimSpace(u.Name)
		switch {
		case u.Name == "" || len(u.Name) > maxName || !ascii(u.Name) || strings.Contains(u.Name, ":"):
			return fmt.Errorf("%q cannot be a name for %s: use letters and digits", u.Name, a.Path)
		case names[u.Name]:
			return fmt.Errorf("%s is there twice for %s", u.Name, a.Path)
		case u.Hash == "":
			return fmt.Errorf("%s needs a password for %s", u.Name, a.Path)
		}
		names[u.Name] = true
	}
	return nil
}

func (a *Access) cleanNetworks() error {
	if len(a.Networks) == 0 || len(a.Networks) > MaxNetworks {
		return fmt.Errorf("the rule for %s needs an address, and can have %d", a.Path, MaxNetworks)
	}
	var out []netip.Prefix
	for _, n := range a.Networks {
		p, err := ParseNetwork(n)
		if err != nil {
			return err
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, netip.Prefix.Compare)
	a.Networks = nil
	for _, p := range out {
		if p.IsSingleIP() {
			a.Networks = append(a.Networks, p.Addr().String())
		} else {
			a.Networks = append(a.Networks, p.String())
		}
	}
	return nil
}

// ParseNetwork reads an address or a network.
func ParseNetwork(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || p.Addr().Is4In6() {
		return netip.Prefix{}, fmt.Errorf("%q is neither an address such as 203.0.113.7 nor a network such as 203.0.113.0/24", s)
	}
	return p.Masked(), nil
}
