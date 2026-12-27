// SPDX-License-Identifier: AGPL-3.0-only

package suspend

import (
	"cmp"
	"fmt"
	"strings"
)

// Ground is why the staff suspend a project (ADR-0052, decision 24).
type Ground string

// The grounds.
const (
	BrokenInto Ground = "broken_into"
	Law        Ground = "law"
	Terms      Ground = "terms"
	Other      Ground = "other"
)

// Found is how the host came to know of it.
type Found string

// The ways to know of it.
const (
	Reported Found = "reported"
	Looked   Found = "looked"
	Program  Found = "program"
)

// Why is what a project's people are told about why it is suspended.
type Why struct {
	// Text is what happened. Empty for no reason.
	Text   string
	Ground Ground
	// Basis is the law or the clause, and Because why it applies.
	Basis, Because string
	Found          Found
	// ForGood says that it is not meant to end.
	ForGood bool
}

// Owed reports whether the EU wants the project's owners to hear of it, with the reasons (article
// 17 of the Digital Services Act).
func (w Why) Owed() bool { return w.Ground == Law || w.Ground == Terms }

// Letter is what a project's owners are written about that it is suspended, or goes on.
type Letter struct {
	Host    Host
	Project string
	Why     Why
	// Again says that it was suspended already, for something else.
	Again bool
}

// Host is who hosts a project, for its owners.
type Host struct {
	// Name is empty if nobody said it, and so is Email, where a person reads what they write.
	Name, Email string
	// Language is what the owners read.
	Language string
	// USA says that the law of the USA counts for copyright there.
	USA bool
}

type letterWords struct {
	goesOnSubject, goesOn        string
	subject, again               string
	stopped, whatStops, forNow   string
	forGood, happened            string
	found                        map[Found]string
	person                       string
	law, terms                   string
	wrong, writeTo, write, court string
	usa                          string
	host                         string
	brokenInto                   string
	answer                       string
}

var letters = map[string]letterWords{
	"en": {
		goesOnSubject: "Your project %s goes on",
		goesOn:        "Your project %s is no longer suspended. Its sites and programs run again, as they did before, and you can sign in to it and to its mailboxes.",
		subject:       "Your project %s is suspended", again: "Your project %s is suspended: news",
		stopped:   "%s has suspended your project %s.",
		whatStops: "Its sites show everywhere that they are not available, nothing of it runs, and nobody can sign in to it or to its mailboxes. Nothing was removed, and mail that comes in is kept.",
		forNow:    "This is so until everything is put right.", forGood: "This is not meant to end. If you need data that is in the project, write to us.",
		happened: "What happened:",
		found: map[Found]string{
			Reported: "Somebody reported it to us.", Looked: "We saw it ourselves. Nobody reported it.", Program: "A program that looks for such things found it.",
		},
		person: "A person decided about it, and not a program.",
		law:    "This is against the law: %s", terms: "This is against our terms: %s",
		wrong: "If you think that this is wrong,", writeTo: "write to us at %s and say why. A person reads it and looks at it again.", write: "write to us and say why. A person reads it and looks at it again.",
		court:      "You can also have a court look at it.",
		usa:        "If it is about copyright, the law of the USA lets you send a counter notification: with your signature, name, address and telephone number, what was taken down and where it was, a statement under penalty of perjury that you believe in good faith that this was a mistake, and your consent to the jurisdiction of the federal court for your address. We pass it on. If they do not tell us that they have gone to court, we put it back after 10 to 14 business days.",
		brokenInto: "It looks as if somebody has broken into it. What should be done about it is above.",
		answer:     "This address does not read emails.", host: "Your host",
	},
	"de": {
		goesOnSubject: "Ihr Projekt %s läuft weiter",
		goesOn:        "Ihr Projekt %s ist nicht mehr gesperrt. Seine Websites und Programme laufen wieder wie zuvor, und Sie können sich dort und in den Postfächern anmelden.",
		subject:       "Ihr Projekt %s ist gesperrt", again: "Ihr Projekt %s ist gesperrt: Neues dazu",
		stopped:   "%s hat Ihr Projekt %s gesperrt.",
		whatStops: "Seine Websites zeigen überall, dass sie nicht erreichbar sind, nichts darin läuft, und niemand kann sich dort oder in den Postfächern anmelden. Es wurde nichts gelöscht, und eingehende E-Mails werden aufbewahrt.",
		forNow:    "Das gilt, bis alles in Ordnung gebracht ist.", forGood: "Das soll nicht mehr enden. Wenn Sie Daten aus dem Projekt brauchen, schreiben Sie uns.",
		happened: "Was geschehen ist:",
		found: map[Found]string{
			Reported: "Jemand hat es uns gemeldet.", Looked: "Wir haben es selbst bemerkt. Niemand hat es gemeldet.", Program: "Ein Programm, das nach so etwas sucht, hat es gefunden.",
		},
		person: "Entschieden hat darüber ein Mensch und kein Programm.",
		law:    "Das verstößt gegen das Gesetz: %s", terms: "Das verstößt gegen unsere Bedingungen: %s",
		wrong: "Wenn Sie das für falsch halten,", writeTo: "schreiben Sie uns an %s, und sagen Sie, warum. Ein Mensch liest es und sieht es sich noch einmal an.", write: "schreiben Sie uns, und sagen Sie, warum. Ein Mensch liest es und sieht es sich noch einmal an.",
		court:      "Sie können es auch von einem Gericht prüfen lassen.",
		usa:        "Geht es um das Urheberrecht, können Sie nach dem Recht der USA eine Gegendarstellung (counter notification) schicken: mit Ihrer Unterschrift, Name, Anschrift und Telefonnummer, was gesperrt wurde und wo es war, einer Erklärung unter Strafandrohung für Meineid, dass Sie in gutem Glauben einen Irrtum annehmen, und Ihrer Zustimmung zur Zuständigkeit des Bundesgerichts für Ihre Anschrift. Wir leiten sie weiter. Teilt uns die andere Seite nicht mit, dass sie vor Gericht gegangen ist, geben wir es nach 10 bis 14 Werktagen wieder frei.",
		brokenInto: "Es sieht so aus, als sei jemand dort eingebrochen. Was dagegen zu tun ist, steht oben.",
		answer:     "Diese Adresse liest keine E-Mails.", host: "Ihr Anbieter",
	},
}

func (l Letter) words() letterWords {
	if w, ok := letters[l.Host.Language]; ok {
		return w
	}
	return letters["en"]
}

// GoesOn is the letter once a project is not suspended any more.
func (l Letter) GoesOn() (subject, text string) {
	w := l.words()
	return fmt.Sprintf(w.goesOnSubject, l.Project), fmt.Sprintf(w.goesOn, l.Project) + "\n"
}

// Suspended is the letter once a project is suspended. For the law and for the terms, it has all that
// article 17 of the Digital Services Act wants: what is restricted, where and for how long; what
// happened, whether somebody reported it, and what part programs had in it; the law or the clause
// and why it applies; and what the owners can do about it.
func (l Letter) Suspended() (subject, text string) {
	w := l.words()
	subject = fmt.Sprintf(w.subject, l.Project)
	if l.Again {
		subject = fmt.Sprintf(w.again, l.Project)
	}
	lasts := w.forNow
	if l.Why.ForGood {
		lasts = w.forGood
	}
	parts := []string{fmt.Sprintf(w.stopped, cmp.Or(l.Host.Name, w.host), l.Project) + " " + w.whatStops + " " + lasts, w.happened + "\n\n" + indent(l.Why.Text)}
	if how := w.found[l.Why.Found]; how != "" {
		parts = append(parts, how+" "+w.person)
	} else if l.Why.Owed() {
		parts = append(parts, w.person)
	}
	switch l.Why.Ground {
	case Law:
		parts = append(parts, fmt.Sprintf(w.law, l.Why.Basis)+"\n\n"+indent(l.Why.Because))
	case Terms:
		parts = append(parts, fmt.Sprintf(w.terms, l.Why.Basis)+"\n\n"+indent(l.Why.Because))
	case BrokenInto:
		parts = append(parts, w.brokenInto)
	}
	what := w.wrong + " " + w.write
	if l.Host.Email != "" {
		what = w.wrong + " " + fmt.Sprintf(w.writeTo, l.Host.Email)
	}
	parts = append(parts, what+" "+w.court)
	if l.Host.USA && l.Why.Ground == Law {
		parts = append(parts, w.usa)
	}
	return subject, strings.Join(append(parts, w.answer), "\n\n") + "\n"
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }
