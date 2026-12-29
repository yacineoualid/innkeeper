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

	oneProject, manyProjects, and string
	stops                         string // day, projects
	suspendedSubject, suspended   string // as those of the other letters
	stopped                       string // projects
	means, again                  string
	goesOnSubject, goesOn         string // projects; number, projects
	reason                        string // number

	// of a reseller (ADR-0068): they change nothing as one, and what their customers have goes on
	resellerStops                             string // day
	resellerSuspendedSubject, resellerStopped string // number
	resellerGoesOnSubject, resellerGoesOn     string // number
	resellerWhy                               string // number
	resellerEnds                              string // day

	endsSubject, ends string // number; day, projects
	removed           string // days
	take              string // address

	removalSubject, removal, lastBackup, goOn string // project, day; project, day of the end, day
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

		oneProject: "your project %s", manyProjects: "your projects %s", and: "and",
		stops:            "If it is still not paid on %s, we will suspend %s.",
		suspendedSubject: "Suspended, as invoice %s is not paid", suspended: "Invoice %s of %s was to be paid by %s, and %s are still open.",
		stopped:       "So we have suspended %s.",
		means:         "That means: websites and programs stand still, and nobody can sign in there or to the mailboxes. Nothing is deleted, and mail that comes in is kept.",
		again:         "As soon as the invoice is paid, all goes on by itself, also at night.",
		goesOnSubject: "It goes on: %s", goesOn: "Invoice %s no longer keeps %s suspended. Websites and programs run again as before, and you can sign in.",
		reason: "Invoice %s is not paid. The project goes on by itself as soon as it is.",

		resellerStops:            "If it is still not paid on %s, you can change nothing as a reseller any more, until it is. What your customers have goes on.",
		resellerSuspendedSubject: "You are stopped as a reseller, as invoice %s is not paid", resellerStopped: "So you can change nothing as a reseller any more: you see all of your customers, and can add and change nothing. What they have goes on.",
		resellerGoesOnSubject: "You can look after your customers again", resellerGoesOn: "Invoice %s does not stop you as a reseller any more. You can look after your customers as before.",
		resellerWhy:  "Invoice %s is not paid. It goes on by itself as soon as it is.",
		resellerEnds: "If it is still not paid on %s, your contract as a reseller ends on that day. Then we decide who looks after your customers.",

		endsSubject: "Your contract ends, as invoice %s is not paid",
		ends:        "If it is still not paid on %s, the contract for %s ends on that day.",
		removed:     "%d days later, all that is in there is removed.",
		take:        "You can take your data along, also without paying: %s",

		removalSubject: "Your project %s will be removed on %s",
		removal:        "The contract for your project %s ended on %s. On %s, we will remove it with all that is in it: websites, databases, mailboxes with their messages, and the DNS records of its domains.",
		lastBackup:     "We keep a last backup for 30 days after that. Then nothing is left.",
		goOn:           "Do you want to go on with it, or do you need more time? Write to us before that day.",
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

		oneProject: "Ihr Projekt %s", manyProjects: "Ihre Projekte %s", and: "und",
		stops:            "Ist sie am %s noch nicht bezahlt, sperren wir %s.",
		suspendedSubject: "Gesperrt, weil die Rechnung %s nicht bezahlt ist", suspended: "die Rechnung %s vom %s war bis zum %s zu bezahlen, und %s sind noch offen.",
		stopped:       "Deshalb haben wir %s gesperrt.",
		means:         "Das heißt: Websites und Programme stehen still, und niemand kann sich dort oder in den Postfächern anmelden. Es wird nichts gelöscht, und eingehende E-Mails werden aufbewahrt.",
		again:         "Sobald die Rechnung bezahlt ist, läuft alles von selbst weiter, auch nachts.",
		goesOnSubject: "Es geht weiter: %s", goesOn: "Nicht mehr gesperrt wegen der Rechnung %s: %s. Websites und Programme laufen wieder wie vorher, und Sie können sich anmelden.",
		reason: "Die Rechnung %s ist nicht bezahlt. Sobald sie bezahlt ist, läuft das Projekt von selbst weiter.",

		resellerStops:            "Ist sie am %s noch nicht bezahlt, können Sie als Reseller nichts mehr ändern, bis sie bezahlt ist. Was Ihre Kunden haben, läuft weiter.",
		resellerSuspendedSubject: "Sie sind als Reseller gesperrt, weil die Rechnung %s nicht bezahlt ist", resellerStopped: "Deshalb können Sie als Reseller nichts mehr ändern: Sie sehen alle Ihre Kunden, können aber nichts anlegen und nichts ändern. Was sie haben, läuft weiter.",
		resellerGoesOnSubject: "Sie können sich wieder um Ihre Kunden kümmern", resellerGoesOn: "wegen der Rechnung %s sind Sie als Reseller nicht mehr gesperrt. Sie können sich wie vorher um Ihre Kunden kümmern.",
		resellerWhy:  "Die Rechnung %s ist nicht bezahlt. Sobald sie bezahlt ist, geht es von selbst weiter.",
		resellerEnds: "Ist sie am %s noch nicht bezahlt, endet an diesem Tag Ihr Vertrag als Reseller. Dann entscheiden wir, wer sich um Ihre Kunden kümmert.",

		endsSubject: "Ihr Vertrag endet, weil die Rechnung %s nicht bezahlt ist",
		ends:        "Ist sie am %s noch nicht bezahlt, endet an diesem Tag der Vertrag für %s.",
		removed:     "%d Tage später wird alles entfernt, was darin ist.",
		take:        "Ihre Daten können Sie mitnehmen, auch ohne zu bezahlen: %s",

		removalSubject: "Ihr Projekt %s wird am %s entfernt",
		removal:        "der Vertrag für Ihr Projekt %s endete am %s. Am %s entfernen wir es mit allem, was darin ist: Websites, Datenbanken, Postfächer mit ihren Nachrichten und die DNS-Einträge seiner Domains.",
		lastBackup:     "Danach bewahren wir noch 30 Tage lang eine letzte Sicherung auf. Dann ist nichts mehr da.",
		goOn:           "Möchten Sie damit weitermachen, oder brauchen Sie mehr Zeit? Schreiben Sie uns vor diesem Tag.",
	},
}

func lateFor(language string) lateWords {
	if w, ok := lateIn[language]; ok {
		return w
	}
	return lateIn[Usual]
}

// Late is a letter about a bill that was not paid in time.
type Late struct {
	Letter billingv1.LateStep
	// On is the day on which Projects are suspended if it is not paid until then. Nil for not at
	// all. In the letters that say that they are, or that they go on, there is none.
	On       *time.Time
	Projects []string
	// Reseller says that they are one by it, and that they change nothing as one from that day on.
	Reseller bool
	// Take is where they find what is in the backups, once a project is suspended. RemoveDays is
	// how many days after the end it is removed, 0 for not by itself.
	Take       string
	RemoveDays int
}

// projects names them: "your project shop", or "your projects shop, blog and wiki".
func (l lateWords) projects(names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf(l.oneProject, names[0])
	}
	last := len(names) - 1
	return fmt.Sprintf(l.manyProjects, strings.Join(names[:last], ", ")+" "+l.and+" "+names[last])
}

// reseller says what follows for somebody who is a reseller by the bill, and if it is about nothing else,
// that it goes on by itself.
func (l lateWords) reseller(w *words, about Late, only bool) string {
	out := ""
	switch {
	case about.Letter == billingv1.LateStep_LATE_STEP_ENDS_LETTER && about.On != nil:
		return fmt.Sprintf(l.resellerEnds, w.on(*about.On))
	case about.Letter == billingv1.LateStep_LATE_STEP_SUSPENDED:
		out = l.resellerStopped
	case about.On != nil:
		out = fmt.Sprintf(l.resellerStops, w.on(*about.On))
	default:
		return ""
	}
	if only {
		out += " " + l.again
	}
	return out
}

// Late writes a letter about the bill, which was not paid in time.
func (p Paper) Late(about Late) (subject, text string) {
	d, i := p.Details, p.Details.GetInvoice()
	l, w := lateFor(i.GetLanguage()), wordsIn(i.GetLanguage())
	seller := d.GetParties().GetSeller()
	host := cmp.Or(seller.GetTradeName(), seller.GetName())
	only := about.Reseller && len(about.Projects) == 0
	if about.Letter == billingv1.LateStep_LATE_STEP_GOES_ON && about.Reseller {
		subject, parts := l.resellerGoesOnSubject, []string{fmt.Sprintf(l.resellerGoesOn, i.GetNumber())}
		if !only {
			subject, parts = fmt.Sprintf(l.goesOnSubject, strings.Join(about.Projects, ", ")), append([]string{fmt.Sprintf(l.goesOn, i.GetNumber(), l.projects(about.Projects))}, parts...)
		}
		return subject, spaced(write(w, host, parts...))
	}
	if about.Letter == billingv1.LateStep_LATE_STEP_GOES_ON {
		return fmt.Sprintf(l.goesOnSubject, strings.Join(about.Projects, ", ")), spaced(write(w, host, fmt.Sprintf(l.goesOn, i.GetNumber(), l.projects(about.Projects))))
	}
	head, says := l.firstSubject, l.first
	switch about.Letter {
	case billingv1.LateStep_LATE_STEP_SECOND_LETTER:
		head, says = l.secondSubject, l.second
	case billingv1.LateStep_LATE_STEP_LAST_LETTER:
		head, says = l.lastSubject, l.last
	case billingv1.LateStep_LATE_STEP_SUSPENDED:
		head, says = l.suspendedSubject, l.suspended
		if only {
			head = l.resellerSuspendedSubject
		}
	case billingv1.LateStep_LATE_STEP_ENDS_LETTER:
		head, says = l.endsSubject, l.suspended
	}
	owed := w.money(i.GetOwed())
	parts := []string{fmt.Sprintf(says, i.GetNumber(), w.on(i.GetIssuedOn().AsTime()), w.on(i.GetDueOn().AsTime()), owed)}
	switch {
	case only:
	case about.Letter == billingv1.LateStep_LATE_STEP_ENDS_LETTER && about.On != nil:
		ends := fmt.Sprintf(l.ends, w.on(*about.On), l.projects(about.Projects))
		if about.RemoveDays > 0 {
			ends += " " + fmt.Sprintf(l.removed, about.RemoveDays)
		}
		parts = append(parts, ends)
		if about.Take != "" {
			parts = append(parts, fmt.Sprintf(l.take, about.Take))
		}
	case about.Letter == billingv1.LateStep_LATE_STEP_SUSPENDED:
		parts = append(parts, fmt.Sprintf(l.stopped, l.projects(about.Projects))+" "+l.means+" "+l.again)
		if about.Take != "" {
			parts = append(parts, fmt.Sprintf(l.take, about.Take))
		}
	case about.On != nil:
		parts = append(parts, fmt.Sprintf(l.stops, w.on(*about.On), l.projects(about.Projects))+" "+l.means+" "+l.again)
	}
	if about.Reseller {
		parts = append(parts, l.reseller(w, about, only))
	}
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
	return fmt.Sprintf(head, i.GetNumber()), spaced(write(w, host, parts...))
}

// Removal is what the owners of a project are written whose product has ended.
type Removal struct {
	Language, Project string
	Ended, On         time.Time
	// Link is where they find what is in its backups, and Host who writes.
	Link, Host string
}

// Letter writes it.
func (r Removal) Letter() (subject, text string) {
	l, w := lateFor(r.Language), wordsIn(r.Language)
	return fmt.Sprintf(l.removalSubject, r.Project, w.on(r.On)), write(w, r.Host, fmt.Sprintf(l.removal, r.Project, w.on(r.Ended), w.on(r.On)), fmt.Sprintf(l.take, r.Link), l.lastBackup, l.goOn)
}

// UnpaidReason is what a project's people read of why it is suspended.
func UnpaidReason(language, number string) string {
	return fmt.Sprintf(lateFor(language).reason, number)
}

// UnpaidReseller is what the people of a reseller read of why they can change nothing.
func UnpaidReseller(language, number string) string {
	return fmt.Sprintf(lateFor(language).resellerWhy, number)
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
