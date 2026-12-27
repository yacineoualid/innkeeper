// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestWithdrawalWords: no letter lacks a word in a language, or has a place too many or too few.
func TestWithdrawalWords(t *testing.T) {
	same := func(name string, all map[string]reflect.Value) {
		t.Helper()
		usual := all[Usual]
		for language, w := range all {
			for i := range w.NumField() {
				text, field := w.Field(i).String(), w.Type().Field(i).Name
				if text == "" || strings.Count(text, "%") != strings.Count(usual.Field(i).String(), "%") {
					t.Errorf("%s in %s: %s is %q", name, language, field, text)
				}
			}
		}
		if len(all) != len(languages) {
			t.Errorf("%s is in %d languages", name, len(all))
		}
	}
	a, b := map[string]reflect.Value{}, map[string]reflect.Value{}
	for l, w := range withdrawalsIn {
		a[l] = reflect.ValueOf(w)
	}
	for l, w := range renewedIn {
		b[l] = reflect.ValueOf(w)
	}
	same("a withdrawal", a)
	same("a renewal", b)
}

func TestRenewedLetter(t *testing.T) {
	x := Renewed{
		Language: "de", Host: "Ada Hosting", What: "Klein (shop)", Project: "shop", AllBack: true, Late: true, Panel: "https://p", Page: "https://w",
		From: time.Date(2028, 1, 4, 0, 0, 0, 0, time.UTC), To: time.Date(2029, 1, 3, 0, 0, 0, 0, time.UTC), Until: time.Date(2028, 1, 21, 0, 0, 0, 0, time.UTC),
	}
	subject, text := x.Letter()
	if subject != "Ihr Vertrag läuft weiter, und Sie können ihn bis zum 21. Januar 2028 widerrufen: Klein (shop)" {
		t.Errorf("the subject is %s", subject)
	}
	for _, want := range []string{"am 4. Januar 2028 verlängert und läuft bis zum 3. Januar 2029", "länger als 14 Tage", "das Projekt shop wird gesperrt", "alles zurück", "Ada Hosting"} {
		if !strings.Contains(text, want) {
			t.Errorf("without %q, it says\n%s", want, text)
		}
	}
	if strings.Contains(text, "%!") {
		t.Errorf("a place is not filled: %s", text)
	}
}
