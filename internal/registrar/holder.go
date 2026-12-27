// SPDX-License-Identifier: AGPL-3.0-only

package registrar

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ErrPhone means that a telephone number is not written as others all over the world need it.
var ErrPhone = errors.New("the telephone number has to begin with the code of the country, such as +49 30 1234567")

// callingCodes are those of one digit and of two. All others have three.
var callingCodes = strings.Fields("1 7 20 27 30 31 32 33 34 36 39 40 41 43 44 45 46 47 48 49 51 52 53 54 55 56 57 58 60 61 62 63 64 65 66 81 82 84 86 90 91 92 93 94 95 98")

// Phone reads a telephone number as people write it, and returns it as "+49 30 1234567": the
// code of the country, that of the town, and the rest.
func Phone(text string) (string, error) {
	text = strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(text, "00"); ok {
		text = "+" + rest
	}
	// Many write +49 (0)30, which nobody can dial.
	text = strings.Replace(text, "(0)", " ", 1)
	rest, ok := strings.CutPrefix(text, "+")
	if !ok {
		return "", ErrPhone
	}
	parts := strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune(" -./()\u00a0\u202f", r) })
	digits := strings.Join(parts, "")
	// E.164 has room for 15 digits.
	if strings.Trim(digits, "0123456789") != "" || len(digits) < 7 || len(digits) > 15 || digits[0] == '0' {
		return "", ErrPhone
	}
	code := digits[:3]
	for _, n := range []int{1, 2} {
		if slices.Contains(callingCodes, digits[:n]) {
			code = digits[:n]
		}
	}
	number := digits[len(code):]
	// The code of the town is what stands apart, if somebody wrote it so. Otherwise three
	// digits are a guess that does no harm: all that counts is the whole.
	town := 3
	if len(parts) > 2 && parts[0] == code && len(parts[1]) < len(number) {
		town = len(parts[1])
	}
	return "+" + code + " " + number[:town] + " " + number[town:], nil
}

// PhoneParts takes apart what Phone returned.
func PhoneParts(phone string) (country, town, number string) {
	country, rest, _ := strings.Cut(phone, " ")
	town, number, _ = strings.Cut(rest, " ")
	return country, town, strings.ReplaceAll(number, " ", "")
}

var (
	numberLast  = regexp.MustCompile(`^(.*\D)[ ,]\s*(\d{1,5})\s*([^\d\s].{0,30}|)$`)
	numberFirst = regexp.MustCompile(`^(\d{1,5})([A-Za-z]?),? +(\D.*)$`)
)

// StreetParts takes a street apart from the number of the house and what is behind that, for
// registrars that want them so. If there is no number, all of it is the street.
func StreetParts(line string) (street, number, suffix string) {
	line = strings.Join(strings.Fields(line), " ")
	if m := numberFirst.FindStringSubmatch(line); m != nil {
		return m[3], m[1], m[2]
	}
	if m := numberLast.FindStringSubmatch(line); m != nil {
		return strings.TrimRight(m[1], " ,"), m[2], strings.TrimLeft(m[3], " ,")
	}
	return line, "", ""
}

// inEU are the countries in which a holder of .eu can be, or of which they are a citizen.
var inEU = strings.Fields("AT BE BG CY CZ DE DK EE ES FI FR GR HR HU IE IS IT LI LT LU LV MT NL NO PL PT RO SE SI SK")

// InEU says whether whoever is in a country can have a domain that ends in .eu: it is one of
// the EU, or Iceland, Liechtenstein or Norway.
func InEU(country string) bool { return slices.Contains(inEU, country) }

// USNexus is what ties a holder to the United States, and USPurposes what a domain there is
// for, as the registry of .us numbers them. Firms abroad that do business there are not among
// them, as they have to say more.
var (
	USNexus    = []string{"C11", "C12", "C21"}
	USPurposes = []string{"P1", "P2", "P3", "P4", "P5"}
)

// Answered says whether a holder answered what an ending asks, for the questions that are the
// same at each registrar.
func Answered(h Holder, ending string) error {
	switch ending {
	case "us":
		if !slices.Contains(USNexus, h.Answers[AsksUSNexus]) || !slices.Contains(USPurposes, h.Answers[AsksUSPurpose]) {
			return fmt.Errorf("%w: for .us, somebody has to say what ties them to the United States, and what the domain is for", ErrRefused)
		}
	case "eu":
		if !InEU(h.Country) && !InEU(h.Answers[AsksEUCitizenship]) {
			return fmt.Errorf("%w: .eu is for those who live in the EU, Iceland, Liechtenstein or Norway, or are citizens there", ErrRefused)
		}
	}
	return nil
}
