// SPDX-License-Identifier: AGPL-3.0-only

// Package oneday knows the domains of email addresses that somebody has for a day, or for ten
// minutes (ADR-0052). The list is the one of the project disposable-email-domains; the script
// scripts/update-oneday.py fetches the newest one.
package oneday

import (
	_ "embed"
	"strings"
	"sync"
)

//go:embed domains.txt
var list string

var domains = sync.OnceValue(func() map[string]bool {
	m := make(map[string]bool, 16_000)
	for line := range strings.Lines(list) {
		if name := strings.TrimSpace(line); name != "" {
			m[name] = true
		}
	}
	return m
})

// Is reports whether an email address is at a domain for such addresses, or below one.
func Is(email string) bool {
	_, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	for all := domains(); ok; _, domain, ok = strings.Cut(domain, ".") {
		if all[domain] {
			return true
		}
	}
	return false
}
