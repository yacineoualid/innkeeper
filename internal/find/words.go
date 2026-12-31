// SPDX-License-Identifier: AGPL-3.0-only

package find

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

func isSpace(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

// domainIn takes the domain out of an address that somebody pasted, such as https://www.example.com/shop?id=1, and writes one
// with other letters than those of English as the DNS has it. All else stays as it is.
func domainIn(typed string) string {
	name := typed
	if strings.Contains(name, "://") {
		u, err := url.Parse(name)
		if err != nil || u.Hostname() == "" {
			return typed
		}
		name = u.Hostname()
	} else if host, _, ok := strings.Cut(name, "/"); ok && strings.Contains(host, ".") {
		name = host
	}
	who, host, mail := strings.Cut(name, "@")
	if !mail {
		who, host = "", name
	}
	host = strings.TrimSuffix(host, ".")
	if rest, ok := strings.CutPrefix(strings.ToLower(host), "www."); ok && strings.Contains(rest, ".") {
		host = rest
	}
	if !ascii(host) && strings.Contains(host, ".") {
		if other, err := idna.Lookup.ToASCII(host); err == nil {
			host = other
		}
	}
	if mail {
		return who + "@" + host
	}
	return host
}

func ascii(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= utf8.RuneSelf }) < 0
}

// filter is what the queries want to know of the words. Whoever types % or _ means just that, and so it is with the signs of
// a regular expression.
type filter struct {
	whole                 string
	starts, parts, needed []string
}

var forLike = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

func filterOf(words []string) filter {
	f := filter{starts: []string{}, parts: []string{}}
	if len(words) == 0 {
		f.needed = f.parts
		return f
	}
	f.whole = "% " + forLike.Replace(strings.Join(words, " ")) + " %"
	for _, w := range words {
		f.starts = append(f.starts, "(^|[^[:alnum:]])"+regexp.QuoteMeta(w))
		f.parts = append(f.parts, "%"+forLike.Replace(w)+"%")
	}
	f.needed = f.parts
	return f
}

// means says whether a word is one for a kind of thing, such as "mail" and "mailboxes" for mailboxes. Of the last one, which
// somebody may still type, the beginning is enough.
func means(word string, called []string, last bool) bool {
	return slices.ContainsFunc(called, func(c string) bool {
		return word == c || word == c+"s" || word == c+"es" || last && len(word) >= 3 && strings.HasPrefix(c, word)
	})
}

// filter returns what fits the words among the things of a kind. A word for the kind itself is not looked for in their names:
// "mailbox orders" is the mailbox orders@. Somebody's own things are all found by that word alone, such as their mailboxes
// by "mail". For the host, these would be thousands. Then it is a word like others.
func (l looking) filter(k kind) filter {
	var rest []string
	for i, w := range l.words {
		if !means(w, k.called, i == len(l.words)-1) {
			rest = append(rest, w)
		}
	}
	if len(rest) == 0 && !l.w.own() && l.w.customer == nil {
		rest = l.words
	}
	return filterOf(rest)
}
