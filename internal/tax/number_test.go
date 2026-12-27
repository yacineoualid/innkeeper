// SPDX-License-Identifier: AGPL-3.0-only

package tax

import (
	"errors"
	"testing"
)

func TestParseNumber(t *testing.T) {
	for _, tc := range []struct{ country, text, want, of string }{
		{"DE", "DE 123 456 789", "DE123456789", "DE"},
		{"DE", "123456789", "DE123456789", "DE"},
		{"IE", "6388047v", "IE6388047V", "IE"},
		{"GR", "EL123456789", "EL123456789", "GR"},
		{"GR", "GR 123456789", "EL123456789", "GR"},
		{"AT", "atu12345678", "ATU12345678", "AT"},
		{"BE", "BE 0123.456.789", "BE0123456789", "BE"},
		{"BE", "123.456.789", "BE0123456789", "BE"},
		{"NL", "NL123456789B01", "NL123456789B01", "NL"},
		{"FR", "FR 12 345678901", "FR12345678901", "FR"},
		{"ES", "ESB12345678", "ESB12345678", "ES"},
		{"GB", "XI 123 4567 89", "XI123456789", "GB"},
		{"SE", "SE123456789001", "SE123456789001", "SE"},
		{"RO", "RO-12", "RO12", "RO"},
		{"FR", "DE123456789", "", ""}, // a German one, and not the French FRDE123456789
		{"FR", "FRDE123456789", "FRDE123456789", "FR"},
		{"DE", "12345678", "", ""},
		{"DE", "FR12345678901", "", ""},
		{"GB", "GB123456789", "", ""}, // not in the EU's list since 2021
		{"CH", "CHE-123.456.789 MWST", "", ""},
		{"DE", "", "", ""},
		{"DE", "12345678９", "", ""},
	} {
		got, err := ParseNumber(tc.country, tc.text)
		if tc.want == "" {
			if !errors.Is(err, ErrNumber) {
				t.Errorf("%s %q: %v, %v", tc.country, tc.text, got, err)
			}
			continue
		}
		if err != nil || got.String() != tc.want || got.Country() != tc.of {
			t.Errorf("%s %q: %s of %s, %v, want %s", tc.country, tc.text, got, got.Country(), err, tc.want)
		}
	}
	for _, c := range ratesOfTheEU {
		if _, err := ParseNumber(c.country, "?"); err == nil || err.Error() != "this is no VAT number of "+c.country {
			t.Errorf("the numbers of %s are not known: %v", c.country, err)
		}
	}
}
