// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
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
