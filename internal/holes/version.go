// SPDX-License-Identifier: AGPL-3.0-only

package holes

import (
	"cmp"
	"strings"
)

// Compare says whether a version comes before another (-1), after it (1), or is the same (0). It goes as
// PHP's version_compare, by which WordPress knows that something is newer, but for zeros at the end:
// 5.0 and 5.0.0 are the same here, as people who write of holes mix them up.
func Compare(a, b string) int {
	x, y := parts(a), parts(b)
	for i := range max(len(x), len(y)) {
		if c := partAt(x, i).compare(partAt(y, i)); c != 0 {
			return c
		}
	}
	return 0
}

// part is a number in a version, or a word such as "beta".
type part struct {
	rank int
	// digits has no zeros at the front, so that a longer one is a larger number.
	digits string
}

// The ranks of words, by PHP's order. A version that ends comes after its release candidates, and before its patches.
const (
	rankUnknown = iota
	rankDev
	rankAlpha
	rankBeta
	rankRC
	rankNumber
	rankPatch
)

func (p part) compare(o part) int {
	return cmp.Or(cmp.Compare(p.rank, o.rank), cmp.Compare(len(p.digits), len(o.digits)), cmp.Compare(p.digits, o.digits))
}

func partAt(p []part, i int) part {
	if i < len(p) {
		return p[i]
	}
	return part{rank: rankNumber}
}

// parts splits a version at dots, dashes, underscores and pluses, and between digits and letters.
func parts(v string) []part {
	var out []part
	v = strings.ToLower(strings.TrimSpace(v))
	// As in v1.2.
	if len(v) > 1 && v[0] == 'v' && isDigit(v[1]) {
		v = v[1:]
	}
	for i := 0; i < len(v); {
		j := i
		switch {
		case isDigit(v[i]):
			for j < len(v) && isDigit(v[j]) {
				j++
			}
			out = append(out, part{rank: rankNumber, digits: strings.TrimLeft(v[i:j], "0")})
		case isLetter(v[i]):
			for j < len(v) && isLetter(v[j]) {
				j++
			}
			out = append(out, part{rank: wordRank(v[i:j])})
		default:
			j++
		}
		i = j
	}
	return out
}

func isDigit(c byte) bool  { return '0' <= c && c <= '9' }
func isLetter(c byte) bool { return 'a' <= c && c <= 'z' }

func wordRank(w string) int {
	switch w {
	case "dev":
		return rankDev
	case "alpha", "a":
		return rankAlpha
	case "beta", "b":
		return rankBeta
	case "rc", "c":
		return rankRC
	case "pl", "p":
		return rankPatch
	}
	return rankUnknown
}
