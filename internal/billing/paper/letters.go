// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"cmp"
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
	// Domain is one that they have by it, and Registered until when it stays theirs. They can move it
	// before, at Move. Empty for none.
	Domain, Move string
	Registered   time.Time
	// Unpaid is the number of the bill that nobody paid, for which it has ended. Empty for none.
	Unpaid string
	// Take is where they find what is in the project's backups, and Until the day on which it is
	// removed. Empty and nil for not at all.
	Take  string
	Until *time.Time
	// Reseller says that they are one by it.
	Reseller bool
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
	endedUnpaid, endedTake, endedUntil                                         string
	domain, endedDomain                                                        string
	reseller, endedReseller                                                    string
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

		endedSubject:  "Your contract has ended: %s",
		ended:         "%s ended on %s, as was confirmed to you before.",
		endedAtOnce:   "Your host ended %s on %s.",
		endedProject:  "The project %s is suspended now. Its data is still there. If you need something of it, answer your host soon.",
		endedUnpaid:   "%s ended on %s, as invoice %s was not paid. What is left of that invoice is still owed.",
		endedTake:     "The project %s is suspended now. Its data is still there, and you can take it along: %s",
		endedUntil:    "It will be removed around %s. We will write to you a week before.",
		endedBack:     "You were billed %s for the time after that day. A credit note takes that back, and comes with another email. What you paid of it already is yours.",
		domain:        "The domain %s stays registered for you until %s, and is not renewed. Then your site and your mail stop working there, and later anybody can register it. If you want to keep it, move it to another provider before that. You get the code for that here: %s",
		endedDomain:   "The domain %s stays registered for you until %s all the same, and is not renewed. Until then, you can move it to another provider. You get the code for that here: %s",
		reseller:      "After that, you are no reseller any more. If you still have customers then, what they have goes on for now, and you can change nothing there. Tell us before that who is to look after them.",
		endedReseller: "You are no reseller any more. If you still have customers, what they have goes on for now, and you can change nothing there. Tell us who is to look after them.",
		reason:        "The contract for this project ended on %s.",
		creditReason:  "%s ends on %s.",
		at:            "15:04",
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

		endedSubject:  "Ihr Vertrag ist beendet: %s",
		ended:         "%s endete am %s, wie Ihnen bestätigt wurde.",
		endedAtOnce:   "Ihr Anbieter hat %s zum %s beendet.",
		endedProject:  "Das Projekt %s ist jetzt gesperrt. Seine Daten sind noch da. Wenn Sie etwas davon brauchen, melden Sie sich bald bei Ihrem Anbieter.",
		endedUnpaid:   "%s endete am %s, weil die Rechnung %s nicht bezahlt wurde. Was davon noch offen ist, schulden Sie weiterhin.",
		endedTake:     "Das Projekt %s ist jetzt gesperrt. Seine Daten sind noch da, und Sie können sie mitnehmen: %s",
		endedUntil:    "Um den %s wird es entfernt. Eine Woche vorher schreiben wir Ihnen noch einmal.",
		endedBack:     "Für die Zeit nach diesem Tag wurden Ihnen %s berechnet. Dafür bekommen Sie eine Gutschrift mit einer weiteren E-Mail. Was Sie davon schon bezahlt haben, gehört Ihnen.",
		domain:        "Die Domain %s bleibt bis zum %s für Sie registriert und wird nicht verlängert. Dann funktionieren Ihre Website und Ihre E-Mail dort nicht mehr, und später kann jeder sie registrieren. Wenn Sie sie behalten möchten, ziehen Sie sie vorher zu einem anderen Anbieter um. Den Code dafür bekommen Sie hier: %s",
		endedDomain:   "Die Domain %s bleibt trotzdem bis zum %s für Sie registriert und wird nicht verlängert. Bis dahin können Sie sie zu einem anderen Anbieter umziehen. Den Code dafür bekommen Sie hier: %s",
		reseller:      "Danach sind Sie kein Reseller mehr. Haben Sie dann noch Kunden, läuft vorerst weiter, was sie haben, und Sie können dort nichts mehr ändern. Sagen Sie uns vorher, wer sich um sie kümmern soll.",
		endedReseller: "Sie sind kein Reseller mehr. Haben Sie noch Kunden, läuft vorerst weiter, was sie haben, und Sie können dort nichts mehr ändern. Sagen Sie uns, wer sich um sie kümmern soll.",
		reason:        "Der Vertrag für dieses Projekt endete am %s.",
		creditReason:  "%s endet am %s.",
		at:            "15:04 Uhr",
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
	if e.Reseller {
		parts = append(parts, l.reseller)
	}
	if e.Domain != "" {
		parts = append(parts, fmt.Sprintf(l.domain, e.Domain, w.on(e.Registered), e.Move))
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
	if e.Unpaid != "" {
		parts = []string{fmt.Sprintf(l.endedUnpaid, e.What, w.on(e.Last), e.Unpaid)}
	}
	if e.Project != "" {
		project := fmt.Sprintf(l.endedProject, e.Project)
		if e.Take != "" {
			project = fmt.Sprintf(l.endedTake, e.Project, e.Take)
		}
		parts = append(parts, project)
		if e.Until != nil {
			parts = append(parts, fmt.Sprintf(l.endedUntil, w.on(*e.Until)))
		}
	}
	if e.Reseller {
		parts = append(parts, l.endedReseller)
	}
	// One that ends with its contract has an email of its own.
	if e.Domain != "" && e.Registered.Sub(e.Last) > 7*24*time.Hour {
		parts = append(parts, fmt.Sprintf(l.endedDomain, e.Domain, w.on(e.Registered), e.Move))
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

// Change is what customers are written about something that comes in the place of something
// else.
type Change struct {
	Language string
	Was, Is  string
	From     time.Time
	// Back is what a credit note takes back, in the smallest unit, and Bill the number of the
	// new one. Zero and empty for none.
	Back       int64
	Bill       string
	Link, Host string
}

type changeWords struct {
	subject, now, back, bill             string
	planSubject, planned, until, mistake string
	creditReason                         string
}

var changesIn = map[string]changeWords{
	"en": {
		subject: "Your contract has changed: %s", now: "Since %s you have %s, in the place of %s.",
		back: "A credit note takes back what you were billed of the old one for the time after that.", bill: "The bill for the new one is %s.",
		planSubject: "Your contract changes on %s: %s", planned: "From %s on you have %s, in the place of %s. This email is your confirmation.",
		until: "Until then, nothing changes.", mistake: "You can take it back until then: %s", creditReason: "%s was replaced by %s on %s.",
	},
	"de": { //nolint:gosec // words, and no credentials
		subject: "Ihr Vertrag hat sich geändert: %s", now: "Seit %s haben Sie %s, anstelle von %s.",
		back: "Was Ihnen für die Zeit danach vom Alten schon berechnet wurde, nimmt eine Gutschrift zurück.", bill: "Die Rechnung für das Neue ist %s.",
		planSubject: "Ihr Vertrag ändert sich am %s: %s", planned: "Ab %s haben Sie %s, anstelle von %s. Diese E-Mail ist Ihre Bestätigung.",
		until: "Bis dahin ändert sich nichts.", mistake: "Bis dahin können Sie es zurücknehmen: %s", creditReason: "%s wurde durch %s ersetzt, am %s.",
	},
}

func (c Change) words() (changeWords, *words) {
	l, ok := changesIn[c.Language]
	if !ok {
		l = changesIn[Usual]
	}
	return l, wordsIn(c.Language)
}

// Letter says that something changed.
func (c Change) Letter() (subject, text string) {
	l, w := c.words()
	parts := []string{fmt.Sprintf(l.now, since(c.Language, c.From), c.Is, c.Was)}
	if c.Back > 0 {
		parts = append(parts, l.back)
	}
	if c.Bill != "" {
		parts = append(parts, fmt.Sprintf(l.bill, c.Bill))
	}
	return fmt.Sprintf(l.subject, c.Is), write(w, c.Host, parts...)
}

// Confirm says that something will change.
func (c Change) Confirm() (subject, text string) {
	l, w := c.words()
	return fmt.Sprintf(l.planSubject, w.on(c.From), c.Is), write(w, c.Host, fmt.Sprintf(l.planned, since(c.Language, c.From), c.Is, c.Was), l.until, fmt.Sprintf(l.mistake, c.Link))
}

// CreditReason is why a part of a bill comes back.
func (c Change) CreditReason() string {
	l, w := c.words()
	return fmt.Sprintf(l.creditReason, c.Was, c.Is, w.on(c.From))
}

// since is a day after "since" and "from", which in German is in another case.
func since(language string, t time.Time) string {
	if language == "de" {
		return "dem " + wordsIn(language).on(t)
	}
	return wordsIn(language).on(t)
}

// everyIn is how often a price is paid.
var everyIn = map[string]map[string]string{
	"en": {"month": "a month", "quarter": "a quarter", "half_year": "for half a year", "year": "a year", "two_years": "for two years", "three_years": "for three years"},
	"de": {"month": "im Monat", "quarter": "im Quartal", "half_year": "im halben Jahr", "year": "im Jahr", "two_years": "für zwei Jahre", "three_years": "für drei Jahre"},
}

// Every is an amount with how often it is paid, such as "€5.00 a month".
func Every(language string, m *salesv1.Money, period string) string {
	all, ok := everyIn[language]
	if !ok {
		all = everyIn[Usual]
	}
	return Money(language, m) + " " + all[period]
}

var plusTaxIn = map[string]string{"en": " plus sales tax", "de": " zuzüglich US-Umsatzsteuer (Sales Tax)"}

// PlusTax is what is added to a price on which a tax of the USA comes, which nobody knows before
// the bill is written.
func PlusTax(language string) string { return cmp.Or(plusTaxIn[language], plusTaxIn[Usual]) }

// PriceLetter is what customers are written about another price for what they have.
type PriceLetter struct {
	Language       string
	What, Old, New string
	// From is the first day of the first period that costs that.
	From time.Time
	// Ask says that they pay the old price until they agree. Lower is a lower price.
	Ask, Lower bool
	Link, Host string
}

type priceWords struct{ subject, asks, tells, lower, yes, no, leave string }

var pricesIn = map[string]priceWords{
	"en": {
		subject: "Another price for %s", asks: "From %s on, we would like to have %s for %s, in place of %s. That is only so if you agree.",
		tells: "From %s on, the price is %s for %s, in place of %s.", lower: "From %s on, you pay %s for %s, in place of %s. You need not do anything.",
		yes: "Say yes or no here: %s", no: "Without your yes, the price stays as it is.",
		leave: "If you do not want that, end your contract before that day, and it costs you nothing more: %s",
	},
	"de": {
		subject: "Ein anderer Preis für %s", asks: "Ab %s möchten wir %s für %s, statt %s. Das gilt nur, wenn Sie zustimmen.",
		tells: "Ab %s beträgt der Preis %s für %s, statt %s.", lower: "Ab %s zahlen Sie %s für %s, statt %s. Sie müssen nichts tun.",
		yes: "Sagen Sie hier Ja oder Nein: %s", no: "Ohne Ihr Ja bleibt der Preis, wie er ist.",
		leave: "Wenn Sie das nicht möchten, kündigen Sie vor diesem Tag, und es kostet Sie nichts weiter: %s",
	},
}

// Letter is the subject and the text.
func (p PriceLetter) Letter() (subject, text string) {
	l, ok := pricesIn[p.Language]
	if !ok {
		l = pricesIn[Usual]
	}
	w, from := wordsIn(p.Language), since(p.Language, p.From)
	subject = fmt.Sprintf(l.subject, p.What)
	switch {
	case p.Ask:
		return subject, write(w, p.Host, fmt.Sprintf(l.asks, from, p.New, p.What, p.Old), fmt.Sprintf(l.yes, p.Link), l.no)
	case p.Lower:
		return subject, write(w, p.Host, fmt.Sprintf(l.lower, from, p.New, p.What, p.Old))
	}
	return subject, write(w, p.Host, fmt.Sprintf(l.tells, from, p.New, p.What, p.Old), fmt.Sprintf(l.leave, p.Link))
}

// Reminder is what customers are written before something renews, or now and then about all
// that they have.
type Reminder struct {
	Language string
	// What renews From one day To another one, and Costs that.
	What, Costs string
	From, To    time.Time
	// All are the things that they have, each with its price.
	All        []string
	Link, Host string
}

type reminderWords struct{ subject, renews, costs, end, haveSubject, have, endAll string }

var remindersIn = map[string]reminderWords{
	"en": {
		subject: "%s renews on %s", renews: "%s renews on %s, until %s.", costs: "It costs %s.",
		end:         "If you do not want that, end it by %s: %s",
		haveSubject: "What you have at %s", have: "This is what you have with us, and what it costs:", endAll: "It renews by itself. You can end each of it here: %s",
	},
	"de": {
		subject: "%s verlängert sich am %s", renews: "%s verlängert sich am %s, bis zum %s.", costs: "Das kostet %s.",
		end:         "Wenn Sie das nicht möchten, kündigen Sie bis zum %s: %s",
		haveSubject: "Was Sie bei %s haben", have: "Das haben Sie bei uns, und das kostet es:", endAll: "Es verlängert sich von selbst. Hier können Sie jedes davon kündigen: %s",
	},
}

func (r Reminder) words() (reminderWords, *words) {
	l, ok := remindersIn[r.Language]
	if !ok {
		l = remindersIn[Usual]
	}
	return l, wordsIn(r.Language)
}

// Renews says that something renews soon. The last day on which it can be ended stands out.
func (r Reminder) Renews() (subject, text string) {
	l, w := r.words()
	last := fmt.Sprintf(l.end, w.on(r.From.AddDate(0, 0, -1)), r.Link)
	return fmt.Sprintf(l.subject, r.What, w.on(r.From)), write(w, r.Host, fmt.Sprintf(l.renews, r.What, w.on(r.From), w.on(r.To)), fmt.Sprintf(l.costs, r.Costs), "----\n"+last+"\n----")
}

// Have says what somebody has.
func (r Reminder) Have() (subject, text string) {
	l, w := r.words()
	return fmt.Sprintf(l.haveSubject, r.Host), write(w, r.Host, l.have, "- "+strings.Join(r.All, "\n- "), fmt.Sprintf(l.endAll, r.Link))
}
