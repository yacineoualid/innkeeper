// SPDX-License-Identifier: AGPL-3.0-only

// Package look makes the colours of a brand from one that somebody gives (ADR-0067, decision 13): the
// seven roles of the design system that carry a brand, for a light ground and for a dark one. The
// given colour stays as it is wherever it can be read. Where it cannot, it gets lighter or darker, in
// steps that look even to people (OKLCH), until it has the contrast that its role needs.
package look

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The grounds that the roles lie on, and the inks of the design system
// (web/packages/tokens/src/themes.ts; a test compares them).
const (
	ink   = "#2D2926"
	white = "#FFFFFF"

	lightCanvas = "#FAF6EF"
	darkCanvas  = "#2D2926"
	darkSurface = "#36322E"
	darkRaised  = "#3E3936"

	danger = "#D3010E"
)

// What the guidelines for accessible pages ask for (WCAG 2.2, AA).
const (
	forText = 4.5
	forEdge = 3.0
)

// Colours are those of one ground.
type Colours struct {
	// Primary is what one clicks, PrimaryHover the same with the pointer on it, and OnPrimary the
	// words in it.
	Primary, PrimaryHover, OnPrimary string
	// PrimaryText is for links, and other words on the page itself.
	PrimaryText string
	// Accent is for what is to be seen, such as a number that waits, and OnAccent for words in it.
	Accent, OnAccent string
	// Focus is around what the keyboard has.
	Focus string
}

// Look is what one colour gives.
type Look struct {
	// Colour is the given one, as #RRGGBB.
	Colour      string
	Light, Dark Colours
	// NearDanger says that it is hard to tell from the red of what deletes.
	NearDanger bool
}

var hexColour = regexp.MustCompile(`^#?([0-9A-Fa-f]{6}|[0-9A-Fa-f]{3})$`)

// ErrColour is for people.
var ErrColour = errors.New("enter a colour as six digits, such as #1A5FB4")

// Parse returns a colour as #RRGGBB.
func Parse(s string) (string, error) {
	m := hexColour.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", ErrColour
	}
	d := m[1]
	if len(d) == 3 {
		d = string([]byte{d[0], d[0], d[1], d[1], d[2], d[2]})
	}
	return "#" + strings.ToUpper(d), nil
}

// Of makes the look of a colour.
func Of(colour string) (Look, error) {
	c, err := Parse(colour)
	if err != nil {
		return Look{}, err
	}
	out := Look{Colour: c}
	of := toLCH(c)
	light, ok1 := colours(of, []string{lightCanvas, white}, -0.06)
	dark, ok2 := colours(of, []string{darkCanvas, darkSurface, darkRaised}, 0.06)
	if !ok1 || !ok2 {
		return Look{}, fmt.Errorf("there is no look for the colour %s", c) // a test tries them all, in steps
	}
	out.Light, out.Dark = light, dark
	out.NearDanger = distance(light.Primary, danger) < tooNear
	return out, nil
}

// tooNear is how far apart two colours are that people tell from each other at a glance, in OKLab.
const tooNear = 0.1

// colours finds the roles for some grounds. step is how much lighter what the pointer is on gets.
func colours(of lch, grounds []string, step float64) (Colours, bool) {
	// Buttons lie on the canvas and on cards, and not on what is raised above them.
	under := grounds[:2]
	primary, l, ok := of.nearest(func(v string) bool { return wordsOn(v) != "" && onAll(v, under, forEdge) })
	if !ok {
		return Colours{}, false
	}
	words := wordsOn(primary)
	hover, _, ok1 := lch{l + step, of.c, of.h}.nearest(func(v string) bool { return v != primary && contrast(words, v) >= forText })
	text, _, ok2 := of.nearest(func(v string) bool { return onAll(v, grounds, forText) })
	focus, _, ok3 := of.nearest(func(v string) bool { return onAll(v, under, forEdge) })
	return Colours{
		Primary: primary, PrimaryHover: hover, OnPrimary: words, PrimaryText: text, Focus: focus,
		Accent: lch{accentLight, min(of.c, accentStrong), of.h}.hex(), OnAccent: ink,
	}, ok1 && ok2 && ok3
}

// An accent is light enough for dark words, and not so strong that it hurts.
const accentLight, accentStrong = 0.86, 0.12

func wordsOn(ground string) string {
	for _, words := range []string{white, ink} {
		if contrast(words, ground) >= forText {
			return words
		}
	}
	return ""
}

func onAll(colour string, grounds []string, least float64) bool {
	for _, g := range grounds {
		if contrast(colour, g) < least {
			return false
		}
	}
	return true
}

// CSS is the stylesheet of a look. It holds where the page says that it is a brand's: the console is
// not.
func (l Look) CSS() string {
	rule := func(indent, selector string, c Colours) string {
		var b strings.Builder
		b.WriteString(indent + selector + " {\n")
		for _, r := range [][2]string{
			{"primary", c.Primary},
			{"primary-hover", c.PrimaryHover},
			{"on-primary", c.OnPrimary},
			{"primary-fg", c.PrimaryText},
			{"accent", c.Accent},
			{"on-accent", c.OnAccent},
			{"focus", c.Focus},
		} {
			b.WriteString(indent + "  --ik-" + r[0] + ": " + r[1] + ";\n")
		}
		b.WriteString(indent + "}\n")
		return b.String()
	}
	const page = "html[data-brand]"
	return rule("", page, l.Light) +
		"@media (prefers-color-scheme: dark) {\n" + rule("  ", page+`:root:not([data-theme="light"])`, l.Dark) + "}\n" +
		rule("", page+`:root[data-theme="dark"]`, l.Dark)
}

// The mathematics of colours: sRGB, its luminance (WCAG), and OKLab (Björn Ottosson, 2020).

type rgb struct{ r, g, b float64 } // from 0 to 1, linear

func fromHex(hex string) rgb {
	n, _ := strconv.ParseUint(hex[1:], 16, 32) // Parse has checked it
	part := func(shift uint) float64 {
		v := float64(n>>shift&255) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return rgb{part(16), part(8), part(0)}
}

func (c rgb) hex() string {
	part := func(v float64) int {
		v = max(0, min(1, v))
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		return int(math.Round(v * 255))
	}
	return fmt.Sprintf("#%02X%02X%02X", part(c.r), part(c.g), part(c.b))
}

func contrast(a, b string) float64 {
	luminance := func(hex string) float64 {
		c := fromHex(hex)
		return 0.2126*c.r + 0.7152*c.g + 0.0722*c.b
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func toLab(hex string) (l, a, b float64) {
	c := fromHex(hex)
	x := math.Cbrt(0.4122214708*c.r + 0.5363325363*c.g + 0.0514459929*c.b)
	y := math.Cbrt(0.2119034982*c.r + 0.6806995451*c.g + 0.1073969566*c.b)
	z := math.Cbrt(0.0883024619*c.r + 0.2817188376*c.g + 0.6299787005*c.b)
	return 0.2104542553*x + 0.7936177850*y - 0.0040720468*z,
		1.9779984951*x - 2.4285922050*y + 0.4505937099*z,
		0.0259040371*x + 0.7827717662*y - 0.8086757660*z
}

// distance is how different two colours look.
func distance(x, y string) float64 {
	l1, a1, b1 := toLab(x)
	l2, a2, b2 := toLab(y)
	return math.Sqrt((l1-l2)*(l1-l2) + (a1-a2)*(a1-a2) + (b1-b2)*(b1-b2))
}

// lch is a colour by how light it is, how strong, and which.
type lch struct{ l, c, h float64 }

func toLCH(hex string) lch {
	l, a, b := toLab(hex)
	return lch{l, math.Hypot(a, b), math.Atan2(b, a)}
}

func cubed(v float64) float64 { return v * v * v }

// linear returns the colour, and whether a screen can show it.
func (c lch) linear() (rgb, bool) {
	a, b := c.c*math.Cos(c.h), c.c*math.Sin(c.h)
	x := cubed(c.l + 0.3963377774*a + 0.2158037573*b)
	y := cubed(c.l - 0.1055613458*a - 0.0638541728*b)
	z := cubed(c.l - 0.0894841775*a - 1.2914855480*b)
	out := rgb{
		4.0767416621*x - 3.3077115913*y + 0.2309699292*z,
		-1.2684380046*x + 2.6097574011*y - 0.3413193965*z,
		-0.0041960863*x - 0.7034186147*y + 1.7076147010*z,
	}
	can := true
	for _, v := range []float64{out.r, out.g, out.b} {
		can = can && v >= -0.0005 && v <= 1.0005
	}
	return out, can
}

// hex is the colour as strong as a screen can show it.
func (c lch) hex() string {
	if v, ok := c.linear(); ok {
		return v.hex()
	}
	low, high := 0.0, c.c
	for range 20 {
		c.c = (low + high) / 2
		if _, ok := c.linear(); ok {
			low = c.c
		} else {
			high = c.c
		}
	}
	c.c = low
	v, _ := c.linear()
	return v.hex()
}

// nearest returns the colour that does and is closest in how light it is, and how light that is.
func (c lch) nearest(does func(string) bool) (string, float64, bool) {
	const steps, step = 200, 0.005
	for i := range steps + 1 {
		d := float64(i) * step
		for _, l := range []float64{c.l - d, c.l + d} {
			if l < 0 || l > 1 {
				continue
			}
			if v := (lch{l, c.c, c.h}).hex(); does(v) {
				return v, l, true
			}
		}
	}
	return "", 0, false
}
