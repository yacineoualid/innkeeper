// SPDX-License-Identifier: AGPL-3.0-only

package siterules

import (
	"net/url"
	"path"
	"strings"
)

// Lead returns where a request's path leads, if a rule says so. p is the path as the
// browser sent it, still escaped, and query what came after its ?.
func (r *Rules) Lead(p, query string) (to string, forNow, ok bool) {
	plain, err := url.PathUnescape(p)
	if err != nil {
		return "", false, false
	}
	clean := path.Clean("/" + plain)
	var best *Redirect
	length := -1
	for i := range r.Redirects {
		d := &r.Redirects[i]
		under, all := strings.CutSuffix(d.From, "/*")
		switch {
		case !all && clean == d.From:
			best, length = d, len(d.From)+maxPath // before all that end with a *
		case all && len(under) > length && (clean == under || under == "" || strings.HasPrefix(clean, under+"/")):
			best, length = d, len(under)
		}
	}
	if best == nil {
		return "", false, false
	}
	to, star := strings.CutSuffix(best.To, "*")
	if star {
		under := strings.TrimSuffix(best.From, "/*")
		rest := strings.TrimPrefix(strings.TrimPrefix(clean, under), "/")
		to += (&url.URL{Path: rest}).EscapedPath()
		if rest != "" && strings.HasSuffix(plain, "/") {
			to += "/"
		}
	}
	if query != "" && !strings.ContainsAny(to, "?#") {
		to += "?" + query
	}
	return to, best.ForNow, true
}

// circle returns a path that leads back to itself, by way of others or not.
func (r *Rules) circle() string {
	for _, d := range r.Redirects {
		// One that leads all below it further down never ends, whatever is asked for.
		at := strings.Replace(d.From, "*", "x", 1)
		for step := 0; ; step++ {
			to, _, ok := r.Lead((&url.URL{Path: at}).EscapedPath(), "")
			if !ok || !strings.HasPrefix(to, "/") {
				break
			}
			if step == maxSteps {
				return d.From
			}
			u, err := url.Parse(to)
			if err != nil {
				break
			}
			at = u.Path
		}
	}
	return ""
}

func under(p, above string) bool { return p == above || strings.HasPrefix(p, above+"/") }

// broad gives a path as the programs behind might read it: they may take upper case for
// lower, and leave out what comes after a semicolon.
func broad(p string) string {
	parts := strings.Split(strings.ReplaceAll(p, "\\", "/"), "/")
	for i, part := range parts {
		parts[i], _, _ = strings.Cut(part, ";")
	}
	return strings.ToLower(path.Clean("/" + strings.Join(parts, "/")))
}

// For returns the rules that hold for a request's path, decoded: those for addresses, and
// the one that says whether a password is needed, or nil.
func (r *Rules) For(p string) (addresses []*Access, who *Access) {
	if len(r.Access) == 0 {
		return nil, nil
	}
	b, exact := broad(p), path.Clean("/"+p)
	var matching []*Access
	open := -1 // how long the longest path is that is for everybody
	for i := range r.Access {
		a := &r.Access[i]
		if a.Path != "/" && !under(b, broad(a.Path)) {
			continue
		}
		// What closes a path counts for all that might be meant, and what opens it for
		// nothing else.
		if a.Kind == Everybody {
			if a.Path == "/" || under(exact, a.Path) {
				open = max(open, len(a.Path))
			}
			continue
		}
		matching = append(matching, a)
	}
	for _, a := range matching {
		switch {
		case a.Kind == NeverFrom:
			addresses = append(addresses, a)
		case len(a.Path) < open:
		case a.Kind == OnlyFrom:
			addresses = append(addresses, a)
		case who == nil || len(a.Path) > len(who.Path):
			who = a
		}
	}
	return addresses, who
}
