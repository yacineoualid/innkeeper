// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// A ticket can have a model write any address into an answer that goes out in the host's name
// (ADR-0056, decision 9). So each address in a draft is one that we know, or the staff read that
// they have to look at it.

var (
	// anyAddress is what mail programs make a link of, and what people type into a browser.
	anyAddress = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://)?(?:[^\s/@<>()"',;:]+@)?[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?(?:\.[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?)+(?::\d+)?(?:/[^\s<>"]*)?`)
	numbered   = regexp.MustCompile(`^\d{1,3}(?:\.\d{1,3}){3}$`)
)

// files are the ends of names of files that are also those of domains.
var files = []string{"sh", "py", "pl", "rs", "md", "zip", "mov", "ps", "cc", "so", "app", "in", "do"}

// address is one in a text: how it stands there, and the name of its machine.
type address struct{ text, host string }

// addressesIn returns the addresses in a text.
func addressesIn(text string) []address {
	var out []address
	for _, m := range anyAddress.FindAllString(text, -1) {
		m = strings.TrimRight(m, ".,;:!?)]}'*_`")
		scheme, rest, there := strings.Cut(m, "://")
		if !there {
			scheme, rest = "", m
		}
		host := rest
		if i := strings.IndexAny(host, "/?#"); i >= 0 {
			host = host[:i]
		}
		mail := strings.Contains(host, "@")
		host = host[strings.LastIndexByte(host, '@')+1:]
		if u, err := url.Parse("x://" + host); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
		host = strings.ToLower(strings.Trim(host, "."))
		if scheme == "" && !mail {
			if numbered.MatchString(host) {
				continue // of a server, and nothing that one opens
			}
			// A name of a file, a version, or the end of a sentence without a space.
			end, known := publicsuffix.PublicSuffix(host)
			last := host[strings.LastIndexByte(host, '.')+1:]
			if !known || end == host || slices.Contains(files, last) && !strings.Contains(rest, "/") && !strings.HasPrefix(host, "www.") {
				continue
			}
		}
		out = append(out, address{m, host})
	}
	return out
}

// toCheck returns the addresses in a draft that nobody knows: neither the host's nor the customer's
// own, nor one that stood in what the draft was made of. ours are names of machines, and pages whole
// addresses.
func toCheck(draft string, ours, pages []string, from ...string) []string {
	known := map[string]bool{}
	for _, t := range from {
		for _, a := range addressesIn(t) {
			known[a.host] = true
		}
	}
	var out []string
	for _, a := range addressesIn(draft) {
		theirs := slices.Contains(pages, a.text) || slices.ContainsFunc(ours, func(o string) bool { return a.host == o || strings.HasSuffix(a.host, "."+o) })
		if !theirs && !known[a.host] && !slices.Contains(out, a.text) {
			out = append(out, a.text)
		}
	}
	return out
}
