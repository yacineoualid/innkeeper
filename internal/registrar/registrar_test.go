// SPDX-License-Identifier: AGPL-3.0-only

package registrar

import (
	"errors"
	"testing"
)

func TestPhone(t *testing.T) {
	for text, want := range map[string]string{
		"+49 30 1234567":          "+49 30 1234567",
		"+49 (0)30 123 45-67":     "+49 30 1234567",
		"0049 30 / 1234567":       "+49 30 1234567",
		"+491711234567":           "+49 171 1234567",
		"+1 (416) 555-0123":       "+1 416 5550123",
		"+1.4165550123":           "+1 416 5550123",
		"+39 06 1234567":          "+39 06 1234567",
		"+353 1 234 5678":         "+353 1 2345678",
		"+423 2345678":            "+423 234 5678",
		" +7 495 123-45-67 ":      "+7 495 1234567",
		"+49\u00a030\u00a0123456": "+49 30 123456",
	} {
		got, err := Phone(text)
		if err != nil || got != want {
			t.Errorf("%q is %q and not %q, %v", text, got, want, err)
		}
		if again, err := Phone(got); err != nil || again != got {
			t.Errorf("%q read again is %q, %v", got, again, err)
		}
		c, a, n := PhoneParts(got)
		if c+" "+a+" "+n != got {
			t.Errorf("%q in parts is %q, %q and %q", got, c, a, n)
		}
	}
	for _, text := range []string{"", "030 1234567", "+", "+49", "+49 30 12x4567", "+0 30 1234567", "+49 30 12345678901234", "tel:+493012345", "+٤٩ 30 1234567"} {
		if got, err := Phone(text); !errors.Is(err, ErrPhone) {
			t.Errorf("%q is %q, %v", text, got, err)
		}
	}
}

func TestStreetParts(t *testing.T) {
	for line, want := range map[string][3]string{
		"Musterstraße 1":           {"Musterstraße", "1", ""},
		"Musterstraße 12a":         {"Musterstraße", "12", "a"},
		"Musterstraße 12 a":        {"Musterstraße", "12", "a"},
		"Straße des 17. Juni 135":  {"Straße des 17. Juni", "135", ""},
		"Hauptstr. 5, Hinterhaus":  {"Hauptstr.", "5", "Hinterhaus"},
		"12 Main Street":           {"Main Street", "12", ""},
		"221B Baker Street":        {"Baker Street", "221", "B"},
		"10, rue de la Paix":       {"rue de la Paix", "10", ""},
		"Calle  Mayor,  7":         {"Calle Mayor", "7", ""},
		"1. Mai-Straße 5":          {"1. Mai-Straße", "5", ""},
		"Rose Cottage":             {"Rose Cottage", "", ""},
		"":                         {"", "", ""},
		"32 Oak Street Suite 5001": {"Oak Street Suite 5001", "32", ""},
	} {
		s, n, x := StreetParts(line)
		if [3]string{s, n, x} != want {
			t.Errorf("%q is %q, %q, %q", line, s, n, x)
		}
	}
}

func TestSplit(t *testing.T) {
	endings := []string{"com", "uk", "co.uk", "de"}
	for name, want := range map[string][2]string{
		"example.com": {"example", "com"}, "example.co.uk": {"example", "co.uk"}, "example.uk": {"example", "uk"},
		"www.example.com": {}, "example.org": {}, "com": {}, ".com": {}, "": {}, "co.uk": {"co", "uk"},
	} {
		label, ending, ok := Split(name, endings)
		if label != want[0] || ending != want[1] || ok != (want[0] != "") {
			t.Errorf("%q is %q and %q, %v", name, label, ending, ok)
		}
	}
	if l, e := Cut("example.co.uk"); l != "example" || e != "co.uk" {
		t.Error(l, e)
	}
}
