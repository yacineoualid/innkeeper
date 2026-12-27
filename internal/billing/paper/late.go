// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// lateWords are about bills that are not paid in time (ADR-0050).
type lateWords struct {
	firstSubject, first   string // number; number, date, due, owed
	secondSubject, second string
	lastSubject, last     string
	retry                 string // day, way
	online                string // address
	transfer, orTransfer  string // owed
	crossed, answer       string
	too, tooOne           string // bills; owed, number
	cardEnds              string // address
}

var lateIn = map[string]lateWords{
	"en": { //nolint:gosec // words, and no credentials
		firstSubject: "Reminder: invoice %s is not paid yet", first: "Invoice %s of %s was to be paid by %s, and %s are still open. Perhaps it was overlooked.",
		secondSubject: "Second reminder: invoice %s", second: "We wrote to you about invoice %s of %s before. It was to be paid by %s, and %s are still open. Please pay it now.",
		lastSubject: "Last reminder: invoice %s", last: "This is our last reminder about invoice %s of %s. It was to be paid by %s, and %s are still open.",
		retry:    "On %s, we will try once more to take it from your %s.",
		online:   "Pay it by card and in other ways here: %s",
		transfer: "Please transfer %s:", orTransfer: "Or transfer %s:",
		crossed: "If you paid in the last few days, our emails have crossed. Thank you.",
		answer:  "Do you need more time, or is something wrong with the invoice? Answer this email.",
		too:     " What is late already is taken now: %s.", tooOne: "%s for invoice %s",
		cardEnds: "But this card ends before that day. If you have a new one, enter it here: %s",
	},
	"de": { //nolint:gosec // words, and no credentials
		firstSubject: "Erinnerung: Die Rechnung %s ist noch offen", first: "die Rechnung %s vom %s war bis zum %s zu bezahlen, und %s sind noch offen. Vielleicht wurde sie übersehen.",
		secondSubject: "Zweite Mahnung: Rechnung %s", second: "wir haben Ihnen schon einmal wegen der Rechnung %s vom %s geschrieben. Sie war bis zum %s zu bezahlen, und %s sind noch offen. Bitte bezahlen Sie sie jetzt.",
		lastSubject: "Letzte Mahnung: Rechnung %s", last: "das ist unsere letzte Mahnung zur Rechnung %s vom %s. Sie war bis zum %s zu bezahlen, und %s sind noch offen.",
		retry:    "Am %s versuchen wir noch einmal, den Betrag einzuziehen: %s.",
		online:   "Hier können Sie mit Karte und auf anderen Wegen bezahlen: %s",
		transfer: "Bitte überweisen Sie %s:", orTransfer: "Oder überweisen Sie %s:",
		crossed: "Falls Sie in den letzten Tagen bezahlt haben, hat sich diese E-Mail mit Ihrer Zahlung überschnitten. Vielen Dank.",
		answer:  "Brauchen Sie mehr Zeit, oder stimmt etwas mit der Rechnung nicht? Antworten Sie auf diese E-Mail.",
		too:     " Was schon überfällig ist, wird jetzt eingezogen: %s.", tooOne: "%s für die Rechnung %s",
		cardEnds: "Diese Karte läuft aber vorher ab. Wenn Sie eine neue haben, tragen Sie sie hier ein: %s",
	},
}

func lateFor(language string) lateWords {
	if w, ok := lateIn[language]; ok {
		return w
	}
	return lateIn[Usual]
}

// Late writes a letter about the bill, which was not paid in time.
func (p Paper) Late(letter billingv1.LateStep) (subject, text string) {
	d, i := p.Details, p.Details.GetInvoice()
	l, w := lateFor(i.GetLanguage()), wordsIn(i.GetLanguage())
	seller := d.GetParties().GetSeller()
	head, says := l.firstSubject, l.first
	switch letter {
	case billingv1.LateStep_LATE_STEP_SECOND_LETTER:
		head, says = l.secondSubject, l.second
	case billingv1.LateStep_LATE_STEP_LAST_LETTER:
		head, says = l.lastSubject, l.last
	}
	owed := w.money(i.GetOwed())
	parts := []string{fmt.Sprintf(says, i.GetNumber(), w.on(i.GetIssuedOn().AsTime()), w.on(i.GetDueOn().AsTime()), owed)}
	if d.GetTakenOn() != nil {
		parts = append(parts, fmt.Sprintf(l.retry, w.on(d.GetTakenOn().AsTime()), WayName(i.GetLanguage(), d.GetWay())))
	}
	transfer := l.transfer
	if d.GetPayUrl() != "" {
		parts, transfer = append(parts, fmt.Sprintf(l.online, d.GetPayUrl())), l.orTransfer
	}
	if rows := w.transfer(d); len(rows) > 0 {
		how := fmt.Sprintf(transfer, owed) + "\n"
		for _, r := range rows {
			how += fmt.Sprintf("\n  %s: %s", r[0], r[1])
		}
		parts = append(parts, how)
	}
	parts = append(parts, l.crossed)
	if seller.GetEmail() != "" {
		parts = append(parts, l.answer)
	}
	return fmt.Sprintf(head, i.GetNumber()), spaced(write(w, cmp.Or(seller.GetTradeName(), seller.GetName()), parts...))
}

// Open is what is owed for a bill, by the bill's number.
type Open struct {
	Number string
	Owed   *salesv1.Money
}

// LateToo is what somebody agrees to, after Agreement, who has a way to pay kept while bills
// are late. Empty if none are.
func LateToo(language string, late []Open) string {
	if len(late) == 0 {
		return ""
	}
	l, all := lateFor(language), make([]string, len(late))
	for i, b := range late {
		all[i] = fmt.Sprintf(l.tooOne, Money(language, b.Owed), b.Number)
	}
	return fmt.Sprintf(l.too, strings.Join(all, ", "))
}

// endsBefore reports whether a way to pay is a card that ends before a day.
func endsBefore(way *billingv1.Way, day time.Time) bool {
	if way.GetEndsYear() == 0 || way.GetEndsMonth() == 0 {
		return false
	}
	// It is good until the last day of its month.
	return !day.Before(time.Date(int(way.GetEndsYear()), time.Month(way.GetEndsMonth())+1, 1, 0, 0, 0, 0, time.UTC))
}
