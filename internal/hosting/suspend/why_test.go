// SPDX-License-Identifier: AGPL-3.0-only

package suspend

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestLetter: for the law and for the terms, a letter has every point of article 17 (3) of the
// Digital Services Act.
func TestLetter(t *testing.T) {
	law := Why{Text: "The page /bank asks for passwords.\nIt is not a bank's.", Ground: Law, Basis: "§ 202c StGB", Because: "It collects passwords.\nThat is a crime.", Found: Reported}
	en := Letter{Host: Host{Name: "Ada Hosting", Email: "help@ada.example", Language: "en"}, Project: "shop", Why: law}
	subject, text := en.Suspended()
	if subject != "Your project shop is suspended" {
		t.Error(subject)
	}
	for point, want := range map[string]string{
		"(a) what":           "Ada Hosting has suspended your project shop. Its sites show everywhere that they are not available",
		"(a) for how long":   "until everything is put right",
		"(b) the facts":      "\n  The page /bank asks for passwords.\n  It is not a bank's.\n",
		"(b) after a notice": "Somebody reported it to us.",
		"(c) programs":       "A person decided about it, and not a program.",
		"(d) the law":        "This is against the law: § 202c StGB\n\n  It collects passwords.\n  That is a crime.\n",
		"(f) with the host":  "write to us at help@ada.example and say why. A person reads it",
		"(f) before a court": "have a court look at it",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%s: %q is not in\n%s", point, want, text)
		}
	}
	if strings.Contains(text, "counter notification") {
		t.Error("the law of the USA is in a letter of a host in the EU")
	}

	terms := en
	terms.Why = Why{Text: "It sent 40,000 emails.", Ground: Terms, Basis: "5.2, no spam", Because: "Nobody asked for them.", Found: Program, ForGood: true}
	terms.Host.USA = true
	_, text = terms.Suspended()
	for _, want := range []string{"This is against our terms: 5.2, no spam\n\n  Nobody asked for them.", "A program that looks for such things found it. A person decided about it", "This is not meant to end. If you need data that is in the project, write to us."} {
		if !strings.Contains(text, want) {
			t.Errorf("for the terms: %q is not in\n%s", want, text)
		}
	}
	if strings.Contains(text, "counter notification") {
		t.Error("a spammer is told of counter notifications")
	}
	usa := en
	usa.Host.USA = true
	if _, text = usa.Suspended(); !strings.Contains(text, "counter notification") || !strings.Contains(text, "after 10 to 14 business days") {
		t.Errorf("in the USA:\n%s", text)
	}

	// Without a name and an address, and for something else.
	other := Letter{Project: "shop", Again: true, Why: Why{Text: "Call us.", Ground: Other}}
	subject, text = other.Suspended()
	if subject != "Your project shop is suspended: news" || !strings.HasPrefix(text, "Your host has suspended your project shop.") || !strings.Contains(text, "If you think that this is wrong, write to us and say why.") || strings.Contains(text, "against") {
		t.Errorf("%s\n%s", subject, text)
	}
	broken := Letter{Project: "shop", Why: Why{Text: "Change your passwords.", Ground: BrokenInto}}
	if _, text = broken.Suspended(); !strings.Contains(text, "somebody has broken into it") {
		t.Error(text)
	}

	// In German, all of it is.
	for _, w := range []Why{law, terms.Why, broken.Why, {Text: "x", Found: Looked}} {
		l := usa
		l.Host.Language, l.Why = "de", w
		subject, text = l.Suspended()
		for _, english := range []string{" the ", " you ", " is ", "%!"} {
			if strings.Contains(strings.ReplaceAll(text, w.Text, ""), english) && !strings.Contains(w.Because, english) {
				t.Errorf("in the German letter: %q\n%s", english, text)
			}
		}
		if !strings.Contains(subject, "ist gesperrt") {
			t.Error(subject)
		}
	}
	if s, text := (Letter{Project: "shop", Host: Host{Language: "de"}}).GoesOn(); s != "Ihr Projekt shop läuft weiter" || !strings.Contains(text, "nicht mehr gesperrt") {
		t.Errorf("%s\n%s", s, text)
	}
}

func TestWhyFrom(t *testing.T) {
	const law, reported = hostingv1.SuspensionGround_SUSPENSION_GROUND_LAW, hostingv1.SuspensionFound_SUSPENSION_FOUND_REPORTED
	w, err := WhyFrom(" It asks for passwords. ", &hostingv1.SuspensionGrounds{Ground: law, Basis: " § 202c\n StGB ", Because: "It is one.\r\nReally.", Found: reported, ForGood: true})
	want := Why{Text: "It asks for passwords.", Ground: Law, Basis: "§ 202c StGB", Because: "It is one.\nReally.", Found: Reported, ForGood: true}
	if err != nil || w != want {
		t.Errorf("%+v, %v", w, err)
	}
	if got := GroundsOf(db.Suspension{Ground: "law", Basis: w.Basis, Because: w.Because, Found: "reported", ForGood: true}); got.GetGround() != law || got.GetFound() != reported || got.GetBasis() != w.Basis || got.GetBecause() != w.Because || !got.GetForGood() {
		t.Errorf("back again: %v", got)
	}
	if GroundsOf(db.Suspension{}) != nil {
		t.Error("a bill that is not paid has grounds of the staff's")
	}
	// Whoever says nothing about it, such as a program from before.
	if w, err := WhyFrom("why", nil); err != nil || w.Ground != Other || w.Owed() {
		t.Errorf("without grounds: %+v, %v", w, err)
	}
	for name, g := range map[string]*hostingv1.SuspensionGrounds{
		"no law":           {Ground: law, Because: "x", Found: reported},
		"a long law":       {Ground: law, Basis: strings.Repeat("x", 301), Because: "x", Found: reported},
		"no explanation":   {Ground: law, Basis: "x", Because: " \n", Found: reported},
		"a long one":       {Ground: law, Basis: "x", Because: strings.Repeat("ä", 2001), Found: reported},
		"not how":          {Ground: law, Basis: "x", Because: "x"},
		"signs in between": {Ground: law, Basis: "x", Because: "a\x00b", Found: reported},
		"terms alone":      {Ground: hostingv1.SuspensionGround_SUSPENSION_GROUND_TERMS},
	} {
		if _, err := WhyFrom("why", g); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
}
