// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"fmt"
	"time"
)

// Renewed is what consumers in the United Kingdom are told on the day on which something of theirs
// is renewed for a year or more, or costs its full price for the first time (ADR-0051, decision
// 32). The law says what is in it, and that nothing else is (Digital Markets, Competition and
// Consumers Act 2024, section 266).
type Renewed struct {
	Language, Host string
	// What is what they have, and Project the one that is suspended if they withdraw. Empty for
	// none.
	What, Project string
	// From is the first day of the new period, To its last, and Until that on which they can
	// withdraw.
	From, To, Until time.Time
	// Late says that they did not hear of it on the first day, and so have longer.
	Late bool
	// AllBack says that they pay nothing for the days until they withdraw.
	AllBack bool
	// Panel and Page are where they withdraw, signed in or not.
	Panel, Page string
}

type renewedWords struct {
	subject, goesOn, right, late, how, over, project, back, all, money, nothing string
}

var renewedIn = map[string]renewedWords{
	"en": {
		subject: "Your contract goes on, and you can cancel it until %s: %s",
		goesOn:  "Your contract %s goes on. It was renewed on %s, and runs until %s.",
		right:   "You have the right to cancel it, without a reason and at no cost. This right began on %s, and ends with the end of %s.",
		late:    "As we did not write to you on the first day, you have longer for it than 14 days.",
		how:     "To do so, choose “Withdraw” beside it in your panel:\n%s\n\nOr use this page, without signing in:\n%s",
		over:    "If you do, the contract is over at once.",
		project: "If you do, the contract is over at once, and the project %s is suspended: its sites and programs stop, and nobody can sign in to it or to its mailboxes.",
		back:    "You get back what you paid for the time from %s on, less a part for the days until you cancel, on which you had it.",
		all:     "You get back all that you paid for the time from %s on.",
		money:   "The money goes back to the card or account with which you paid, within 14 days.",
		nothing: "If you want to keep it, you need not do anything.",
	},
	"de": {
		subject: "Ihr Vertrag läuft weiter, und Sie können ihn bis zum %s widerrufen: %s",
		goesOn:  "Ihr Vertrag %s läuft weiter. Er hat sich am %s verlängert und läuft bis zum %s.",
		right:   "Sie können das widerrufen, ohne Angabe von Gründen und ohne Kosten. Dieses Recht begann am %s und endet mit Ablauf des %s.",
		late:    "Weil wir Ihnen nicht am ersten Tag geschrieben haben, haben Sie dafür länger als 14 Tage Zeit.",
		how:     "Wählen Sie dazu in Ihrem Kundenbereich daneben „Withdraw“:\n%s\n\nOder nehmen Sie diese Seite, ohne sich anzumelden:\n%s",
		over:    "Dann ist der Vertrag sofort beendet.",
		project: "Dann ist der Vertrag sofort beendet, und das Projekt %s wird gesperrt: Seine Websites und Programme stehen still, und niemand kann sich dort oder in seinen Postfächern anmelden.",
		back:    "Sie bekommen zurück, was Sie für die Zeit ab dem %s bezahlt haben, abzüglich eines Teils für die Tage bis zum Widerruf, an denen Sie es hatten.",
		all:     "Sie bekommen alles zurück, was Sie für die Zeit ab dem %s bezahlt haben.",
		money:   "Das Geld geht innerhalb von 14 Tagen an die Karte oder das Konto zurück, mit dem Sie bezahlt haben.",
		nothing: "Wenn Sie es behalten möchten, müssen Sie nichts tun.",
	},
}

// Letter is the email.
func (x Renewed) Letter() (subject, text string) {
	w, ok := renewedIn[x.Language]
	if !ok {
		w = renewedIn[Usual]
	}
	in := wordsIn(x.Language)
	right := fmt.Sprintf(w.right, in.on(x.From), in.on(x.Until))
	if x.Late {
		right += " " + w.late
	}
	over := w.over
	if x.Project != "" {
		over = fmt.Sprintf(w.project, x.Project)
	}
	back := fmt.Sprintf(w.back, in.on(x.From))
	if x.AllBack {
		back = fmt.Sprintf(w.all, in.on(x.From))
	}
	return fmt.Sprintf(w.subject, in.on(x.Until), x.What), write(in, x.Host,
		fmt.Sprintf(w.goesOn, x.What, in.on(x.From), in.on(x.To)), right, fmt.Sprintf(w.how, x.Panel, x.Page), over, back+" "+w.money, w.nothing)
}
