// SPDX-License-Identifier: AGPL-3.0-only

package ownbackup

import (
	"regexp"
	"strings"
	"testing"
)

func TestKey(t *testing.T) {
	form := regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){7}$`)
	seen := map[string]bool{}
	for range 200 {
		k := NewKey()
		if !form.MatchString(k) || seen[k] {
			t.Fatalf("key %q", k)
		}
		seen[k] = true
		typed := " " + strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(k, "0", "o"), "1", "l"), "-", " ")) + "\n"
		if got, err := ParseKey(typed); err != nil || got != k {
			t.Errorf("%q read as %q, %v", typed, got, err)
		}
	}
	for _, bad := range []string{"", "ABCD", strings.Repeat("U", 32), strings.Repeat("A", 33), strings.Repeat("A", 31) + "é"} {
		if got, err := ParseKey(bad); err == nil {
			t.Errorf("%q read as %q", bad, got)
		}
	}
}
