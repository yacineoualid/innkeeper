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
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	switch {
	case d == "":
		return "", errors.New("enter a domain, such as example.com")
	case len(d) > 253:
		return "", errors.New("a domain has at most 253 characters")
	case strings.Contains(d, "*"):
		return "", errors.New("wildcard domains are not supported yet")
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
