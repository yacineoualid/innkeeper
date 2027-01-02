// SPDX-License-Identifier: AGPL-3.0-only

package holes

import (
	"bytes"
	"compress/gzip"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestCompare has versions in PHP's order, but for zeros at the end.
func TestCompare(t *testing.T) {
	order := []string{"0.9", "1.0-foo", "1.0-dev", "1.0-alpha.1", "1.0a2", "1.0-beta", "1.0-beta2", "1.0-rc1", "1.0", "1.0.1", "1.0.9", "1.0.10", "1.0pl1", "1.1", "2.2.10a", "2.2.10", "10.0", "20260102.1"}
	for i, a := range order {
		for j, b := range order {
			want := 0
			switch {
			case i < j:
				want = -1
			case i > j:
				want = 1
			}
			if got := Compare(a, b); got != want {
				t.Errorf("Compare(%q, %q) = %d, want %d", a, b, got, want)
			}
		}
	}
	for _, same := range [][2]string{{"5", "5.0.0"}, {"v1.2", "1.2"}, {"1.02", "1.2"}, {"1.0-RC1", "1.0rc1"}, {"1_2", "1.2"}, {" 1.2 ", "1.2"}, {"", "0"}} {
		if got := Compare(same[0], same[1]); got != 0 {
			t.Errorf("Compare(%q, %q) = %d", same[0], same[1], got)
		}
	}
}

func TestRange(t *testing.T) {
	for _, c := range []struct {
		r       Range
		in, out string
	}{
		{Range{Fixed: "2.5"}, "0.1 2.4.9 2.5-beta", "2.5 2.5.0 3"},
		{Range{To: "2.5"}, "1 2.5 2.5.0", "2.5.1 3"},
		{Range{From: "2", Fixed: "2.5"}, "2 2.0.1", "1.9 2.5"},
		{Range{From: "1.3", To: "1.3"}, "1.3", "1.2 1.3.1"},
		{Range{}, "1 99", ""},
	} {
		for _, v := range strings.Fields(c.in) {
			if !c.r.Has(v) {
				t.Errorf("%v does not have %s", c.r, v)
			}
		}
		for _, v := range strings.Fields(c.out) {
			if c.r.Has(v) {
				t.Errorf("%v has %s", c.r, v)
			}
		}
	}
	if (Hole{In: []Range{{}}}).Has("") {
		t.Error("nobody knows its version, and it has a hole")
	}
}

func list() *List {
	all := func(h Hole, in ...Range) Hole {
		h.In = in
		return h
	}
	return &List{
		Format: Format, Made: time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC), Of: "abc", Terms: "terms",
		Core: Core{Safe: []string{"7.2", "7.1.5", "6.9.12"}, Holes: []Hole{
			all(Hole{CVE: "2026-1", Who: Writer, Points: 50}, Range{Fixed: "7.1.2"}), all(Hole{CVE: "2026-2", Who: Anyone, Points: 80}, Range{From: "7", Fixed: "7.0.4"}),
		}},
		Plugins: map[string]Entry{
			"tulip-forms": {Newest: "2.6", Holes: []Hole{
				all(Hole{CVE: "2026-10", Who: Writer, What: Scripts, Points: 64}, Range{Fixed: "2.5"}),
				all(Hole{CVE: "2026-11", Who: Anyone, What: Database, Points: 75}, Range{To: "2.4.1"}),
				all(Hole{CVE: "2026-12", Who: Anyone, What: Runs, Points: 98, Elsewhere: true}, Range{Fixed: "8.0"}),
			}},
		},
		Themes: map[string]Entry{"tulip-forms": {Holes: []Hole{all(Hole{CVE: "2026-20", Who: Anyone}, Range{Fixed: "9"})}}},
		Titles: map[string][]Hole{
			"tulip forms pro": {all(Hole{CVE: "2026-12", Who: Anyone, What: Runs, Points: 98, Elsewhere: true}, Range{Fixed: "8.0"})},
			"tabs":            {all(Hole{CVE: "2026-30"}, Range{Fixed: "4"})},
		},
	}
}

func numbers(all []Hole) string {
	out := ""
	for _, h := range all {
		out += h.CVE + " "
	}
	return strings.TrimSpace(out)
}

func TestIn(t *testing.T) {
	l := list()
	for _, c := range []struct {
		name string
		item Item
		want string
	}{
		{"the worst first", Item{Plugin, "tulip-forms", "Tulip Forms", "2.4", "", false}, "2026-11 2026-10"},
		{"one is closed", Item{Plugin, "Tulip-Forms", "Tulip Forms", "2.4.9", "", false}, "2026-10"},
		{"all are closed", Item{Plugin, "tulip-forms", "Tulip Forms", "2.6", "", false}, ""},
		{"it came out since the list was made", Item{Plugin, "tulip-forms", "Tulip Forms", "2.7", "2.7", false}, ""},
		{"a paid edition in the same folder", Item{Plugin, "tulip-forms", "Tulip Forms", "7.1", "", false}, "2026-12"},
		{"and in one of its own", Item{Plugin, "tulip-forms-pro", "Tulip Forms PRO – WordPress Plugin", "7.1", "", true}, "2026-12"},
		{"nobody has asked whether WordPress.org has it", Item{Plugin, "my-tabs", "Tabs", "1.0", "", false}, ""},
		{"it does not", Item{Plugin, "my-tabs", "Tabs", "1.0", "", true}, "2026-30"},
		{"a theme of that name", Item{Theme, "tulip-forms", "Tulip", "2.4", "2.4", false}, "2026-20"},
		{"no version", Item{Plugin, "tulip-forms", "Tulip Forms", "", "2.6", false}, ""},
	} {
		if got := numbers(l.In(c.item)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestInCore(t *testing.T) {
	l := list()
	for version, want := range map[string]string{
		"7.2": "safe", "7.1.5": "safe", "6.9.12": "safe", "7.1.6": "safe", // it came out since the list was made
		"7.3": "safe", "7.3-beta1": "safe", "": "safe",
		"7.1.1": "2026-1", "7.0.3": "2026-2 2026-1", "7.1.4": "", "6.9.11": "2026-1", "4.0": "2026-1",
	} {
		found, safe := l.InCore(version)
		if got := numbers(found); safe != (want == "safe") || !safe && got != want {
			t.Errorf("WordPress %s: safe %v, %q, want %q", version, safe, got, want)
		}
	}
}

func TestGrade(t *testing.T) {
	for _, c := range []struct {
		hole           Hole
		alone, in_shop Grade
	}{
		{Hole{Who: Anyone, Points: 75}, Now, Now},
		{Hole{Who: Anyone, Points: 69}, Soon, Soon},
		{Hole{Who: Anyone, Points: 88, Click: true}, Soon, Soon},
		{Hole{Who: Account, Points: 88}, Soon, Now},
		{Hole{Who: Login, Points: 88}, Soon, Soon},
		{Hole{Who: Writer, Points: 88}, Soon, Soon},
		{Hole{Who: Admin, Points: 72}, Better, Better},
		{Hole{Who: Anyone, Points: 31}, Better, Better},
		{Hole{}, Soon, Soon}, // nobody says how bad it is
		{Hole{Who: Admin, Used: true}, Now, Now},
	} {
		if a, s := c.hole.Grade(false), c.hole.Grade(true); a != c.alone || s != c.in_shop {
			t.Errorf("%+v: %d, and %d in a shop; want %d and %d", c.hole, a, s, c.alone, c.in_shop)
		}
	}
}

func TestSays(t *testing.T) {
	for want, h := range map[string]Hole{
		"Anybody can read the database": {Who: Anyone, What: Database},
		"Whoever has an account, such as a customer, can get in as somebody else, or get more rights": {Who: Account, What: Takes},
		"Anybody can trick somebody who is signed in into doing something, with a link":               {Who: Anyone, What: Tricks, Click: true},
		"Anybody can put scripts into its pages, if somebody opens a link or a page for them":         {Who: Anyone, What: Scripts, Click: true},
		"Somebody can do more than they should":                                                       {},
	} {
		if got := h.Says(); got != want {
			t.Errorf("%+v: %q, want %q", h, got, want)
		}
	}
	if !Customers("WooCommerce") || Customers("contact-form-7") {
		t.Error("who gives strangers an account?")
	}
}

func TestTitle(t *testing.T) {
	for in, want := range map[string]string{
		"WP STAGING Pro WordPress Backup Plugin": "wp staging pro backup", "Tabs &#8211; the best": "tabs the best", "The Grid": "the grid", "WordPress Plugin": "", "": "",
	} {
		if got := Title(in); got != want {
			t.Errorf("Title(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRead(t *testing.T) {
	l := list()
	b, err := l.Pack()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := l.Pack(); err != nil || !bytes.Equal(again, b) {
		t.Errorf("the same list is not the same bytes: %v", err)
	}
	got, err := Read(b)
	if err != nil || !reflect.DeepEqual(got, l) || got.Count() != 8 {
		t.Errorf("read: %v, %+v", err, got)
	}
	packed := func(s string) []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		_, _ = z.Write([]byte(s))
		_ = z.Close()
		return b.Bytes()
	}
	if _, err := Read(packed(`{"format":2}`)); !errors.Is(err, ErrFormat) {
		t.Errorf("a newer form: %v", err)
	}
	for name, in := range map[string][]byte{
		"nothing": nil, "no gzip": []byte("{}"), "cut off": b[:len(b)/2], "no JSON": packed("["), "no holes": packed(`{"format":1,"made":"2027-01-02T18:00:00Z"}`),
		"a range that is none": packed(`{"format":1,"plugins":{"a":{"h":[{"v":["1"]}]}}}`), "too large": make([]byte, MaxPacked+1),
	} {
		if _, err := Read(in); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

// FuzzCompare has any versions, as makers write what they like.
func FuzzCompare(f *testing.F) {
	f.Add("1.0", "1.0-beta", "2")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		if Compare(a, b) != -Compare(b, a) || Compare(a, a) != 0 {
			t.Errorf("%q and %q have no order", a, b)
		}
		all := []string{a, b, c}
		slices.SortStableFunc(all, Compare)
		if Compare(all[0], all[1]) > 0 || Compare(all[1], all[2]) > 0 || Compare(all[0], all[2]) > 0 {
			t.Errorf("%q cannot be sorted", all)
		}
	})
}
