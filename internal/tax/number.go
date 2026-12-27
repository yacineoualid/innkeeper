// SPDX-License-Identifier: AGPL-3.0-only

package tax

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Number is a VAT number in the EU, or in Northern Ireland, as VIES takes it.
type Number struct {
	// Prefix is mostly the country's code, but EL for Greece and XI for Northern Ireland.
	Prefix string
	Rest   string
}

// String is the number as invoices have it, such as "DE123456789".
func (n Number) String() string { return n.Prefix + n.Rest }

// Country is the code of the country in ISO 3166: GB for Northern Ireland.
func (n Number) Country() string {
	switch n.Prefix {
	case "EL":
		return "GR"
	case "XI":
		return "GB"
	}
	return n.Prefix
}

// numberForms are how the numbers of each country look, after the prefix (the Commission's
// answers to frequent questions on VIES, number 11).
var numberForms = map[string]*regexp.Regexp{
	"AT": regexp.MustCompile(`^U\d{8}$`),
	"BE": regexp.MustCompile(`^[01]\d{9}$`),
	"BG": regexp.MustCompile(`^\d{9,10}$`),
	"CY": regexp.MustCompile(`^\d{8}[A-Z]$`),
	"CZ": regexp.MustCompile(`^\d{8,10}$`),
	"DE": regexp.MustCompile(`^\d{9}$`),
	"DK": regexp.MustCompile(`^\d{8}$`),
	"EE": regexp.MustCompile(`^\d{9}$`),
	"EL": regexp.MustCompile(`^\d{9}$`),
	"ES": regexp.MustCompile(`^([A-Z]\d{7}[A-Z0-9]|\d{8}[A-Z])$`),
	"FI": regexp.MustCompile(`^\d{8}$`),
	"FR": regexp.MustCompile(`^[A-HJ-NP-Z0-9]{2}\d{9}$`),
	"HR": regexp.MustCompile(`^\d{11}$`),
	"HU": regexp.MustCompile(`^\d{8}$`),
	"IE": regexp.MustCompile(`^(\d[A-Z0-9+*]\d{5}[A-Z]|\d{7}[A-Z]{1,2})$`),
	"IT": regexp.MustCompile(`^\d{11}$`),
	"LT": regexp.MustCompile(`^(\d{9}|\d{12})$`),
	"LU": regexp.MustCompile(`^\d{8}$`),
	"LV": regexp.MustCompile(`^\d{11}$`),
	"MT": regexp.MustCompile(`^\d{8}$`),
	"NL": regexp.MustCompile(`^[A-Z0-9+*]{10}\d{2}$`),
	"PL": regexp.MustCompile(`^\d{10}$`),
	"PT": regexp.MustCompile(`^\d{9}$`),
	"RO": regexp.MustCompile(`^\d{2,10}$`),
	"SE": regexp.MustCompile(`^\d{12}$`),
	"SI": regexp.MustCompile(`^\d{8}$`),
	"SK": regexp.MustCompile(`^\d{10}$`),
	"XI": regexp.MustCompile(`^(\d{9}|\d{12}|(GD|HA)\d{3})$`),
}

// ErrNumber is about a VAT number that cannot be one.
var ErrNumber = errors.New("this is no VAT number")

// ParseNumber reads a VAT number of the EU as people write it: with spaces, dots and
// hyphens, and with or without the country before it. Country is that of its owner.
func ParseNumber(country, text string) (Number, error) {
	prefix := country
	switch country {
	case "GR":
		prefix = "EL"
	case "GB":
		prefix = "XI"
	}
	form, ok := numberForms[prefix]
	if !ok {
		return Number{}, fmt.Errorf("%w: %s is not in the EU", ErrNumber, country)
	}
	rest := strings.ToUpper(strings.NewReplacer(" ", "", ".", "", "-", "", "/", "", "\u00a0", "").Replace(text))
	if country == "GR" && strings.HasPrefix(rest, "GR") {
		rest = "EL" + rest[2:]
	}
	if !strings.HasPrefix(rest, prefix) && len(rest) > 2 {
		// "DE123456789" could be a French number without its FR. It is a German one.
		if other, ok := numberForms[rest[:2]]; ok && other.MatchString(rest[2:]) {
			return Number{}, fmt.Errorf("%w of %s", ErrNumber, country)
		}
	}
	rest = strings.TrimPrefix(rest, prefix)
	if country == "BE" && len(rest) == 9 {
		rest = "0" + rest // as they were before 2005
	}
	if !form.MatchString(rest) {
		return Number{}, fmt.Errorf("%w of %s", ErrNumber, country)
	}
	return Number{prefix, rest}, nil
}
