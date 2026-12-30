// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// Amount is a sum of money as WHMCS keeps it, in ten-thousandths, so that
// nothing is rounded.
type Amount int64

// ParseAmount reads a decimal number with up to four decimals.
func ParseAmount(s string) (Amount, bool) {
	s = strings.TrimSpace(s)
	negative := strings.HasPrefix(s, "-")
	if negative || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	whole, part, _ := strings.Cut(s, ".")
	if len(part) > 4 {
		if strings.Trim(part[4:], "0") != "" {
			return 0, false
		}
		part = part[:4]
	}
	for len(part) < 4 {
		part += "0"
	}
	n, err := strconv.ParseInt(whole+part, 10, 64)
	if err != nil || whole == "" || len(whole) > 13 || strings.ContainsAny(whole+part, "+-") {
		return 0, false
	}
	if negative {
		n = -n
	}
	return Amount(n), true
}

// String is the amount with two decimals, or as many as it needs.
func (a Amount) String() string {
	sign, n := "", uint64(a) //nolint:gosec // turned round below
	if a < 0 {
		sign, n = "-", -n
	}
	part := strings.TrimRight(fmt.Sprintf("%04d", n%10_000), "0")
	for len(part) < 2 {
		part += "0"
	}
	return fmt.Sprintf("%s%d.%s", sign, n/10_000, part)
}

// Cents is the amount in hundredths, and whether that is all of it.
func (a Amount) Cents() (int64, bool) { return int64(a / 100), a%100 == 0 }

// plus never wraps round: what is too much stays the most that there is.
func (a Amount) plus(b Amount) Amount {
	switch s := a + b; {
	case b > 0 && s < a:
		return math.MaxInt64
	case b < 0 && s > a:
		return -math.MaxInt64
	default:
		return s
	}
}

func (a Amount) less(b Amount) Amount {
	if b == math.MinInt64 {
		return math.MaxInt64
	}
	return a.plus(-b)
}

// part is of/whole of the amount, rounded to a hundredth, and a half away from zero, as
// PHP does it.
func (a Amount) part(of, whole int64) Amount {
	if of <= 0 || whole <= 0 {
		return 0
	}
	n := uint64(a) //nolint:gosec // turned round below
	if a < 0 {
		n = -n
	}
	hi, lo := bits.Mul64(n, uint64(of))
	by := uint64(whole) * 100
	lo, more := bits.Add64(lo, by/2, 0)
	hi += more
	if hi >= by {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, by)
	if q > math.MaxInt64/100 {
		q = math.MaxInt64 / 100
	}
	if a < 0 {
		return -Amount(q) * 100
	}
	return Amount(q) * 100
}
