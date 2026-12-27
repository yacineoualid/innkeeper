// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"fmt"
	"strings"
	"time"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// Ending is what customers are written about something that ends (ADR-0048).
type Ending struct {
	Language string
	// What is the product, with its project.
	What string
	// Last is the last day on which they have it.
	Last time.Time
	// AtOnce says that the host ended it today, without saying so before.
	AtOnce bool
	// SaidAt is when that was said, in the seller's time zone, and SaidBy by whom. Empty for
	// the host.
	SaidAt time.Time
	SaidBy string
	// Project is the one that is suspended after that day. Empty for none.
	Project string
	// Extras end with it.
	Extras []string
	// Back is what comes back. Nil for nothing.
	Back *salesv1.Money
	// Link is where they see it, and Host who writes.
	Link, Host string
}

type letters struct {
	endsSubject, ends, saidBy, saidHost, until, project, extras, back, mistake string
	onSubject, on                                                              string
	endedSubject, ended, endedAtOnce, endedProject, endedBack                  string
	reason, creditReason                                                       string
	at                                                                         string // a time of day
}

var lettersIn = map[string]letters{
	"en": { //nolint:gosec // words, and no credentials
		endsSubject: "Your contract ends on %s: %s",
		ends:        "%s ends on %s. This email is your confirmation.",
		saidBy:      "It was ended by %s on %s.",
		saidHost:    "Your host ended it on %s.",
		until:       "Until the end of that day, all goes on as before.",
		project:     "After that, the project %s is suspended: its sites and programs stop, and nobody can sign in to it or to its mailboxes. Save what you want to keep before that.",
		extras:      "These end with it: %s.",
		back:        "You were billed %s for the time after that day. A credit note takes that back. What you paid of it already is yours.",
		mistake:     "Is it a mistake? Until that day, you can take it back: %s",
		onSubject:   "Your contract goes on: %s",
		on:          "%s goes on. That it ends on %s was taken back.",

		endedSubject: "Your contract has ended: %s",
		ended:        "%s ended on %s, as was confirmed to you before.",
		endedAtOnce:  "Your host ended %s on %s.",
		endedProject: "The project %s is suspended now. Its data is still there. If you need something of it, answer your host soon.",
		endedBack:    "You were billed %s for the time after that day. A credit note takes that back, and comes with another email. What you paid of it already is yours.",
		reason:       "The contract for this project ended on %s.",
		creditReason: "%s ends on %s.",
		at:           "15:04",
	},
	"de": { //nolint:gosec // words, and no credentials
		endsSubject: "Ihr Vertrag endet am %s: %s",
		ends:        "%s endet am %s. Diese E-Mail ist Ihre Bestätigung.",
		saidBy:      "Gekündigt hat %s am %s.",
		saidHost:    "Ihr Anbieter hat am %s gekündigt.",
		until:       "Bis zum Ende dieses Tages bleibt alles, wie es ist.",
		project:     "Danach wird das Projekt %s gesperrt: Seine Websites und Programme stehen still, und niemand kann sich dort oder in seinen Postfächern anmelden. Sichern Sie vorher, was Sie behalten möchten.",
		extras:      "Damit endet auch: %s.",
		back:        "Für die Zeit nach diesem Tag wurden Ihnen %s berechnet. Dafür bekommen Sie eine Gutschrift. Was Sie davon schon bezahlt haben, gehört Ihnen.",
		mistake:     "War das ein Versehen? Bis zu diesem Tag können Sie es zurücknehmen: %s",
		onSubject:   "Ihr Vertrag läuft weiter: %s",
		on:          "%s läuft weiter. Die Kündigung zum %s wurde zurückgenommen.",

		endedSubject: "Ihr Vertrag ist beendet: %s",
		ended:        "%s endete am %s, wie Ihnen bestätigt wurde.",
		endedAtOnce:  "Ihr Anbieter hat %s zum %s beendet.",
		endedProject: "Das Projekt %s ist jetzt gesperrt. Seine Daten sind noch da. Wenn Sie etwas davon brauchen, melden Sie sich bald bei Ihrem Anbieter.",
		endedBack:    "Für die Zeit nach diesem Tag wurden Ihnen %s berechnet. Dafür bekommen Sie eine Gutschrift mit einer weiteren E-Mail. Was Sie davon schon bezahlt haben, gehört Ihnen.",
		reason:       "Der Vertrag für dieses Projekt endete am %s.",
		creditReason: "%s endet am %s.",
		at:           "15:04 Uhr",
	},
}

func lettersFor(language string) letters {
	if l, ok := lettersIn[language]; ok {
		return l
	}
	return lettersIn[Usual]
}

// Money and Day write an amount and a day as people of a language do.
func Money(language string, m *salesv1.Money) string { return spaced(wordsIn(language).money(m)) }

// Day is a day in a language, such as "3 February 2027".
func Day(language string, t time.Time) string { return wordsIn(language).on(t) }

func spaced(s string) string { return strings.ReplaceAll(s, "\u00A0", " ") }

func write(w *words, host string, parts ...string) string {
	var b strings.Builder
	b.WriteString(w.mailGreeting + "\n\n")
	for _, p := range parts {
		if p != "" {
			b.WriteString(p + "\n\n")
		}
	}
	return b.String() + host + "\n"
}

// Confirm says that something will end.
func (e Ending) Confirm() (subject, text string) {
	l, w := lettersFor(e.Language), wordsIn(e.Language)
	day, at := w.on(e.Last), w.on(e.SaidAt)+", "+e.SaidAt.Format(l.at)
	said := fmt.Sprintf(l.saidHost, at)
	if e.SaidBy != "" {
		said = fmt.Sprintf(l.saidBy, e.SaidBy, at)
	}
	parts := []string{fmt.Sprintf(l.ends, e.What, day), said, l.until}
	if e.Project != "" {
		parts = append(parts, fmt.Sprintf(l.project, e.Project))
	}
	if len(e.Extras) > 0 {
		parts = append(parts, fmt.Sprintf(l.extras, strings.Join(e.Extras, ", ")))
	}
	if e.Back.GetUnits() > 0 {
		parts = append(parts, fmt.Sprintf(l.back, Money(e.Language, e.Back)))
	}
	return fmt.Sprintf(l.endsSubject, day, e.What), write(w, e.Host, append(parts, fmt.Sprintf(l.mistake, e.Link))...)
}

// GoesOn says that it does not end after all.
func (e Ending) GoesOn() (subject, text string) {
	l, w := lettersFor(e.Language), wordsIn(e.Language)
	return fmt.Sprintf(l.onSubject, e.What), write(w, e.Host, fmt.Sprintf(l.on, e.What, w.on(e.Last)))
}

// Ended says that it has ended.
func (e Ending) Ended() (subject, text string) {
	l, w := lettersFor(e.Language), wordsIn(e.Language)
	ended := l.ended
	if e.AtOnce {
		ended = l.endedAtOnce
	}
	parts := []string{fmt.Sprintf(ended, e.What, w.on(e.Last))}
	if e.Project != "" {
		parts = append(parts, fmt.Sprintf(l.endedProject, e.Project))
	}
	if e.Back.GetUnits() > 0 {
		parts = append(parts, fmt.Sprintf(l.endedBack, Money(e.Language, e.Back)))
	}
	return fmt.Sprintf(l.endedSubject, e.What), write(w, e.Host, parts...)
}

// Reason is why a project is suspended, for its people.
func (e Ending) Reason() string {
	return fmt.Sprintf(lettersFor(e.Language).reason, wordsIn(e.Language).on(e.Last))
}

// CreditReason is why a part of a bill comes back.
func (e Ending) CreditReason() string {
	return fmt.Sprintf(lettersFor(e.Language).creditReason, e.What, wordsIn(e.Language).on(e.Last))
}
