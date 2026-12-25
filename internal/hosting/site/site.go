// SPDX-License-Identifier: AGPL-3.0-only

// Package site holds the rules for sites that the control plane and the
// agent both check (ADR-0020). It has no dependencies, so the agent can use
// it.
package site

import (
	"errors"
	"net/netip"
	"path"
	"regexp"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// Kind is the kind of sites in a node's desired state.
const Kind = "site"

var (
	nameRE  = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)
	labelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// CheckName reports whether name can be a site's name: 3 to 32 lowercase
// letters, digits and hyphens, starting with a letter and not ending with a
// hyphen.
func CheckName(name string) error {
	if !nameRE.MatchString(name) {
		return errors.New("use 3 to 32 lowercase letters, digits and hyphens, starting with a letter")
	}
	return nil
}

// CleanDomain lowercases a host name and checks it: letters, digits and
// hyphens in dot-separated labels, at least two labels, no wildcard, no IP
// address, at most 253 characters. Names in other scripts are entered in
// their xn-- form in P1.
func CleanDomain(name string) (string, error) {
	d, err := CleanHost(name)
	if err != nil {
		return "", err
	}
	if d == PreviewZone || strings.HasSuffix(d, "."+PreviewZone) {
		// Each name there is a site's preview: a site that took another's
		// would give the edge one host twice.
		return "", errors.New(PreviewZone + " names are kept for the sites' previews")
	}
	return d, nil
}

// CleanHost lowercases a host name, drops a final dot and checks its
// syntax. Unlike CleanDomain, it takes preview names: the agent checks a
// site's hosts with it, previews included.
func CleanHost(name string) (string, error) {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	switch {
	case d == "":
		return "", errors.New("enter a domain, such as example.com")
	case len(d) > 253:
		return "", errors.New("a domain has at most 253 characters")
	case strings.Contains(d, "*"):
		return "", errors.New("only a site's further domain can be for all names below one, such as *.example.com")
	}
	if _, err := netip.ParseAddr(d); err == nil {
		return "", errors.New("enter a domain, not an IP address")
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return "", errors.New("enter a full domain, such as example.com")
	}
	for _, l := range labels {
		if !labelRE.MatchString(l) {
			return "", errors.New("use letters, digits and hyphens between the dots, such as my-shop.example.com")
		}
	}
	return d, nil
}

// AllBelow returns the domain of a name that stands for all names below it, such
// as example.com for *.example.com.
func AllBelow(name string) (domain string, ok bool) { return strings.CutPrefix(name, "*.") }

// CleanName is CleanHost for the names that a site can have: one can stand for
// all names below a domain (ADR-0036, decision 9).
func CleanName(name string) (string, error) {
	below, ok := AllBelow(strings.TrimSpace(name))
	if !ok {
		return CleanHost(name)
	}
	d, err := CleanHost(below)
	if err != nil {
		return "", err
	}
	return "*." + d, nil
}

// WWW returns www.<domain>, or "" if the domain already starts with www.
func WWW(domain string) string {
	if strings.HasPrefix(domain, "www.") {
		return ""
	}
	return "www." + domain
}

// DocumentRoot is the directory a site's files are served from, in its
// project's home (ADR-0020, Q1).
func DocumentRoot(accountName, siteName string) string {
	return path.Join(account.Home(accountName), "sites", siteName, "public")
}

// PreviewZone holds the previews' names until the project's own domain
// exists (ADR-0020, Q2). Customers cannot add names in it.
const PreviewZone = "sslip.io"

// PreviewDomain is the name that serves a site before its domains point at
// the server: <site>-<account>.<IPv4 with dashes>.sslip.io, which resolves
// to the server's address (ADR-0020, Q2). Account names have no hyphens,
// so the name is never ambiguous. It is empty if ipv4 is not an IPv4
// address.
func PreviewDomain(siteName, accountName, ipv4 string) string {
	a, err := netip.ParseAddr(ipv4)
	if err != nil || !a.Is4() {
		return ""
	}
	return siteName + "-" + accountName + "." + strings.ReplaceAll(a.String(), ".", "-") + "." + PreviewZone
}
