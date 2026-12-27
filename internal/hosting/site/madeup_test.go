// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"regexp"
	"slices"
	"testing"
)

func TestMadeUp(t *testing.T) {
	word := regexp.MustCompile(`^[a-z]{3,9}$`)
	for name, words := range map[string][]string{"kinds": kinds[:], "things": things[:]} {
		if !slices.IsSorted(words) || len(slices.Compact(slices.Clone(words))) != len(words) {
			t.Errorf("the %s are not sorted, or one is there twice", name)
		}
		for _, w := range words {
			if !word.MatchString(w) {
				t.Errorf("%s has %q", name, w)
			}
		}
	}
	if n := len(kinds) * len(things); n < 10_000 {
		t.Errorf("there are only %d names", n)
	}
	seen := map[string]bool{}
	for range 200 {
		kind, thing := MadeUp(false)
		if CheckName(kind+"-"+thing) != nil {
			t.Errorf("%s-%s cannot be a name", kind, thing)
		}
		seen[kind+thing] = true
	}
	if len(seen) < 180 {
		t.Errorf("200 names are %d different ones", len(seen))
	}
	if _, thing := MadeUp(true); !regexp.MustCompile(`^[a-z]+[1-9][0-9]{1,3}$`).MatchString(thing) {
		t.Errorf("with a number: %s", thing)
	}
}
