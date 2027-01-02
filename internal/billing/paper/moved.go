// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"fmt"
	"strings"
	"time"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// movedWords are for whoever has come here from another billing program (ADR-0071, decision 19).
type movedWords struct {
	subject, news, invited, known string
	card, enter                   string
	open, opens, credit, ask      string
}

var movedIn = map[string]movedWords{
	"en": { //nolint:gosec // words, and no credentials
		subject: "%s: your account has a new address",
		news: "Our customer area is a new one. Your sites, your emails, your prices and the days on which you pay stay as they are.\n\n" +
			"From now on, you find all of it in one place: what you have, your invoices, and those from before.",
		invited: "With this link you get in. It works once, until %s:\n\n%s\n\n" +
			"There is no password any more. Your phone or your computer signs you in, with your fingerprint, your face or a PIN. Whoever has the link can use it: do not pass it on.",
		known:  "You have an account there already. Sign in as you do it today:\n\n%s",
		card:   "Your %s came along. What is due from now on is paid with it on its day, as before.",
		enter:  "The card that you had saved did not come along: only you can give it to us. If you want to pay with it, enter it there once, under Bills. Until then, you get each invoice as usual, and pay it in another way.",
		open:   "Still to be paid: %s. You find the invoice there, with the number that it had.",
		opens:  "Still to be paid: %[2]s, for %[1]d invoices. You find them there, with the numbers that they had.",
		credit: "You have a credit of %s. It pays your next invoice.",
		ask:    "If something is not as it should be, please answer this email.",
	},
	"de": { //nolint:gosec // words, and no credentials
		subject: "%s: Ihr Kundenkonto hat eine neue Adresse",
		news: "Unser Kundenbereich ist neu. Ihre Websites, Ihre E-Mails, Ihre Preise und die Tage, an denen Sie zahlen, bleiben, wie sie sind.\n\n" +
			"Ab jetzt finden Sie alles an einem Ort: was Sie bei uns haben, Ihre Rechnungen, und die von früher.",
		invited: "Mit diesem Link kommen Sie hinein. Er funktioniert einmal, bis %s:\n\n%s\n\n" +
			"Ein Passwort gibt es nicht mehr. Ihr Telefon oder Ihr Computer meldet Sie an, mit Fingerabdruck, Gesicht oder PIN. Wer den Link hat, kann ihn benutzen: Geben Sie ihn nicht weiter.",
		known:  "Sie haben dort schon einen Zugang. Melden Sie sich an wie bisher:\n\n%s",
		card:   "Ihre %s ist mitgekommen. Was ab jetzt fällig wird, wird wie bisher an diesem Tag damit bezahlt.",
		enter:  "Die Karte, die Sie gespeichert hatten, ist nicht mitgekommen: Nur Sie können sie uns geben. Wenn Sie damit bezahlen möchten, geben Sie sie dort einmal ein, unter „Rechnungen“. Bis dahin erhalten Sie jede Rechnung wie gewohnt und bezahlen sie auf einem anderen Weg.",
		open:   "Noch zu bezahlen: %s. Sie finden die Rechnung dort, mit der Nummer, die sie hatte.",
		opens:  "Noch zu bezahlen: %[2]s für %[1]d Rechnungen. Sie finden sie dort, mit den Nummern, die sie hatten.",
		credit: "Sie haben ein Guthaben von %s. Damit wird Ihre nächste Rechnung bezahlt.",
		ask:    "Wenn etwas nicht stimmt, antworten Sie bitte auf diese E-Mail.",
	},
}

// MovedLetter is what whoever has come here from another billing program is written: once, by the host, when it wants.
type MovedLetter struct {
	Language string
	// Link is where they get in: with an invitation, until Until, or as before if that is nil.
	Link  string
	Until *time.Time
	// Card is the one that came along. AskCard says that they had one, and that it did not.
	Card    *billingv1.Way
	AskCard bool
	// Open is what is still to be paid, for so many bills, and Credit what they have. Nil for nothing.
	Open   *salesv1.Money
	Bills  int
	Credit *salesv1.Money
	// Note is what the host has to say besides, and Host who writes.
	Note, Host string
}

// ToIt is what the button says.
func (m MovedLetter) ToIt() string {
	if m.Language == "de" {
		return "Kundenbereich öffnen"
	}
	return "Open my panel"
}

// Letter writes it.
func (m MovedLetter) Letter() (subject, text string) {
	w, ok := movedIn[m.Language]
	if !ok {
		w = movedIn[Usual]
	}
	l := wordsIn(m.Language)
	parts := []string{l.mailGreeting, w.news}
	if m.Until != nil {
		parts = append(parts, fmt.Sprintf(w.invited, l.on(m.Until.UTC()), m.Link))
	} else {
		parts = append(parts, fmt.Sprintf(w.known, m.Link))
	}
	if m.Card != nil {
		parts = append(parts, fmt.Sprintf(w.card, WayName(m.Language, m.Card)))
	} else if m.AskCard {
		parts = append(parts, w.enter)
	}
	switch {
	case m.Open == nil:
	case m.Bills == 1:
		parts = append(parts, fmt.Sprintf(w.open, l.money(m.Open)))
	default:
		parts = append(parts, fmt.Sprintf(w.opens, m.Bills, l.money(m.Open)))
	}
	if m.Credit != nil {
		parts = append(parts, fmt.Sprintf(w.credit, l.money(m.Credit)))
	}
	if m.Note != "" {
		parts = append(parts, m.Note)
	}
	parts = append(parts, w.ask, m.Host)
	clean := func(s string) string { return strings.ReplaceAll(s, "\u00A0", " ") }
	return clean(fmt.Sprintf(w.subject, m.Host)), clean(strings.Join(parts, "\n\n") + "\n")
}
