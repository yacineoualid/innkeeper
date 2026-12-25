// SPDX-License-Identifier: AGPL-3.0-only

package version

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// releaseRE is a version as Semantic Versioning 2.0 writes it, without build
// metadata, which releases do not have.
var releaseRE = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})(?:-((?:0|[1-9][0-9]{0,8}|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9][0-9]{0,8}|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*))?$`)

// Valid reports whether v is a version such as 0.2.0 or 0.2.0-alpha.1.
func Valid(v string) bool { return len(v) <= 64 && releaseRE.MatchString(v) }

// Compare says which of two versions comes first, as Semantic Versioning does:
// it is negative if that is a, and positive if it is b. Neither may be invalid.
func Compare(a, b string) (int, error) {
	x, y := releaseRE.FindStringSubmatch(a), releaseRE.FindStringSubmatch(b)
	if x == nil || y == nil {
		return 0, fmt.Errorf("%q or %q is not a version", a, b)
	}
	for i := 1; i <= 3; i++ {
		if c := compareNumbers(x[i], y[i]); c != 0 {
			return c, nil
		}
	}
	switch {
	case x[4] == y[4]:
		return 0, nil
	case x[4] == "":
		return 1, nil // a pre-release comes before its release
	case y[4] == "":
		return -1, nil
	}
	p, q := strings.Split(x[4], "."), strings.Split(y[4], ".")
	for i := range min(len(p), len(q)) {
		if c := comparePart(p[i], q[i]); c != 0 {
			return c, nil
		}
	}
	return cmp.Compare(len(p), len(q)), nil
}

// comparePart compares two parts of what follows the hyphen: numbers come
// before words.
func comparePart(a, b string) int {
	an, bn := isNumber(a), isNumber(b)
	switch {
	case an && bn:
		return compareNumbers(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func isNumber(s string) bool { return strings.Trim(s, "0123456789") == "" }

// compareNumbers compares numbers of at most nine digits.
func compareNumbers(a, b string) int {
	x, _ := strconv.Atoi(a)
	y, _ := strconv.Atoi(b)
	return cmp.Compare(x, y)
}

// PreRelease reports whether v is a pre-release, or was built from the commits
// after one: 0.2.0-alpha.1, and 0.2.0-alpha.1.dev.5. What was built after a
// release, such as 0.1.1-dev.5, is not (scripts/version.sh).
func PreRelease(v string) bool {
	m := releaseRE.FindStringSubmatch(v)
	return m != nil && m[4] != "" && m[4] != "dev" && !strings.HasPrefix(m[4], "dev.")
}
