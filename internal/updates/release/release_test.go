// SPDX-License-Identifier: AGPL-3.0-only

package release

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	long := strings.Repeat("ä", 600)
	r, err := Parse([]byte(`{"version": "0.2.0", "date": "2026-12-25", "from": "0.1.0", "more": 1,
		"changes": [{"kind": "feature", "text": "A\n<b>page</b>\u0007 for\u202e you"}, {"kind": "else", "text": "x"}, {"kind": "fix", "text": "`+long+`"}],
		"security": [{"version": "0.1.1", "text": "one"}, {"version": "?", "text": "x"}, {"version": "0.2.0", "text": "two"}]}`), "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Changes) != 2 || r.Changes[0].Text != "A <b>page</b> for you" || r.Changes[1].Text != long[:1000]+"…" {
		t.Errorf("changes %+v", r.Changes)
	}
	for installed, want := range map[string][]string{
		"0.1.0": {"one", "two"}, "0.1.1": {"two"}, "0.1.2-dev.3": {"two"}, "0.2.0-alpha.1": {"two"}, "0.2.0": nil, "0.3.0": nil, "dev": nil,
	} {
		if got := r.Mends(installed); !slices.Equal(got, want) {
			t.Errorf("for %s it mends %q, want %q", installed, got, want)
		}
	}
	for name, text := range map[string]string{
		"not JSON": `x`, "another version": `{"version": "0.2.1", "date": "2026-12-25", "from": "0.1.0"}`,
		"no oldest version": `{"version": "0.2.0", "date": "2026-12-25"}`, "no date": `{"version": "0.2.0", "from": "0.1.0", "date": "today"}`,
		"too large": `{"version": "0.2.0", "date": "2026-12-25", "from": "0.1.0", "x": "` + strings.Repeat("x", MaxBytes) + `"}`,
	} {
		if _, err := Parse([]byte(text), "0.2.0"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	many := strings.Repeat(`{"kind": "fix", "text": "x"},`, 2*MaxChanges)
	r, err = Parse(fmt.Appendf(nil, `{"version": "0.2.0", "date": "2026-12-25", "from": "0.1.0", "changes": [%s]}`, strings.TrimSuffix(many, ",")), "0.2.0")
	if err != nil || len(r.Changes) != MaxChanges {
		t.Errorf("%d changes, %v", len(r.Changes), err)
	}
}
