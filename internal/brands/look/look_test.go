// SPDX-License-Identifier: AGPL-3.0-only

package look

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestGrounds: the grounds are those of the design system. If somebody changes them there, the looks
// have to be made anew.
func TestGrounds(t *testing.T) {
	b, err := os.ReadFile("../../../web/packages/tokens/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	light, dark, _ := strings.Cut(string(b), "@media (prefers-color-scheme: dark)")
	role := func(css, name string) string {
		m := regexp.MustCompile(`--ik-` + name + `: (#[0-9A-F]{6});`).FindStringSubmatch(css)
		if m == nil {
			t.Fatalf("there is no %s", name)
		}
		return m[1]
	}
	for name, is := range map[string][2]string{
		"canvas": {role(light, "canvas"), lightCanvas}, "side": {role(light, "side"), lightSide}, "open": {role(light, "open"), white}, "surface": {role(light, "surface"), white}, "raised": {role(light, "raised"), white},
		"canvas in the dark": {role(dark, "canvas"), darkCanvas}, "side in the dark": {role(dark, "side"), darkSide}, "open in the dark": {role(dark, "open"), darkOpen}, "surface in the dark": {role(dark, "surface"), darkSurface}, "raised in the dark": {role(dark, "raised"), darkRaised},
		"ink": {role(light, "fg"), ink}, "danger": {role(light, "danger"), danger}, "danger in the dark": {role(dark, "danger"), danger},
	} {
		if is[0] != is[1] {
			t.Errorf("the %s is %s there, and %s here", name, is[0], is[1])
		}
	}
	// The roles that a look has are all that carry the brand.
	css, err := Of("#1A5FB4")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"primary", "primary-hover", "on-primary", "primary-fg", "primary-soft", "focus"} {
		role(light, name)
		if n := strings.Count(css.CSS(), "--ik-"+name+": #"); n != 3 {
			t.Errorf("%s stands there %d times", name, n)
		}
	}
}

// TestEveryColour: whatever colour a host has, its panel can be read.
func TestEveryColour(t *testing.T) {
	step := 15 // 5,832 colours; the trial of ADR-0067 took steps of 5
	if testing.Short() {
		step = 51
	}
	least := func(colour, what, a string, need float64, grounds ...string) {
		t.Helper()
		for _, g := range grounds {
			if c := contrast(a, g); c < need {
				t.Errorf("%s: %s %s on %s has %.2f", colour, what, a, g, c)
			}
		}
	}
	for r := 0; r < 256; r += step {
		for g := 0; g < 256; g += step {
			for b := 0; b < 256; b += step {
				colour := fmt.Sprintf("#%02X%02X%02X", r, g, b)
				l, err := Of(colour)
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range []struct {
					Colours
					on    ground
					quiet string // the words that are less loud, which also lie on what is chosen
				}{{l.Light, lightGround, "#625B55"}, {l.Dark, darkGround, "#B5ACA4"}} {
					least(colour, "a button", x.Primary, 3, x.on.under...)
					least(colour, "the focus", x.Focus, 3, x.on.under...)
					least(colour, "a link", x.PrimaryText, 4.5, append([]string{x.PrimarySoft}, x.on.under...)...)
					least(colour, "a link above", x.PrimaryText, 4.5, x.on.above...)
					least(colour, "words on what is chosen", x.quiet, 4.5, x.PrimarySoft)
					least(colour, "words", x.OnPrimary, 4.5, x.Primary, x.PrimaryHover)
					if x.Primary == x.PrimaryHover {
						t.Errorf("%s: nobody sees that the pointer is on it", colour)
					}
				}
			}
		}
	}
}

func TestOf(t *testing.T) {
	for given, want := range map[string]string{"#76232f": "#76232F", "0B5FFF": "#0B5FFF", " #abc ": "#AABBCC", "": "", "red": "", "#12345": "", "#1234567": "", "#GGGGGG": "", "#12345é": ""} {
		if got, err := Parse(given); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", given, got, err)
		}
	}
	if _, err := Of("url(//evil.example)"); err == nil {
		t.Error("anything is a colour")
	}
	for colour, want := range map[string]struct {
		light string
		near  bool
	}{
		"#76232F": {"#76232F", false}, // our own stays as it is
		"#0B5FFF": {"#0B5FFF", false},
		"#C5221A": {"#C5221A", true},
		"#E3000F": {"#E3000F", true},
		"#00A86B": {"", false},
		"#FFFFFF": {"", false},
	} {
		l, err := Of(colour)
		if err != nil || want.light != "" && l.Light.Primary != want.light || l.NearDanger != want.near {
			t.Errorf("%s: %+v, %v", colour, l, err)
		}
	}
	l, err := Of("#0B5FFF")
	if err != nil {
		t.Fatal(err)
	}
	css := l.CSS()
	for _, want := range []string{"html[data-brand] {\n  --ik-primary: #0B5FFF;\n", "@media (prefers-color-scheme: dark) {\n  html[data-brand]:root:not([data-theme=\"light\"]) {\n    --ik-primary: ", "html[data-brand]:root[data-theme=\"dark\"] {\n  --ik-primary: "} {
		if !strings.Contains(css, want) {
			t.Errorf("no %q in %s", want, css)
		}
	}
}
